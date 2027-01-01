package rewards

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pauluswi/rewardflow/internal/domain"
	"github.com/pauluswi/rewardflow/internal/store"
)

func TestEngineSelectsHighestQualifyingTier(t *testing.T) {
	tests := []struct {
		duration int64
		eligible bool
		amount   int64
		reason   string
	}{
		{duration: 299, reason: domain.RewardReasonActivityTooShort},
		{duration: 300, eligible: true, amount: 50, reason: domain.RewardReasonEligible},
		{duration: 599, eligible: true, amount: 50, reason: domain.RewardReasonEligible},
		{duration: 600, eligible: true, amount: 100, reason: domain.RewardReasonEligible},
		{duration: 1799, eligible: true, amount: 100, reason: domain.RewardReasonEligible},
		{duration: 1800, eligible: true, amount: 350, reason: domain.RewardReasonEligible},
	}
	for _, tt := range tests {
		t.Run(time.Duration(tt.duration).String(), func(t *testing.T) {
			state := newStore(t, 0, 0)
			seedRules(t, state, "v1", true)
			event := accept(t, state, "event-tier", "user-1", tt.duration)
			engine, err := NewEngine(state)
			if err != nil {
				t.Fatal(err)
			}
			if err := engine.Process(context.Background(), acceptedEvent(state, event)); err != nil {
				t.Fatal(err)
			}
			decision, exists := state.Decision(event.PublisherID, event.EventID, event.CampaignID)
			if !exists {
				t.Fatal("reward decision was not persisted")
			}
			if decision.Eligible != tt.eligible || decision.Amount != tt.amount || decision.ReasonCode != tt.reason {
				t.Fatalf("decision = %#v; want eligible=%t amount=%d reason=%s", decision, tt.eligible, tt.amount, tt.reason)
			}
			_, hasReward := state.Reward(event.PublisherID, event.EventID, event.CampaignID, "v1")
			if hasReward != tt.eligible {
				t.Fatalf("reward exists = %t, want %t", hasReward, tt.eligible)
			}
		})
	}
}

func TestEngineRecordsNoActiveRule(t *testing.T) {
	state := newStore(t, 0, 0)
	event := accept(t, state, "event-no-rule", "user-1", 900)
	engine, err := NewEngine(state)
	if err != nil {
		t.Fatal(err)
	}
	if err := engine.Process(context.Background(), acceptedEvent(state, event)); err != nil {
		t.Fatal(err)
	}
	decision, exists := state.Decision(event.PublisherID, event.EventID, event.CampaignID)
	if !exists || decision.Eligible || decision.ReasonCode != domain.RewardReasonNoActiveRule {
		t.Fatalf("decision = %#v, exists = %t; want no-active-rule result", decision, exists)
	}
}

func TestEngineUsesActivatedRuleVersion(t *testing.T) {
	state := newStore(t, 0, 0)
	seedRules(t, state, "v1", true)
	seedRules(t, state, "v2", false)
	if err := state.ActivateRewardRuleVersion("campaign-1", "GAME_SESSION_COMPLETED", "v2"); err != nil {
		t.Fatal(err)
	}
	rules := state.RewardRulesFor("campaign-1", "GAME_SESSION_COMPLETED")
	if len(rules) != 3 || rules[0].Version != "v2" {
		t.Fatalf("active rules = %#v; want v2 tiers", rules)
	}
	event := accept(t, state, "event-version", "user-1", 600)
	engine, err := NewEngine(state)
	if err != nil {
		t.Fatal(err)
	}
	if err := engine.Process(context.Background(), acceptedEvent(state, event)); err != nil {
		t.Fatal(err)
	}
	decision, _ := state.Decision(event.PublisherID, event.EventID, event.CampaignID)
	if decision.RuleVersion != "v2" {
		t.Fatalf("rule version = %q, want v2", decision.RuleVersion)
	}
}

func TestEngineEnforcesPerUserAndCampaignLimits(t *testing.T) {
	t.Run("per user", func(t *testing.T) {
		state := newStore(t, 1, 0)
		seedRules(t, state, "v1", true)
		engine, _ := NewEngine(state)
		first := accept(t, state, "event-user-1", "user-1", 300)
		second := accept(t, state, "event-user-2", "user-1", 300)
		process(t, engine, state, first)
		process(t, engine, state, second)
		decision, _ := state.Decision(second.PublisherID, second.EventID, second.CampaignID)
		if decision.Eligible || decision.ReasonCode != domain.RewardReasonUserLimitReached {
			t.Fatalf("second decision = %#v; want user cap rejection", decision)
		}
	})
	t.Run("campaign total", func(t *testing.T) {
		state := newStore(t, 0, 1)
		seedRules(t, state, "v1", true)
		engine, _ := NewEngine(state)
		first := accept(t, state, "event-total-1", "user-1", 300)
		second := accept(t, state, "event-total-2", "user-2", 300)
		process(t, engine, state, first)
		process(t, engine, state, second)
		decision, _ := state.Decision(second.PublisherID, second.EventID, second.CampaignID)
		if decision.Eligible || decision.ReasonCode != domain.RewardReasonCampaignLimitHit {
			t.Fatalf("second decision = %#v; want campaign cap rejection", decision)
		}
	})
}

func TestEngineConcurrentDuplicateProcessingCreatesOneReward(t *testing.T) {
	state := newStore(t, 0, 0)
	seedRules(t, state, "v1", true)
	event := accept(t, state, "event-concurrent", "user-1", 600)
	engine, err := NewEngine(state)
	if err != nil {
		t.Fatal(err)
	}
	outbox := acceptedEvent(state, event)
	const workers = 32
	var successes atomic.Int32
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := engine.Process(context.Background(), outbox); err != nil {
				errs <- err
				return
			}
			successes.Add(1)
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("Process() error = %v", err)
	}
	if successes.Load() != workers {
		t.Fatalf("successful processing calls = %d, want %d", successes.Load(), workers)
	}
	if got := len(state.PendingOutbox(10)); got != 2 {
		t.Fatalf("pending outbox count = %d, want accepted and one payout", got)
	}
	if _, exists := state.Reward(event.PublisherID, event.EventID, event.CampaignID, "v1"); !exists {
		t.Fatal("reward was not committed")
	}
}

func TestCommitRejectsStaleActiveRuleSelection(t *testing.T) {
	state := newStore(t, 0, 0)
	seedRules(t, state, "v1", true)
	seedRules(t, state, "v2", false)
	event := accept(t, state, "event-stale", "user-1", 1800)
	oldDecision := domain.RewardDecision{
		PublisherID: event.PublisherID, EventID: event.EventID, CampaignID: event.CampaignID,
		RuleID: "v1-tier-3", RuleVersion: "v1", Eligible: true,
		ReasonCode: domain.RewardReasonEligible, Amount: 350, Unit: "points",
		EvaluatedAt: time.Now().UTC(),
	}
	oldReward := domain.RewardLedgerEntry{
		RewardID: rewardID(event), PublisherID: event.PublisherID, UserID: event.UserID,
		CampaignID: event.CampaignID, EventID: event.EventID, RuleVersion: "v1",
		Amount: 350, Unit: "points", CreatedAt: oldDecision.EvaluatedAt, Status: domain.RewardPosted,
	}
	if err := state.ActivateRewardRuleVersion("campaign-1", "GAME_SESSION_COMPLETED", "v2"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := state.CommitRewardDecision(event, oldDecision, &oldReward, "corr-test"); !errors.Is(err, store.ErrRewardRuleChanged) {
		t.Fatalf("CommitRewardDecision() error = %v; want %v", err, store.ErrRewardRuleChanged)
	}
}

func newStore(t *testing.T, perUser, total int) *store.MemoryStore {
	t.Helper()
	state := store.NewMemoryStore()
	if err := state.AddPublisher(domain.Publisher{
		ID: "publisher-1", Name: "Publisher", Status: domain.PublisherActive,
		AllowedEventTypes: []string{"GAME_SESSION_COMPLETED"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := state.AddCampaign(domain.Campaign{
		ID: "campaign-1", PublisherID: "publisher-1", Name: "Campaign",
		Status: domain.CampaignActive, MaxRewardsPerUser: perUser, MaxRewardsTotal: total,
	}); err != nil {
		t.Fatal(err)
	}
	return state
}

func seedRules(t *testing.T, state *store.MemoryStore, version string, enabled bool) {
	t.Helper()
	for i, tier := range []struct {
		minimum int64
		amount  int64
	}{{300, 50}, {600, 100}, {1800, 350}} {
		rule := domain.RewardRule{
			ID: fmt.Sprintf("%s-tier-%d", version, i+1), CampaignID: "campaign-1",
			Version: version, EventType: "GAME_SESSION_COMPLETED",
			MinimumDurationSeconds: tier.minimum, RewardAmount: tier.amount, RewardUnit: "points",
			Enabled: enabled,
		}
		if err := state.AddRewardRule(rule); err != nil {
			t.Fatal(err)
		}
	}
}

func accept(t *testing.T, state *store.MemoryStore, eventID, userID string, duration int64) domain.EngagementEvent {
	t.Helper()
	event := domain.EngagementEvent{
		PublisherID: "publisher-1", EventID: eventID, UserID: userID, CampaignID: "campaign-1",
		EventType: "GAME_SESSION_COMPLETED", DurationSeconds: duration,
		OccurredAt: time.Date(2026, 12, 31, 8, 0, 0, 0, time.UTC),
	}
	if _, created, err := state.AcceptEngagement(event, "corr-test"); err != nil || !created {
		t.Fatalf("AcceptEngagement() created = %t, error = %v", created, err)
	}
	return event
}

func acceptedEvent(state *store.MemoryStore, engagement domain.EngagementEvent) domain.OutboxEvent {
	for _, event := range state.PendingOutbox(100) {
		if event.EventType == domain.EventEngagementAccepted && event.Engagement.EventID == engagement.EventID {
			return event
		}
	}
	panic("accepted engagement outbox event missing")
}

func process(t *testing.T, engine *Engine, state *store.MemoryStore, event domain.EngagementEvent) {
	t.Helper()
	if err := engine.Process(context.Background(), acceptedEvent(state, event)); err != nil {
		t.Fatal(err)
	}
}
