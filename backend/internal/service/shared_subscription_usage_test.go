package service

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/stretchr/testify/require"
)

type sharedUsageSubRepo struct {
	UserSubscriptionRepository
	sub *UserSubscription
}

func (r *sharedUsageSubRepo) GetByID(_ context.Context, id int64) (*UserSubscription, error) {
	if r.sub == nil || r.sub.ID != id {
		return nil, ErrSubscriptionNotFound
	}
	copy := *r.sub
	return &copy, nil
}

type sharedUsageAccountRepo struct {
	AccountRepository
	accounts []Account
	groups   map[int64][]Account
	calls    atomic.Int64
	t        *testing.T
}

type sharedUsageTwoUsersRepo struct{ *sharedUsageSubRepo }

func (r *sharedUsageTwoUsersRepo) GetByID(ctx context.Context, id int64) (*UserSubscription, error) {
	if id != 2 {
		return r.sharedUsageSubRepo.GetByID(ctx, id)
	}
	copy := *r.sub
	copy.ID, copy.UserID = 2, 8
	return &copy, nil
}

func TestSharedSubscriptionUsageMembersShareOneSnapshot(t *testing.T) {
	svc, subs, _, quota, _, _ := sharedUsageFixture(t)
	svc.subscriptions = &sharedUsageTwoUsersRepo{subs}
	first, err := svc.Get(context.Background(), 7, 1)
	require.NoError(t, err)
	second, err := svc.Get(context.Background(), 8, 2)
	require.NoError(t, err)
	require.Equal(t, first, second)
	require.Equal(t, int64(1), quota.calls.Load())
	_, err = svc.Get(context.Background(), 7, 2)
	require.ErrorIs(t, err, ErrSubscriptionNotFound)
}

func (r *sharedUsageAccountRepo) ListWithFilters(_ context.Context, p pagination.PaginationParams, platform, kind, status, search string, groupID int64, privacy string) ([]Account, *pagination.PaginationResult, error) {
	r.calls.Add(1)
	require.Equal(r.t, 2, p.PageSize)
	require.Empty(r.t, platform+kind+status+search+privacy, "do not hide disabled or unsupported extra bindings")
	if r.groups != nil {
		accounts, ok := r.groups[groupID]
		require.True(r.t, ok)
		return accounts, &pagination.PaginationResult{Total: int64(len(accounts))}, nil
	}
	require.Equal(r.t, int64(10), groupID)
	return r.accounts, &pagination.PaginationResult{Total: int64(len(r.accounts))}, nil
}

type sharedUsageQuotaStub struct {
	payload      *OpenAIQuotaUsage
	err          error
	calls        atomic.Int64
	beforeReturn func()
}

func (q *sharedUsageQuotaStub) QueryUsageReadOnly(context.Context, int64) (*OpenAIQuotaUsage, error) {
	q.calls.Add(1)
	if q.beforeReturn != nil {
		q.beforeReturn()
	}
	return q.payload, q.err
}

type sharedUsageStatsStub struct {
	start time.Time
	err   error
}

func (r *sharedUsageStatsStub) GetAccountWindowStats(_ context.Context, _ int64, start time.Time) (*usagestats.AccountStats, error) {
	r.start = start
	return &usagestats.AccountStats{Cost: 12.5, UserCost: 999, Requests: 300, Tokens: 1000}, r.err
}

func sharedUsageFixture(t *testing.T) (*SharedSubscriptionUsageService, *sharedUsageSubRepo, *sharedUsageAccountRepo, *sharedUsageQuotaStub, *sharedUsageStatsStub, *time.Time) {
	t.Helper()
	now := time.Date(2026, 10, 8, 12, 0, 0, 0, time.UTC)
	subs := &sharedUsageSubRepo{sub: &UserSubscription{
		ID: 1, UserID: 7, GroupID: 10, Status: SubscriptionStatusActive, ExpiresAt: now.Add(24 * time.Hour),
		Group: &Group{ID: 10, Status: StatusActive, Platform: PlatformOpenAI, SubscriptionType: SubscriptionTypeSubscription, CarpoolMembers: 4},
	}}
	accounts := &sharedUsageAccountRepo{t: t, accounts: []Account{{ID: 9, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Status: StatusActive}}}
	balance := "123.4500"
	estimate := 50.0
	quota := &sharedUsageQuotaStub{payload: &OpenAIQuotaUsage{
		SubscriptionCost: &SubscriptionCostEstimate{EstimatedTotalCost: &estimate, EstimateSource: "dynamic"},
		Email:            "secret@example.test", UserID: "upstream-user", AccountID: "upstream-account", FetchedAt: now.Unix(),
		RateLimit:             &OpenAIRateLimit{SecondaryWindow: &OpenAIRateLimitWindow{UsedPercent: 25, LimitWindowSeconds: 604800, ResetAt: now.Add(48 * time.Hour).Unix()}},
		RateLimitResetCredits: &OpenAIRateLimitResetCredits{AvailableCount: 1},
		Credits:               &OpenAICredits{HasCredits: true, Balance: &balance},
	}}
	stats := &sharedUsageStatsStub{}
	svc := NewSharedSubscriptionUsageService(subs, accounts, stats, quota)
	svc.now = func() time.Time { return now }
	return svc, subs, accounts, quota, stats, &now
}

func TestSharedSubscriptionUsageProjection(t *testing.T) {
	svc, _, _, quota, stats, now := sharedUsageFixture(t)
	result, err := svc.Get(context.Background(), 7, 1)
	require.NoError(t, err)
	require.Equal(t, "ready", result.Status)
	require.Equal(t, float64(25), result.SevenDay.Utilization)
	require.Equal(t, float64(50), *result.SevenDay.EstimatedTotalCost)
	require.True(t, stats.start.IsZero(), "the projection must not recompute account cost")
	require.Equal(t, 1, *result.ResetCredits)
	require.Equal(t, "123.4500", *result.Credits.Balance)
	require.Equal(t, *now, *result.UpdatedAt)
	require.Equal(t, now.Add(time.Minute), *result.RefreshAvailableAt)
	body, err := json.Marshal(result)
	require.NoError(t, err)
	for _, secret := range []string{"secret@", "upstream-", "account_id", "user_id", "email", "tokens", "requests", "user_cost", "credentials", "five_hour"} {
		require.NotContains(t, string(body), secret)
	}
	require.Equal(t, int64(1), quota.calls.Load())
}

func TestSharedSubscriptionUsageAppliesQuotaCorrectionPerResponse(t *testing.T) {
	svc, _, accounts, quota, _, _ := sharedUsageFixture(t)
	accounts.accounts[0].Extra = map[string]any{CarpoolQuotaCorrectionExtraKey: 10.0}
	first, err := svc.Get(context.Background(), 7, 1)
	require.NoError(t, err)
	require.Equal(t, "ready", first.Status)
	require.Equal(t, float64(60), *first.SevenDay.EstimatedTotalCost)

	// 冷却窗口内换矫正值：不重新采样，缓存保留原始预估，新值只叠加在本次响应上。
	accounts.accounts[0].Extra = map[string]any{CarpoolQuotaCorrectionExtraKey: -5.0}
	second, err := svc.Get(context.Background(), 7, 1)
	require.NoError(t, err)
	require.Equal(t, float64(45), *second.SevenDay.EstimatedTotalCost)
	require.Equal(t, int64(1), quota.calls.Load())

	// 矫正后不大于 0 时不展示虚构估算。
	accounts.accounts[0].Extra = map[string]any{CarpoolQuotaCorrectionExtraKey: -100.0}
	third, err := svc.Get(context.Background(), 7, 1)
	require.NoError(t, err)
	require.Nil(t, third.SevenDay.EstimatedTotalCost)
}

func TestSharedSubscriptionUsageMembersShareOneSnapshotWithCorrection(t *testing.T) {
	svc, subs, accounts, quota, _, _ := sharedUsageFixture(t)
	svc.subscriptions = &sharedUsageTwoUsersRepo{subs}
	accounts.accounts[0].Extra = map[string]any{CarpoolQuotaCorrectionExtraKey: 10.0}
	first, err := svc.Get(context.Background(), 7, 1)
	require.NoError(t, err)
	require.Equal(t, float64(60), *first.SevenDay.EstimatedTotalCost)
	second, err := svc.Get(context.Background(), 8, 2)
	require.NoError(t, err)
	require.Equal(t, float64(60), *second.SevenDay.EstimatedTotalCost)
	// 共享缓存保存原始预估，矫正只叠加在响应上，两个成员看到同一矫正结果。
	require.Equal(t, first, second)
	require.Equal(t, int64(1), quota.calls.Load())
}

func TestSharedSubscriptionUsageAuthorizationBeforeCache(t *testing.T) {
	for _, scenario := range []string{"other user", "expired", "revoked", "deleted", "deleted group", "inactive group", "mismatched group", "invalid group ID"} {
		t.Run(scenario, func(t *testing.T) {
			svc, subs, accounts, quota, _, now := sharedUsageFixture(t)
			_, err := svc.Get(context.Background(), 7, 1)
			require.NoError(t, err)
			before := accounts.calls.Load()
			// An inaccessible subscription must not reveal even the carpool setting.
			subs.sub.Group.CarpoolMembers = 0
			userID := int64(7)
			switch scenario {
			case "other user":
				userID = 8
			case "expired":
				subs.sub.ExpiresAt = *now
			case "revoked":
				subs.sub.Status = SubscriptionStatusRevoked
			case "deleted":
				subs.sub.DeletedAt = now
			case "deleted group":
				subs.sub.Group = nil
			case "inactive group":
				subs.sub.Group.Status = StatusDisabled
			case "mismatched group":
				subs.sub.Group.ID = 11
			case "invalid group ID":
				subs.sub.GroupID, subs.sub.Group.ID = 0, 0
			}
			result, err := svc.Get(context.Background(), userID, 1)
			require.ErrorIs(t, err, ErrSubscriptionNotFound)
			require.Equal(t, 404, infraerrors.Code(err))
			require.Nil(t, result)
			require.Equal(t, before, accounts.calls.Load())
			require.Equal(t, int64(1), quota.calls.Load())
		})
	}
}

func TestSharedSubscriptionUsageRejectsIneligibleGroupsBeforeBindings(t *testing.T) {
	for _, test := range []struct {
		name, platform, subscriptionType string
		members                          int
	}{
		{"disabled", PlatformOpenAI, SubscriptionTypeSubscription, 0},
		{"too few members", PlatformOpenAI, SubscriptionTypeSubscription, 1},
		{"too many members", PlatformOpenAI, SubscriptionTypeSubscription, 6},
		{"other platform", PlatformAnthropic, SubscriptionTypeSubscription, 4},
		{"standard group", PlatformOpenAI, SubscriptionTypeStandard, 4},
	} {
		t.Run(test.name, func(t *testing.T) {
			svc, subs, accounts, quota, _, _ := sharedUsageFixture(t)
			group := subs.sub.Group
			group.Platform, group.SubscriptionType, group.CarpoolMembers = test.platform, test.subscriptionType, test.members

			result, err := svc.Get(context.Background(), 7, 1)
			require.ErrorIs(t, err, ErrCarpoolDisabled)
			require.Equal(t, 403, infraerrors.Code(err))
			require.Equal(t, "CARPOOL_DISABLED", infraerrors.Reason(err))
			require.Nil(t, result)
			require.Zero(t, accounts.calls.Load())
			require.Zero(t, quota.calls.Load())
			require.Empty(t, svc.cache)
		})
	}
}

func TestSharedSubscriptionUsageDisabledWithWarmCache(t *testing.T) {
	svc, subs, accounts, quota, _, now := sharedUsageFixture(t)
	subs.sub.Group.CarpoolMembers = 2
	first, err := svc.Get(context.Background(), 7, 1)
	require.NoError(t, err)
	require.Equal(t, "ready", first.Status)
	before := accounts.calls.Load()

	// Old quota settings and the shared account snapshot do not grant access.
	subs.sub.Group.CarpoolMembers = 0
	subs.sub.Group.CarpoolQuotaSyncedAt = now
	subs.sub.Group.WeeklyLimitUSD = new(400.0)
	result, err := svc.Get(context.Background(), 7, 1)
	require.ErrorIs(t, err, ErrCarpoolDisabled)
	require.Nil(t, result)
	require.Equal(t, before, accounts.calls.Load())
	require.Equal(t, int64(1), quota.calls.Load())

	subs.sub.Group.CarpoolMembers = 5
	result, err = svc.Get(context.Background(), 7, 1)
	require.NoError(t, err)
	require.Equal(t, first, result)
	require.Equal(t, int64(1), quota.calls.Load(), "preserve the account cooldown for eligible members")
}

func TestSharedSubscriptionUsageBindingStates(t *testing.T) {
	for _, scenario := range []string{"not_configured", "multiple_accounts", "unsupported_account"} {
		t.Run(scenario, func(t *testing.T) {
			svc, _, accounts, quota, _, _ := sharedUsageFixture(t)
			switch scenario {
			case "not_configured":
				accounts.accounts = nil
			case "multiple_accounts":
				accounts.accounts = append(accounts.accounts, Account{ID: 12, Status: "disabled"})
			case "unsupported_account":
				accounts.accounts[0].Type = AccountTypeAPIKey
			}
			result, err := svc.Get(context.Background(), 7, 1)
			require.NoError(t, err)
			require.Equal(t, scenario, result.Status)
			require.Nil(t, result.SevenDay)
			require.Zero(t, quota.calls.Load())
		})
	}
}

func TestSharedSubscriptionUsageDisabledDuringRead(t *testing.T) {
	svc, subs, accounts, quota, _, _ := sharedUsageFixture(t)
	quota.beforeReturn = func() { subs.sub.Group.CarpoolMembers = 0 }

	result, err := svc.Get(context.Background(), 7, 1)
	require.ErrorIs(t, err, ErrCarpoolDisabled)
	require.Nil(t, result)
	require.Equal(t, int64(1), accounts.calls.Load(), "the recheck must stop before resolving bindings again")
	require.Equal(t, int64(1), quota.calls.Load())
}

func TestSharedSubscriptionUsageRechecksAfterSlowRead(t *testing.T) {
	for _, change := range []string{"revoked", "binding changed"} {
		t.Run(change, func(t *testing.T) {
			svc, subs, accounts, quota, _, _ := sharedUsageFixture(t)
			quota.beforeReturn = func() {
				if change == "revoked" {
					subs.sub.Status = SubscriptionStatusRevoked
				} else {
					accounts.accounts[0].ID = 12
				}
			}
			result, err := svc.Get(context.Background(), 7, 1)
			require.Error(t, err)
			require.Nil(t, result)
		})
	}
}

func TestSharedSubscriptionUsageCacheCooldownAndFailure(t *testing.T) {
	svc, _, _, quota, _, now := sharedUsageFixture(t)
	for i := 0; i < 5; i++ {
		result, err := svc.Get(context.Background(), 7, 1)
		require.NoError(t, err)
		require.Equal(t, "ready", result.Status)
	}
	require.Equal(t, int64(1), quota.calls.Load())
	*now = now.Add(time.Minute)
	quota.err = errors.New("secret token upstream error")
	result, err := svc.Get(context.Background(), 7, 1)
	require.NoError(t, err)
	require.Equal(t, "unavailable", result.Status)
	require.Nil(t, result.UpdatedAt)
	require.Nil(t, result.SevenDay)
	require.Nil(t, result.ResetCredits)
	require.Nil(t, result.Credits)
	_, err = svc.Get(context.Background(), 7, 1)
	require.NoError(t, err)
	require.Equal(t, int64(2), quota.calls.Load(), "failed refreshes must also be rate limited")
}

func TestSharedSubscriptionUsageConcurrentReads(t *testing.T) {
	svc, _, _, quota, _, _ := sharedUsageFixture(t)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, err := svc.Get(context.Background(), 7, 1)
			if err != nil || result == nil || result.Status != "ready" {
				t.Errorf("result=%v error=%v", result, err)
			}
		}()
	}
	wg.Wait()
	require.Equal(t, int64(1), quota.calls.Load())
}

func TestSharedSubscriptionUsageMissingAndInvalidMetrics(t *testing.T) {
	for _, scenario := range []string{"empty", "zero", "invalid utilization", "expired window", "stats failure", "primary weekly", "invalid balance"} {
		t.Run(scenario, func(t *testing.T) {
			svc, _, _, quota, stats, now := sharedUsageFixture(t)
			switch scenario {
			case "empty":
				quota.payload = &OpenAIQuotaUsage{FetchedAt: now.Unix()}
			case "zero":
				quota.payload.RateLimit.SecondaryWindow.UsedPercent = 0
				quota.payload.SubscriptionCost = nil
			case "invalid utilization":
				quota.payload.RateLimit.SecondaryWindow.UsedPercent = math.NaN()
			case "expired window":
				quota.payload.RateLimit.SecondaryWindow.ResetAt = now.Unix()
			case "stats failure":
				stats.err = errors.New("db secret")
				quota.payload.SubscriptionCost = nil
			case "primary weekly":
				quota.payload.RateLimit.PrimaryWindow, quota.payload.RateLimit.SecondaryWindow = quota.payload.RateLimit.SecondaryWindow, nil
			case "invalid balance":
				balance := "not-a-number"
				quota.payload.Credits.Balance = &balance
			}
			result, err := svc.Get(context.Background(), 7, 1)
			require.NoError(t, err)
			switch scenario {
			case "empty":
				require.Equal(t, "no_data", result.Status)
				require.Nil(t, result.SevenDay)
				require.Nil(t, result.ResetCredits)
				require.Nil(t, result.Credits)
			case "invalid utilization", "expired window":
				require.Nil(t, result.SevenDay)
			case "zero", "stats failure":
				require.Nil(t, result.SevenDay.EstimatedTotalCost)
			case "primary weekly":
				require.Equal(t, float64(25), result.SevenDay.Utilization)
			case "invalid balance":
				require.Nil(t, result.Credits.Balance)
			}
		})
	}
}

func TestSharedSubscriptionUsageExpiresCachedObservations(t *testing.T) {
	svc, _, _, quota, _, now := sharedUsageFixture(t)
	quota.payload.RateLimit.SecondaryWindow.ResetAt = now.Add(10 * time.Second).Unix()
	quota.payload.RateLimitResetCredits.Credits = []OpenAIRateLimitResetCreditDetail{{ExpiresAt: now.Add(10 * time.Second).Format(time.RFC3339)}}
	initial, err := svc.Get(context.Background(), 7, 1)
	require.NoError(t, err)
	require.Len(t, initial.ResetCreditExpirations, 1)
	*now = now.Add(11 * time.Second)
	result, err := svc.Get(context.Background(), 7, 1)
	require.NoError(t, err)
	require.Nil(t, result.SevenDay, "past reset timestamp is not proof of zero usage")
	require.Nil(t, result.ResetCredits, "expired cached credit count needs a new observation")
	require.Empty(t, result.ResetCreditExpirations)
	require.Equal(t, int64(1), quota.calls.Load())
}

func TestSharedSubscriptionUsageProjectsOnlyResetCreditExpirationTimes(t *testing.T) {
	svc, _, _, quota, _, now := sharedUsageFixture(t)
	earliest := now.Add(time.Hour).UTC()
	later := now.Add(48 * time.Hour).UTC()
	quota.payload.RateLimitResetCredits = &OpenAIRateLimitResetCredits{
		AvailableCount: 4,
		Credits: []OpenAIRateLimitResetCreditDetail{
			{ExpiresAt: later.Format(time.RFC3339)}, {ExpiresAt: "invalid"},
			{ExpiresAt: earliest.Format(time.RFC3339)}, {ExpiresAt: earliest.Format(time.RFC3339)},
		},
	}
	quota.payload.autoResetCandidates = []openAIAutoResetCreditCandidate{{ID: "private-reset-card-id"}}
	result, err := svc.Get(context.Background(), 7, 1)
	require.NoError(t, err)
	require.Equal(t, 4, *result.ResetCredits)
	require.Equal(t, []time.Time{earliest, earliest, later}, result.ResetCreditExpirations)
	body, err := json.Marshal(result)
	require.NoError(t, err)
	require.NotContains(t, string(body), "private-reset-card-id")
}

func TestSharedSubscriptionUsageMissingFieldsAreNotZero(t *testing.T) {
	for _, body := range []string{
		`{"credits":{},"rate_limit_reset_credits":{},"rate_limit":{"secondary_window":{"limit_window_seconds":604800,"reset_at":4070908800}}}`,
		`{"credits":{"has_credits":null,"unlimited":null},"rate_limit_reset_credits":{"available_count":null},"rate_limit":{"secondary_window":{"used_percent":null,"limit_window_seconds":604800,"reset_at":4070908800}}}`,
	} {
		t.Run(body, func(t *testing.T) {
			svc, _, _, quota, _, _ := sharedUsageFixture(t)
			quota.payload = &OpenAIQuotaUsage{}
			require.NoError(t, json.Unmarshal([]byte(body), quota.payload))
			result, err := svc.Get(context.Background(), 7, 1)
			require.NoError(t, err)
			require.Nil(t, result.SevenDay)
			require.Nil(t, result.ResetCredits)
			require.Nil(t, result.Credits)
			require.Equal(t, "no_data", result.Status)
		})
	}
	t.Run("explicit zero remains valid", func(t *testing.T) {
		svc, _, _, quota, _, _ := sharedUsageFixture(t)
		quota.payload = &OpenAIQuotaUsage{}
		require.NoError(t, json.Unmarshal([]byte(`{"credits":{"has_credits":false,"unlimited":false},"rate_limit_reset_credits":{"available_count":0},"rate_limit":{"secondary_window":{"used_percent":0,"limit_window_seconds":604800,"reset_at":4070908800}}}`), quota.payload))
		result, err := svc.Get(context.Background(), 7, 1)
		require.NoError(t, err)
		require.NotNil(t, result.SevenDay)
		require.Zero(t, result.SevenDay.Utilization)
		require.NotNil(t, result.ResetCredits)
		require.Zero(t, *result.ResetCredits)
		require.NotNil(t, result.Credits)
		require.False(t, result.Credits.HasCredits)
	})
}

func TestSharedSubscriptionUsageCapacityPreservesCooldown(t *testing.T) {
	for _, failed := range []bool{false, true} {
		t.Run(map[bool]string{false: "success", true: "failure"}[failed], func(t *testing.T) {
			svc, _, accounts, quota, _, now := sharedUsageFixture(t)
			if failed {
				quota.err = errors.New("upstream unavailable")
			}
			first, err := svc.Get(context.Background(), 7, 1)
			require.NoError(t, err)
			quota.err = nil
			for id := int64(1000); id < 1000+sharedUsageCacheLimit-1; id++ {
				accounts.accounts[0].ID = id
				_, err := svc.Get(context.Background(), 7, 1)
				require.NoError(t, err)
			}
			require.Equal(t, int64(sharedUsageCacheLimit), quota.calls.Load())
			accounts.accounts[0].ID = 2000
			full, err := svc.Get(context.Background(), 7, 1)
			require.NoError(t, err)
			require.Equal(t, "unavailable", full.Status)
			require.Equal(t, int64(sharedUsageCacheLimit), quota.calls.Load(), "do not evict live cooldowns to query a new account")
			accounts.accounts[0].ID = 9
			cached, err := svc.Get(context.Background(), 7, 1)
			require.NoError(t, err)
			require.Equal(t, first.Status, cached.Status)
			require.Equal(t, int64(sharedUsageCacheLimit), quota.calls.Load())
			*now = now.Add(time.Minute)
			_, err = svc.Get(context.Background(), 7, 1)
			require.NoError(t, err)
			require.Equal(t, int64(sharedUsageCacheLimit+1), quota.calls.Load())
			require.LessOrEqual(t, len(svc.cache), sharedUsageCacheLimit)
		})
	}
}
