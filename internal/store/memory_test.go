package store

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pauluswi/rewardflow/internal/domain"
)

func TestAcceptEngagementIsIdempotent(t *testing.T) {
	s := newSeededStore(t)
	event := testEngagement()
	event.Traceparent = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"

	first, created, err := s.AcceptEngagement(event, "corr-test")
	if err != nil {
		t.Fatalf("AcceptEngagement() error = %v", err)
	}
	if !created {
		t.Fatal("first AcceptEngagement() created = false, want true")
	}

	duplicate := event
	duplicate.Traceparent = "00-11111111111111111111111111111111-2222222222222222-01"
	second, created, err := s.AcceptEngagement(duplicate, "corr-test")
	if err != nil {
		t.Fatalf("duplicate AcceptEngagement() error = %v", err)
	}
	if created {
		t.Fatal("duplicate AcceptEngagement() created = true, want false")
	}
	if second != first {
		t.Fatalf("duplicate returned %#v, want original %#v", second, first)
	}
	pending := s.PendingOutbox(10)
	if len(pending) != 1 {
		t.Fatalf("pending outbox count = %d, want 1", len(pending))
	}
	if pending[0].EventType != "engagement.accepted.v1" ||
		pending[0].AggregateID != event.EventID ||
		pending[0].CorrelationID != "corr-test" ||
		pending[0].Engagement != event {
		t.Fatalf("outbox event = %#v, does not match accepted event", pending[0])
	}

	event.DurationSeconds++
	if _, _, err := s.AcceptEngagement(event, "corr-test"); !errors.Is(err, ErrIdempotencyConflict) {
		t.Fatalf("conflicting duplicate error = %v, want %v", err, ErrIdempotencyConflict)
	}
}

func TestAcceptEngagementRequiresCorrelationID(t *testing.T) {
	s := newSeededStore(t)
	if _, _, err := s.AcceptEngagement(testEngagement(), " "); !errors.Is(err, domain.ErrInvalidRecord) {
		t.Fatalf("AcceptEngagement() error = %v, want %v", err, domain.ErrInvalidRecord)
	}
	if pending := s.PendingOutbox(10); len(pending) != 0 {
		t.Fatalf("pending outbox count = %d, want 0", len(pending))
	}
}

func TestMarkOutboxPublishedRemovesEventFromPending(t *testing.T) {
	s := newSeededStore(t)
	event, _, err := s.AcceptEngagement(testEngagement(), "corr-test")
	if err != nil {
		t.Fatal(err)
	}
	outboxID := outboxEventID(event.PublisherID, event.EventID, domain.EventEngagementAccepted)
	if err := s.MarkOutboxPublished(outboxID); err != nil {
		t.Fatalf("MarkOutboxPublished() error = %v", err)
	}
	if pending := s.PendingOutbox(10); len(pending) != 0 {
		t.Fatalf("pending outbox count = %d, want 0", len(pending))
	}
	if err := s.MarkOutboxPublished("missing"); !errors.Is(err, ErrOutboxEventNotFound) {
		t.Fatalf("MarkOutboxPublished(missing) error = %v, want %v", err, ErrOutboxEventNotFound)
	}
}

func TestAcceptEngagementRejectsPublisherCampaignMismatch(t *testing.T) {
	s := newSeededStore(t)
	if err := s.AddPublisher(domain.Publisher{
		ID: "publisher-2", Name: "Publisher Two", Status: domain.PublisherActive,
		AllowedEventTypes: []string{"GAME_SESSION_COMPLETED"},
	}); err != nil {
		t.Fatal(err)
	}

	event := testEngagement()
	event.PublisherID = "publisher-2"
	if _, _, err := s.AcceptEngagement(event, "corr-test"); !errors.Is(err, ErrPublisherCampaignMismatch) {
		t.Fatalf("AcceptEngagement() error = %v, want %v", err, ErrPublisherCampaignMismatch)
	}
}

func TestAddRewardRuleSupportsTiersAndRejectsDuplicateTier(t *testing.T) {
	s := newSeededStore(t)
	rule := domain.RewardRule{
		ID: "rule-1", CampaignID: "campaign-1", Version: "v1",
		EventType: "GAME_SESSION_COMPLETED", MinimumDurationSeconds: 300,
		RewardAmount: 50, RewardUnit: "points", Enabled: true,
	}
	if err := s.AddRewardRule(rule); err != nil {
		t.Fatalf("AddRewardRule() error = %v", err)
	}

	duplicate := rule
	duplicate.ID = "rule-2"
	duplicate.RewardAmount = 100
	if err := s.AddRewardRule(duplicate); !errors.Is(err, ErrDuplicateRewardRule) {
		t.Fatalf("AddRewardRule() error = %v, want %v", err, ErrDuplicateRewardRule)
	}
	tier := rule
	tier.ID = "rule-3"
	tier.MinimumDurationSeconds = 600
	tier.RewardAmount = 100
	if err := s.AddRewardRule(tier); err != nil {
		t.Fatalf("AddRewardRule(tier) error = %v", err)
	}
}

func TestCommitRewardDecisionIsAtomicAndIdempotent(t *testing.T) {
	s := newSeededStore(t)
	event, decision, reward := seedRewardDecision(t, s)
	first, created, err := s.CommitRewardDecision(event, decision, &reward, "corr-test")
	if err != nil || !created {
		t.Fatalf("CommitRewardDecision() created = %t, error = %v; want true, nil", created, err)
	}
	second, created, err := s.CommitRewardDecision(event, decision, &reward, "corr-retry")
	if err != nil || created || second != first {
		t.Fatalf("duplicate CommitRewardDecision() decision = %#v, created = %t, error = %v", second, created, err)
	}
	stored, exists := s.Reward(reward.PublisherID, reward.EventID, reward.CampaignID, reward.RuleVersion)
	if !exists {
		t.Fatal("Reward() did not find created ledger entry")
	}
	if stored != reward {
		t.Fatalf("stored reward = %#v, want original %#v", stored, reward)
	}
	if got := len(s.PendingOutbox(10)); got != 2 {
		t.Fatalf("pending outbox count = %d, want accepted and payout events", got)
	}
	decisionStored, exists := s.Decision(event.PublisherID, event.EventID, event.CampaignID)
	if !exists || decisionStored != first {
		t.Fatalf("stored decision = %#v, exists = %t, want %#v", decisionStored, exists, first)
	}
}

func TestCommitRewardDecisionRequiresAcceptedSourceEvent(t *testing.T) {
	s := newSeededStore(t)
	event, decision, reward := seedRewardDecision(t, s)
	fresh := NewMemoryStore()
	if _, _, err := fresh.CommitRewardDecision(event, decision, &reward, "corr-test"); !errors.Is(err, ErrEventNotFound) {
		t.Fatalf("CommitRewardDecision() error = %v, want %v", err, ErrEventNotFound)
	}
}

func TestCallbackDeliveryClaimAttemptAndReplay(t *testing.T) {
	s := newSeededStore(t)
	event, decision, reward := seedRewardDecision(t, s)
	if _, _, err := s.CommitRewardDecision(event, decision, &reward, "corr-test"); err != nil {
		t.Fatal(err)
	}
	delivery, created, err := s.EnqueueCallback(reward, event.OccurredAt, "corr-test")
	if err != nil || !created {
		t.Fatalf("EnqueueCallback() created = %t, error = %v", created, err)
	}
	duplicate, created, err := s.EnqueueCallback(reward, event.OccurredAt, "corr-retry")
	if err != nil || created || duplicate.ID != delivery.ID {
		t.Fatalf("duplicate EnqueueCallback() = %#v, created = %t, error = %v", duplicate, created, err)
	}

	now := time.Now().UTC().Add(time.Second)
	claimed, err := s.ClaimCallbackDeliveries(now, time.Second, 1)
	if err != nil || len(claimed) != 1 || claimed[0].Status != domain.CallbackSending {
		t.Fatalf("ClaimCallbackDeliveries() = %#v, error = %v; want one sending delivery", claimed, err)
	}
	claimedAgain, err := s.ClaimCallbackDeliveries(now, time.Second, 1)
	if err != nil || len(claimedAgain) != 0 {
		t.Fatalf("duplicate claim = %#v, error = %v; want no leased delivery", claimedAgain, err)
	}
	reclaimed, err := s.ClaimCallbackDeliveries(now.Add(2*time.Second), time.Second, 1)
	if err != nil || len(reclaimed) != 1 {
		t.Fatalf("expired lease claim = %#v, error = %v; want one delivery", reclaimed, err)
	}
	attempt := domain.CallbackAttempt{
		DeliveryID: delivery.ID, AttemptNumber: 1, StatusCode: 400,
		Error: "permanent response", AttemptedAt: now.Add(2 * time.Second),
	}
	if err := s.RecordCallbackAttempt(delivery.ID, attempt, domain.CallbackDead, time.Time{}); err != nil {
		t.Fatalf("RecordCallbackAttempt() error = %v", err)
	}
	if err := s.ReplayCallbackDelivery(delivery.ID, now.Add(3*time.Second)); err != nil {
		t.Fatalf("ReplayCallbackDelivery() error = %v", err)
	}
	replayed, exists := s.CallbackDelivery(delivery.ID)
	if !exists ||
		replayed.Status != domain.CallbackPending ||
		replayed.AttemptCount != 1 ||
		replayed.CycleAttemptCount != 0 ||
		len(s.CallbackAttempts(delivery.ID)) != 1 ||
		s.PendingCallbackCount() != 1 {
		t.Fatalf("replayed delivery = %#v; want pending with preserved history", replayed)
	}
}

func TestConcurrentDuplicateEngagementsCreateOneRecord(t *testing.T) {
	s := newSeededStore(t)
	const workers = 32

	var created atomic.Int32
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, wasCreated, err := s.AcceptEngagement(testEngagement(), "corr-test")
			if err != nil {
				errs <- err
				return
			}
			if wasCreated {
				created.Add(1)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("AcceptEngagement() error = %v", err)
	}
	if got := created.Load(); got != 1 {
		t.Fatalf("created count = %d, want 1", got)
	}
}

func TestConcurrentDuplicateRewardDecisionsCreateOneLedgerEntry(t *testing.T) {
	s := newSeededStore(t)
	event, decision, reward := seedRewardDecision(t, s)
	const workers = 32

	var created atomic.Int32
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, wasCreated, err := s.CommitRewardDecision(event, decision, &reward, "corr-test")
			if err != nil {
				errs <- err
				return
			}
			if wasCreated {
				created.Add(1)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("CommitRewardDecision() error = %v", err)
	}
	if got := created.Load(); got != 1 {
		t.Fatalf("created count = %d, want 1", got)
	}
}

func TestMemoryStoreStartsEmpty(t *testing.T) {
	first := newSeededStore(t)
	if _, _, err := first.AcceptEngagement(testEngagement(), "corr-test"); err != nil {
		t.Fatal(err)
	}

	second := NewMemoryStore()
	if _, exists := second.Engagement("publisher-1", "event-1"); exists {
		t.Fatal("new store unexpectedly contains state from another store")
	}
}

func TestPublisherReportsFilterAndAggregateStoredRecords(t *testing.T) {
	s := newSeededStore(t)
	event, decision, reward := seedRewardDecision(t, s)
	if _, _, err := s.CommitRewardDecision(event, decision, &reward, "corr-test"); err != nil {
		t.Fatal(err)
	}
	delivery, created, err := s.EnqueueCallback(reward, event.OccurredAt, "corr-test")
	if err != nil || !created {
		t.Fatalf("EnqueueCallback() created=%t error=%v", created, err)
	}
	query := ReportQuery{
		Start: time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC),
		End:   time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC),
		Limit: 10,
	}

	rewards, totalRewards, err := s.PublisherRewards("publisher-1", query)
	if err != nil || totalRewards != 1 || len(rewards) != 1 || rewards[0].RewardID != reward.RewardID {
		t.Fatalf("PublisherRewards() = %#v total=%d error=%v", rewards, totalRewards, err)
	}
	deliveries, totalDeliveries, err := s.PublisherDeliveries("publisher-1", query)
	if err != nil || totalDeliveries != 1 || len(deliveries) != 1 ||
		deliveries[0].ID != delivery.ID || deliveries[0].Status != domain.CallbackPending {
		t.Fatalf("PublisherDeliveries() = %#v total=%d error=%v", deliveries, totalDeliveries, err)
	}
	stats, err := s.PublisherStatistics("publisher-1", query)
	if err != nil || stats.EngagementCount != 1 || stats.RewardCount != 1 ||
		stats.CallbackDeliveryCount != 1 || stats.CallbackDeliveries.Pending != 1 ||
		len(stats.RewardAmounts) != 1 || stats.RewardAmounts[0] != (RewardAmount{Unit: "points", Amount: 100}) {
		t.Fatalf("PublisherStatistics() = %#v error=%v", stats, err)
	}
	daily, totalDays, err := s.PublisherDailyReports("publisher-1", query)
	if err != nil || totalDays != 1 || len(daily) != 1 ||
		daily[0].Date != "2026-12-31" || daily[0].EngagementCount != 1 ||
		daily[0].RewardCount != 1 || daily[0].CallbackDeliveryCount != 1 {
		t.Fatalf("PublisherDailyReports() = %#v total=%d error=%v", daily, totalDays, err)
	}

	now := time.Now().UTC()
	claimed, err := s.ClaimCallbackDeliveries(now.Add(time.Second), time.Minute, 1)
	if err != nil || len(claimed) != 1 {
		t.Fatalf("ClaimCallbackDeliveries() = %#v error=%v", claimed, err)
	}
	attemptedAt := now.Add(2 * time.Second)
	if err := s.RecordCallbackAttempt(delivery.ID, domain.CallbackAttempt{
		DeliveryID: delivery.ID, AttemptNumber: 1, StatusCode: 200, AttemptedAt: attemptedAt,
	}, domain.CallbackSucceeded, time.Time{}); err != nil {
		t.Fatal(err)
	}
	deliveries, _, err = s.PublisherDeliveries("publisher-1", query)
	if err != nil || len(deliveries) != 1 || deliveries[0].Status != domain.CallbackSucceeded ||
		deliveries[0].LastStatusCode != 200 || deliveries[0].LastAttemptAt == nil ||
		!deliveries[0].LastAttemptAt.Equal(attemptedAt) {
		t.Fatalf("delivery report after success = %#v error=%v", deliveries, err)
	}
	stats, err = s.PublisherStatistics("publisher-1", query)
	if err != nil || stats.CallbackDeliveries.Succeeded != 1 ||
		stats.CallbackAttemptCount != 1 || stats.CallbackRetryCount != 0 {
		t.Fatalf("statistics after callback = %#v error=%v", stats, err)
	}
}

func newSeededStore(t *testing.T) *MemoryStore {
	t.Helper()
	s := NewMemoryStore()
	if err := s.AddPublisher(domain.Publisher{
		ID: "publisher-1", Name: "Publisher One", Status: domain.PublisherActive,
		AllowedEventTypes: []string{"GAME_SESSION_COMPLETED"},
		CallbackURL:       "http://127.0.0.1:8080/mock/publisher/callback",
		CallbackSecret:    "test-callback-secret",
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.AddCampaign(domain.Campaign{
		ID: "campaign-1", PublisherID: "publisher-1", Name: "Campaign One",
		Status: domain.CampaignActive,
	}); err != nil {
		t.Fatal(err)
	}
	return s
}

func testEngagement() domain.EngagementEvent {
	return domain.EngagementEvent{
		PublisherID:     "publisher-1",
		EventID:         "event-1",
		UserID:          "user-1",
		CampaignID:      "campaign-1",
		EventType:       "GAME_SESSION_COMPLETED",
		DurationSeconds: 600,
		OccurredAt:      time.Date(2026, 12, 31, 8, 0, 0, 0, time.UTC),
	}
}

func testReward() domain.RewardLedgerEntry {
	return domain.RewardLedgerEntry{
		RewardID:    "reward-1",
		PublisherID: "publisher-1",
		UserID:      "user-1",
		CampaignID:  "campaign-1",
		EventID:     "event-1",
		RuleVersion: "v1",
		Amount:      100,
		Unit:        "points",
		CreatedAt:   time.Date(2026, 12, 31, 8, 1, 0, 0, time.UTC),
		Status:      domain.RewardPosted,
	}
}

func seedRewardDecision(t *testing.T, s *MemoryStore) (domain.EngagementEvent, domain.RewardDecision, domain.RewardLedgerEntry) {
	t.Helper()
	rule := domain.RewardRule{
		ID: "rule-1", CampaignID: "campaign-1", Version: "v1",
		EventType: "GAME_SESSION_COMPLETED", MinimumDurationSeconds: 300,
		RewardAmount: 100, RewardUnit: "points", Enabled: true,
	}
	if err := s.AddRewardRule(rule); err != nil {
		t.Fatal(err)
	}
	event := testEngagement()
	if _, created, err := s.AcceptEngagement(event, "corr-test"); err != nil || !created {
		t.Fatalf("AcceptEngagement() created = %t, error = %v", created, err)
	}
	decision := domain.RewardDecision{
		PublisherID: event.PublisherID,
		EventID:     event.EventID,
		CampaignID:  event.CampaignID,
		RuleID:      rule.ID,
		RuleVersion: rule.Version,
		Eligible:    true,
		ReasonCode:  domain.RewardReasonEligible,
		Amount:      rule.RewardAmount,
		Unit:        rule.RewardUnit,
		EvaluatedAt: time.Date(2026, 12, 31, 8, 1, 0, 0, time.UTC),
	}
	reward := testReward()
	reward.Amount = rule.RewardAmount
	reward.CreatedAt = decision.EvaluatedAt
	return event, decision, reward
}
