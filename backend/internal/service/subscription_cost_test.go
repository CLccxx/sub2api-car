package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestSubscriptionCostSnapshotRejectsDifferentCycle(t *testing.T) {
	reset := time.Now()
	estimate := &SubscriptionCostEstimate{EstimateFrozen: true}
	snapshot := &SubscriptionCostSnapshot{Observation: CarpoolResetObservation{ResetAt: reset}, Estimate: estimate}
	require.Equal(t, estimate, snapshot.EstimateForWindow(reset.Add(15*time.Second)))
	require.Nil(t, snapshot.EstimateForWindow(reset.Add(time.Hour)))
	require.Nil(t, snapshot.EstimateForWindow(time.Time{}))
}

func TestSubscriptionCostRolloverEscapesStaleContradiction(t *testing.T) {
	// Regression (2026-12-30): an upstream window reset whose cycle start
	// lands seconds before the last stored observation must not veto the
	// rollover forever; a frozen state would repeat the veto on every slot.
	now := time.Now().UTC().Truncate(time.Second)
	state, ok := AdvanceSubscriptionCostCycle(SubscriptionCostState{}, CarpoolResetObservation{
		ObservedAt: now, ResetAt: now.Add(6 * 24 * time.Hour), Utilization: 35,
	}, nil, time.Time{})
	require.True(t, ok)

	// The new cycle starts 62s before the stored observation and ends a
	// week out, so the window clearly advanced.
	newReset := now.Add(7 * 24 * time.Hour).Add(-62 * time.Second)
	require.True(t, newReset.Add(-7*24*time.Hour).Before(now.Add(-time.Minute)))

	// One sample interval later the contradiction is fresh: still vetoed.
	vetoed, ok := AdvanceSubscriptionCostCycle(state, CarpoolResetObservation{
		ObservedAt: now.Add(10 * time.Minute), ResetAt: newReset, Utilization: 2,
	}, nil, time.Time{})
	require.False(t, ok)
	require.Equal(t, state, vetoed)

	// Two intervals later the stored observation is stale; the live window
	// is adopted and sampling resumes on the new cycle.
	recovered, ok := AdvanceSubscriptionCostCycle(state, CarpoolResetObservation{
		ObservedAt: now.Add(30 * time.Minute), ResetAt: newReset, Utilization: 2,
	}, nil, time.Time{})
	require.True(t, ok)
	require.Equal(t, newReset.Add(-7*24*time.Hour), recovered.CycleStart)
	require.Equal(t, newReset, recovered.Observation.ResetAt)

	// A window claiming to start in the future stays invalid even when the
	// stored observation is stale.
	_, ok = AdvanceSubscriptionCostCycle(state, CarpoolResetObservation{
		ObservedAt: now.Add(30 * time.Minute), ResetAt: now.Add(8 * 24 * time.Hour), Utilization: 2,
	}, nil, time.Time{})
	require.False(t, ok)
}

func TestSubscriptionCostManualResetWithUnchangedWindow(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	reset := now.Add(2 * time.Hour)
	state, ok := AdvanceSubscriptionCostCycle(SubscriptionCostState{}, CarpoolResetObservation{
		ObservedAt: now, ResetAt: reset, Utilization: 100,
	}, nil, time.Time{})
	require.True(t, ok)
	require.NotNil(t, UpdateSubscriptionCostEstimate(&state, 100, 1500))
	receipt := &SubscriptionCostReset{Key: "reset", OccurredAt: now.Add(5 * time.Minute)}
	stale, ok := AdvanceSubscriptionCostCycle(state, CarpoolResetObservation{
		ObservedAt: now.Add(10 * time.Minute), ResetAt: reset, Utilization: 100,
	}, receipt, time.Time{})
	require.True(t, ok)
	require.True(t, stale.PendingReset)
	require.Nil(t, UpdateSubscriptionCostEstimate(&stale, 100, 1500))
	fresh, ok := AdvanceSubscriptionCostCycle(stale, CarpoolResetObservation{
		ObservedAt: now.Add(20 * time.Minute), ResetAt: reset, Utilization: 10,
	}, receipt, time.Time{})
	require.True(t, ok)
	require.Equal(t, receipt.OccurredAt, fresh.CycleStart)
	require.Equal(t, 1100.0, *UpdateSubscriptionCostEstimate(&fresh, 10, 110).EstimatedTotalCost)
}
