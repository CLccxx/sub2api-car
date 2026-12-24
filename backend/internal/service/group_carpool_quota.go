package service

import (
	"context"
	"sync"
	"time"
	_ "time/tzdata"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/robfig/cron/v3"
)

const (
	carpoolQuotaSchedule     = "CRON_TZ=Asia/Shanghai */10 * * * *"
	carpoolQuotaSyncInterval = 30 * time.Minute
)

type CarpoolQuotaTarget struct {
	GroupID  int64
	Members  int
	BonusUSD float64
	Revision time.Time
}

type CarpoolQuotaRepository interface {
	ListPending(context.Context, time.Time) ([]CarpoolQuotaTarget, error)
	Apply(context.Context, CarpoolQuotaTarget, *Account, float64, time.Time) (bool, error)
}

type carpoolQuotaSample struct {
	view SharedSubscriptionUsage
	// account 是采样时的最小账号快照（ID、凭据、矫正值）：Apply 用采样凭据
	// 和采样矫正与锁内数据库行比对，rebind 或并发矫正修改后不得写入旧采样；
	// 同一账号被多个分组复用时也只按采样时的矫正加算一次。
	account Account
}

type CarpoolQuotaService struct {
	repo       CarpoolQuotaRepository
	accounts   AccountRepository
	quota      sharedUsageQuotaReader
	stats      sharedUsageStatsReader
	cost       *SubscriptionCostService
	costCursor int64 // advanced only by the non-overlapping cron job
	cache      APIKeyAuthCacheInvalidator
	now        func() time.Time
	cron       *cron.Cron
	ctx        context.Context
	cancel     context.CancelFunc
	startOnce  sync.Once
	stopOnce   sync.Once
}

func NewCarpoolQuotaService(repo CarpoolQuotaRepository, accounts AccountRepository, quota sharedUsageQuotaReader, stats sharedUsageStatsReader, cache APIKeyAuthCacheInvalidator) *CarpoolQuotaService {
	ctx, cancel := context.WithCancel(context.Background())
	return &CarpoolQuotaService{repo: repo, accounts: accounts, quota: quota, stats: stats, cache: cache, now: time.Now, ctx: ctx, cancel: cancel}
}

func (s *CarpoolQuotaService) Start() {
	s.startOnce.Do(func() {
		s.cron = cron.New(cron.WithChain(cron.SkipIfStillRunning(cron.DefaultLogger), cron.Recover(cron.DefaultLogger)))
		if _, err := s.cron.AddFunc(carpoolQuotaSchedule, func() { s.run(s.ctx) }); err != nil {
			logger.LegacyPrintf("service.carpool_quota", "schedule unavailable: %v", err)
			return
		}
		s.cron.Start()
	})
}

func (s *CarpoolQuotaService) Stop() {
	s.stopOnce.Do(func() {
		s.cancel()
		if s.cron != nil {
			ctx := s.cron.Stop()
			select {
			case <-ctx.Done():
			case <-time.After(5 * time.Second):
			}
		}
	})
}

func (s *CarpoolQuotaService) run(parent context.Context) {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		return
	}
	now := s.now().In(loc)
	slot := now.Truncate(SubscriptionCostSampleInterval)
	ctx, cancel := context.WithTimeout(withSubscriptionCostSlot(parent, slot), slot.Add(SubscriptionCostSampleInterval).Sub(now))
	defer cancel()

	// Group updates and the remaining account scan share observations for
	// this slot, including failed samples.
	sampled := make(map[int64]carpoolQuotaSample)
	if slot.Equal(slot.Truncate(carpoolQuotaSyncInterval)) {
		s.syncGroupLimits(ctx, slot, sampled)
	}
	remaining, done := context.WithTimeout(ctx, 5*time.Minute)
	defer done()
	s.sampleRemainingAccounts(remaining, sampled)
}

func (s *CarpoolQuotaService) syncGroupLimits(ctx context.Context, slot time.Time, sampled map[int64]carpoolQuotaSample) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	targets, err := s.repo.ListPending(ctx, slot)
	if err != nil {
		logger.LegacyPrintf("service.carpool_quota", "list pending failed: %v", err)
		return
	}
	for _, target := range targets {
		if ctx.Err() != nil {
			return
		}
		if !validCarpoolMembers(target.Members) {
			continue
		}
		readCtx, done := context.WithTimeout(ctx, 30*time.Second)
		s.refresh(readCtx, target, slot, sampled)
		done()
	}
}

// Sample only active carpool accounts not already queried by this slot's quota sync.
func (s *CarpoolQuotaService) sampleRemainingAccounts(ctx context.Context, sampled map[int64]carpoolQuotaSample) {
	if s.cost == nil {
		return
	}
	const pageSize = 32
	initial := s.costCursor
	cursor, wrapped := initial, false
	for ctx.Err() == nil {
		ids, err := s.cost.repo.Candidates(ctx, cursor, pageSize)
		if err != nil {
			logger.LegacyPrintf("service.carpool_quota", "list subscription cost accounts failed: %v", err)
			return
		}
		for _, id := range ids {
			if ctx.Err() != nil {
				return
			}
			if wrapped && id > initial {
				s.costCursor = 0
				return
			}
			cursor, s.costCursor = id, id
			if _, ok := sampled[id]; ok {
				continue
			}
			readCtx, done := context.WithTimeout(ctx, 30*time.Second)
			_, _ = s.quota.QueryUsageReadOnly(readCtx, id)
			done()
		}
		if len(ids) < pageSize {
			if initial == 0 || wrapped {
				s.costCursor = 0
				return
			}
			cursor, wrapped = 0, true
		}
	}
}

func (s *CarpoolQuotaService) refresh(ctx context.Context, target CarpoolQuotaTarget, slot time.Time, sampled map[int64]carpoolQuotaSample) {
	accounts, page, err := s.accounts.ListWithFilters(ctx, pagination.PaginationParams{Page: 1, PageSize: 2}, "", "", "", "", target.GroupID, "")
	if err != nil || len(accounts) != 1 || (page != nil && page.Total != 1) {
		return
	}
	account := &accounts[0]
	if !account.IsOpenAIOAuth() || account.IsShadow() || account.Status != StatusActive ||
		(account.AutoPauseOnExpired && account.ExpiresAt != nil && !account.ExpiresAt.After(s.now())) {
		return
	}
	// This bypasses the visitor cache but never probes a model or resets quota.
	sample, exists := sampled[account.ID]
	if !exists {
		snapshot := Account{ID: account.ID, Credentials: account.Credentials}
		if correction, ok := account.Extra[CarpoolQuotaCorrectionExtraKey]; ok {
			snapshot.Extra = map[string]any{CarpoolQuotaCorrectionExtraKey: correction}
		}
		sample = carpoolQuotaSample{
			view:    querySharedAccountUsage(ctx, account.ID, s.quota, s.stats, s.now).view,
			account: snapshot,
		}
		sampled[account.ID] = sample
	}
	// Apply checks the sampled credentials against the current database
	// identity; using the next group's account could attach a stale estimate.
	view := sample.view
	now := s.now()
	window := view.SevenDay
	if view.UpdatedAt == nil || view.UpdatedAt.Before(now.Add(-2*time.Minute)) || view.UpdatedAt.After(now.Add(time.Minute)) ||
		window == nil || window.EstimatedTotalCost == nil || window.ResetsAt == nil || !window.ResetsAt.After(now) || window.ResetsAt.After(now.Add(7*24*time.Hour+time.Minute)) {
		return
	}
	// 定时器复用同一采样；读取采样时缓存的矫正值，而不是当前账号行，
	// 避免同一账号绑定多组时重复加算或读到采样后的并发修改。
	corrected, ok := carpoolCorrectedEstimate(*window.EstimatedTotalCost, CarpoolQuotaCorrectionUSD(sample.account.Extra))
	if !ok {
		return
	}
	limit, ok := carpoolWeeklyLimitFromEstimate(corrected, target.Members, target.BonusUSD)
	if !ok {
		return
	}
	applied, err := s.repo.Apply(ctx, target, &sample.account, limit, slot)
	if err != nil {
		logger.LegacyPrintf("service.carpool_quota", "group=%d update failed: %v", target.GroupID, err)
		return
	}
	if applied {
		if s.cache != nil {
			s.cache.InvalidateAuthCacheByGroupID(ctx, target.GroupID)
		}
		logger.LegacyPrintf("service.carpool_quota", "group=%d members=%d weekly_limit=%.2f slot=%s", target.GroupID, target.Members, limit, slot.Format(time.RFC3339))
	}
}

func ProvideCarpoolQuotaService(repo CarpoolQuotaRepository, accounts AccountRepository, quota *OpenAIQuotaService, stats UsageLogRepository, keys *APIKeyService, cost *SubscriptionCostService) *CarpoolQuotaService {
	svc := NewCarpoolQuotaService(repo, accounts, quota, stats, keys)
	svc.cost = cost
	svc.Start()
	return svc
}
