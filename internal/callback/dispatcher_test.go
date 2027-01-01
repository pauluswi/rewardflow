package callback

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pauluswi/rewardflow/internal/domain"
	"github.com/pauluswi/rewardflow/internal/store"
)

func TestDispatcherDeliversSignedCallback(t *testing.T) {
	const secret = "local-test-secret"
	simulator, server, state, delivery := callbackFixture(t, secret)
	defer server.Close()
	dispatcher := newTestDispatcher(t, state, 3, 100*time.Millisecond)

	if err := dispatcher.DispatchDue(context.Background()); err != nil {
		t.Fatal(err)
	}
	stored, exists := state.CallbackDelivery(delivery.ID)
	if !exists || stored.Status != domain.CallbackSucceeded || stored.AttemptCount != 1 {
		t.Fatalf("delivery = %#v, exists = %t; want succeeded after one attempt", stored, exists)
	}
	history := simulator.History()
	if len(history) != 1 ||
		history[0].RewardID != delivery.RewardID ||
		history[0].PublisherID != delivery.PublisherID ||
		history[0].IdempotencyKey != delivery.IdempotencyKey ||
		history[0].Amount != delivery.Reward.Amount {
		t.Fatalf("callback history = %#v, want the queued reward payload", history)
	}
	attempts := state.CallbackAttempts(delivery.ID)
	if len(attempts) != 1 || attempts[0].StatusCode != http.StatusOK || attempts[0].Error != "" {
		t.Fatalf("callback attempts = %#v, want successful HTTP 200 attempt", attempts)
	}
}

func TestDispatcherProcessesConfiguredConcurrency(t *testing.T) {
	const secret = "parallel-test-secret"
	var arrivals atomic.Int64
	released := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if arrivals.Add(1) == 2 {
			close(released)
		}
		select {
		case <-released:
			w.WriteHeader(http.StatusOK)
		case <-time.After(time.Second):
			http.Error(w, "second delivery did not arrive concurrently", http.StatusGatewayTimeout)
		}
	}))
	defer server.Close()

	state := store.NewMemoryStore()
	if err := state.AddPublisher(domain.Publisher{
		ID: "publisher-1", Name: "Publisher", Status: domain.PublisherActive,
		AllowedEventTypes: []string{"GAME_SESSION_COMPLETED"},
		CallbackURL:       server.URL, CallbackSecret: secret,
	}); err != nil {
		t.Fatal(err)
	}
	if err := state.AddCampaign(domain.Campaign{
		ID: "campaign-1", PublisherID: "publisher-1", Name: "Campaign", Status: domain.CampaignActive,
	}); err != nil {
		t.Fatal(err)
	}
	rule := domain.RewardRule{
		ID: "rule-1", CampaignID: "campaign-1", Version: "v1",
		EventType: "GAME_SESSION_COMPLETED", MinimumDurationSeconds: 1,
		RewardAmount: 50, RewardUnit: "points", Enabled: true,
	}
	if err := state.AddRewardRule(rule); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 2; i++ {
		event := domain.EngagementEvent{
			PublisherID: "publisher-1", EventID: "event-" + strconv.Itoa(i),
			UserID: "user-" + strconv.Itoa(i), CampaignID: "campaign-1",
			EventType: "GAME_SESSION_COMPLETED", DurationSeconds: 10,
			OccurredAt: time.Now().UTC(),
		}
		if _, _, err := state.AcceptEngagement(event, "correlation-"+strconv.Itoa(i)); err != nil {
			t.Fatal(err)
		}
		reward := domain.RewardLedgerEntry{
			RewardID: "reward-" + strconv.Itoa(i), PublisherID: event.PublisherID,
			UserID: event.UserID, CampaignID: event.CampaignID, EventID: event.EventID,
			RuleVersion: rule.Version, Amount: rule.RewardAmount, Unit: rule.RewardUnit,
			CreatedAt: time.Now().UTC(), Status: domain.RewardPosted,
		}
		decision := domain.RewardDecision{
			PublisherID: event.PublisherID, EventID: event.EventID, CampaignID: event.CampaignID,
			RuleID: rule.ID, RuleVersion: rule.Version, Eligible: true,
			ReasonCode: domain.RewardReasonEligible, Amount: rule.RewardAmount,
			Unit: rule.RewardUnit, EvaluatedAt: reward.CreatedAt,
		}
		if _, _, err := state.CommitRewardDecision(event, decision, &reward, "correlation-"+strconv.Itoa(i)); err != nil {
			t.Fatal(err)
		}
		if _, _, err := state.EnqueueCallback(reward, event.OccurredAt, "correlation-"+strconv.Itoa(i)); err != nil {
			t.Fatal(err)
		}
	}

	dispatcher, err := NewDispatcher(state, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{
		ConnectTimeout: time.Second, PollInterval: time.Millisecond, RequestTimeout: 2 * time.Second,
		InitialBackoff: time.Millisecond, MaxBackoff: time.Millisecond, MaxAttempts: 1,
		BatchSize: 2, Concurrency: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := dispatcher.DispatchDue(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := arrivals.Load(); got != 2 {
		t.Fatalf("concurrent callback requests = %d, want 2", got)
	}
	for i := 1; i <= 2; i++ {
		delivery, exists := state.CallbackDelivery("reward-" + strconv.Itoa(i))
		if !exists || delivery.Status != domain.CallbackSucceeded {
			t.Fatalf("delivery %d = %#v, exists = %t; want succeeded", i, delivery, exists)
		}
	}
}

func TestDispatcherRetriesAndPreservesIdempotencyKey(t *testing.T) {
	const secret = "local-test-secret"
	simulator, server, state, delivery := callbackFixture(t, secret)
	defer server.Close()
	if err := simulator.SetResponses(
		SimulatedResponse{StatusCode: http.StatusTooManyRequests, RetryAfter: "0"},
	); err != nil {
		t.Fatal(err)
	}
	dispatcher := newTestDispatcher(t, state, 3, 100*time.Millisecond)

	if err := dispatcher.DispatchDue(context.Background()); err != nil {
		t.Fatal(err)
	}
	first, _ := state.CallbackDelivery(delivery.ID)
	if first.Status != domain.CallbackPending || first.CycleAttemptCount != 1 {
		t.Fatalf("after retryable response, delivery = %#v; want pending", first)
	}
	if err := dispatcher.DispatchDue(context.Background()); err != nil {
		t.Fatal(err)
	}
	second, _ := state.CallbackDelivery(delivery.ID)
	if second.Status != domain.CallbackSucceeded || second.AttemptCount != 2 {
		t.Fatalf("after retry, delivery = %#v; want succeeded with two attempts", second)
	}
	if simulator.RequestCount() != 2 || simulator.EffectCount() != 1 {
		t.Fatalf("requests = %d, effects = %d; want 2 requests and one effect", simulator.RequestCount(), simulator.EffectCount())
	}
	attempts := state.CallbackAttempts(delivery.ID)
	if len(attempts) != 2 || attempts[0].StatusCode != http.StatusTooManyRequests || attempts[1].StatusCode != http.StatusOK {
		t.Fatalf("callback attempts = %#v, want 429 then 200", attempts)
	}
	if second.IdempotencyKey != delivery.IdempotencyKey {
		t.Fatalf("retry idempotency key = %q, want %q", second.IdempotencyKey, delivery.IdempotencyKey)
	}
}

func TestDispatcherTimeoutRetryDoesNotRepeatPublisherEffect(t *testing.T) {
	const secret = "local-test-secret"
	simulator, server, state, delivery := callbackFixture(t, secret)
	defer server.Close()
	if err := simulator.SetResponses(SimulatedResponse{
		StatusCode: http.StatusOK,
		Delay:      100 * time.Millisecond,
	}); err != nil {
		t.Fatal(err)
	}
	dispatcher := newTestDispatcher(t, state, 3, 20*time.Millisecond)

	if err := dispatcher.DispatchDue(context.Background()); err != nil {
		t.Fatal(err)
	}
	first, _ := state.CallbackDelivery(delivery.ID)
	if first.Status != domain.CallbackPending {
		t.Fatalf("after timed-out response, delivery status = %q, want pending", first.Status)
	}
	dispatchUntil(t, dispatcher, state, delivery.ID, domain.CallbackSucceeded)
	final, _ := state.CallbackDelivery(delivery.ID)
	if final.AttemptCount != 2 || simulator.RequestCount() != 2 || simulator.EffectCount() != 1 {
		t.Fatalf("attempts=%d requests=%d effects=%d; want 2, 2, 1", final.AttemptCount, simulator.RequestCount(), simulator.EffectCount())
	}
}

func TestDispatcherDeadLettersAndReplaysDelivery(t *testing.T) {
	const secret = "local-test-secret"
	simulator, server, state, delivery := callbackFixture(t, secret)
	defer server.Close()
	if err := simulator.SetResponses(
		SimulatedResponse{StatusCode: http.StatusInternalServerError},
		SimulatedResponse{StatusCode: http.StatusInternalServerError},
	); err != nil {
		t.Fatal(err)
	}
	dispatcher := newTestDispatcher(t, state, 2, 100*time.Millisecond)

	if err := dispatcher.DispatchDue(context.Background()); err != nil {
		t.Fatal(err)
	}
	dispatchUntil(t, dispatcher, state, delivery.ID, domain.CallbackDead)
	dead, _ := state.CallbackDelivery(delivery.ID)
	if dead.AttemptCount != 2 || len(state.CallbackAttempts(delivery.ID)) != 2 {
		t.Fatalf("dead delivery = %#v; want two persisted attempts", dead)
	}
	if err := dispatcher.Replay(delivery.ID); err != nil {
		t.Fatal(err)
	}
	dispatchUntil(t, dispatcher, state, delivery.ID, domain.CallbackSucceeded)
	replayed, _ := state.CallbackDelivery(delivery.ID)
	if replayed.AttemptCount != 3 || replayed.CycleAttemptCount != 1 {
		t.Fatalf("replayed delivery = %#v; want three total attempts and one in replay cycle", replayed)
	}
	if got := simulator.EffectCount(); got != 1 {
		t.Fatalf("publisher effects = %d, want one", got)
	}
}

func TestDispatcherMarksPermanentResponseDeadImmediately(t *testing.T) {
	simulator, server, state, delivery := callbackFixture(t, "local-test-secret")
	defer server.Close()
	if err := simulator.SetResponses(SimulatedResponse{StatusCode: http.StatusBadRequest}); err != nil {
		t.Fatal(err)
	}
	dispatcher := newTestDispatcher(t, state, 5, 100*time.Millisecond)
	if err := dispatcher.DispatchDue(context.Background()); err != nil {
		t.Fatal(err)
	}
	stored, _ := state.CallbackDelivery(delivery.ID)
	if stored.Status != domain.CallbackDead || stored.AttemptCount != 1 {
		t.Fatalf("delivery = %#v; want immediate dead-letter after HTTP 400", stored)
	}
}

func TestParseRetryAfter(t *testing.T) {
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		value string
		want  time.Duration
		ok    bool
	}{
		{value: "3", want: 3 * time.Second, ok: true},
		{value: "0", want: 0, ok: true},
		{value: now.Add(5 * time.Second).Format(http.TimeFormat), want: 5 * time.Second, ok: true},
		{value: now.Add(-time.Second).Format(http.TimeFormat), ok: false},
		{value: "invalid", ok: false},
	}
	for _, tt := range tests {
		got, ok := parseRetryAfter(tt.value, now)
		if got != tt.want || ok != tt.ok {
			t.Errorf("parseRetryAfter(%q) = (%s, %t), want (%s, %t)", tt.value, got, ok, tt.want, tt.ok)
		}
	}
	if _, ok := parseRetryAfter("999999999999999999999999999", now); ok {
		t.Fatal("overflowing Retry-After unexpectedly accepted")
	}
}

func callbackFixture(t *testing.T, secret string) (*Simulator, *httptest.Server, *store.MemoryStore, domain.CallbackDelivery) {
	t.Helper()
	simulator, err := NewSimulator(secret, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(simulator.Handler())
	state := store.NewMemoryStore()
	if err := state.AddPublisher(domain.Publisher{
		ID: "publisher-1", Name: "Publisher", Status: domain.PublisherActive,
		AllowedEventTypes: []string{"GAME_SESSION_COMPLETED"},
		CallbackURL:       server.URL, CallbackSecret: secret,
	}); err != nil {
		t.Fatal(err)
	}
	if err := state.AddCampaign(domain.Campaign{
		ID: "campaign-1", PublisherID: "publisher-1", Name: "Campaign", Status: domain.CampaignActive,
	}); err != nil {
		t.Fatal(err)
	}
	rule := domain.RewardRule{
		ID: "rule-1", CampaignID: "campaign-1", Version: "v1",
		EventType: "GAME_SESSION_COMPLETED", MinimumDurationSeconds: 300,
		RewardAmount: 50, RewardUnit: "points", Enabled: true,
	}
	if err := state.AddRewardRule(rule); err != nil {
		t.Fatal(err)
	}
	event := domain.EngagementEvent{
		PublisherID: "publisher-1", EventID: "event-1", UserID: "user-1",
		CampaignID: "campaign-1", EventType: "GAME_SESSION_COMPLETED",
		DurationSeconds: 600, OccurredAt: time.Now().UTC().Truncate(time.Second),
	}
	if _, _, err := state.AcceptEngagement(event, "correlation-1"); err != nil {
		t.Fatal(err)
	}
	reward := domain.RewardLedgerEntry{
		RewardID: "reward-1", PublisherID: event.PublisherID, UserID: event.UserID,
		CampaignID: event.CampaignID, EventID: event.EventID, RuleVersion: "v1",
		Amount: 50, Unit: "points", CreatedAt: time.Now().UTC(), Status: domain.RewardPosted,
	}
	decision := domain.RewardDecision{
		PublisherID: event.PublisherID, EventID: event.EventID, CampaignID: event.CampaignID,
		RuleID: rule.ID, RuleVersion: rule.Version, Eligible: true,
		ReasonCode: domain.RewardReasonEligible, Amount: rule.RewardAmount, Unit: rule.RewardUnit,
		EvaluatedAt: reward.CreatedAt,
	}
	if _, _, err := state.CommitRewardDecision(event, decision, &reward, "correlation-1"); err != nil {
		t.Fatal(err)
	}
	delivery, created, err := state.EnqueueCallback(reward, event.OccurredAt, "correlation-1")
	if err != nil || !created {
		t.Fatalf("EnqueueCallback() created = %t, error = %v", created, err)
	}
	return simulator, server, state, delivery
}

func newTestDispatcher(t *testing.T, state *store.MemoryStore, maxAttempts int, requestTimeout time.Duration) *Dispatcher {
	t.Helper()
	dispatcher, err := NewDispatcher(state, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{
		ConnectTimeout: time.Second,
		PollInterval:   time.Millisecond,
		RequestTimeout: requestTimeout,
		InitialBackoff: time.Millisecond,
		MaxBackoff:     5 * time.Millisecond,
		MaxAttempts:    maxAttempts,
		BatchSize:      10,
	})
	if err != nil {
		t.Fatal(err)
	}
	return dispatcher
}

func dispatchUntil(
	t *testing.T,
	dispatcher *Dispatcher,
	state *store.MemoryStore,
	id string,
	want domain.CallbackDeliveryStatus,
) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		delivery, exists := state.CallbackDelivery(id)
		if !exists {
			t.Fatal("callback delivery disappeared")
		}
		if delivery.Status == want {
			return
		}
		if delivery.Status == domain.CallbackPending && !delivery.NextAttemptAt.After(time.Now()) {
			if err := dispatcher.DispatchDue(context.Background()); err != nil {
				t.Fatal(err)
			}
		} else {
			time.Sleep(time.Millisecond)
		}
	}
	delivery, _ := state.CallbackDelivery(id)
	t.Fatalf("delivery status = %q, want %q; attempts = %#v", delivery.Status, want, state.CallbackAttempts(id))
}
