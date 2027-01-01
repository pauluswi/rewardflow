package eventing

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

func TestOutboxPublisherPublishesThenMarksEvent(t *testing.T) {
	state := seededStore(t)
	if _, _, err := state.AcceptEngagement(testEngagement(), "corr-test"); err != nil {
		t.Fatal(err)
	}
	bus := newBus(t, 2, 1)
	publisher, err := NewOutboxPublisher(state, bus, 10, time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if err := publisher.PublishPending(context.Background()); err != nil {
		t.Fatalf("PublishPending() error = %v", err)
	}
	if pending := state.PendingOutbox(10); len(pending) != 0 {
		t.Fatalf("pending outbox count = %d, want 0", len(pending))
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	event, err := bus.Receive(ctx)
	if err != nil {
		t.Fatalf("Receive() error = %v", err)
	}
	if event.EventType != "engagement.accepted.v1" || event.CorrelationID != "corr-test" {
		t.Fatalf("received event = %#v", event)
	}
}

func TestOutboxPublisherRestartRecoversPendingEvent(t *testing.T) {
	state := seededStore(t)
	first, _, err := state.AcceptEngagement(testEngagement(), "corr-1")
	if err != nil {
		t.Fatal(err)
	}
	secondEngagement := testEngagement()
	secondEngagement.EventID = "event-2"
	if _, _, err := state.AcceptEngagement(secondEngagement, "corr-2"); err != nil {
		t.Fatal(err)
	}
	bus := newBus(t, 1, 1)
	bus.Pause()
	publisher, err := NewOutboxPublisher(state, bus, 10, time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	publishDone := make(chan error, 1)
	go func() { publishDone <- publisher.PublishPending(ctx) }()
	waitFor(t, func() bool {
		pending := state.PendingOutbox(10)
		return len(pending) == 1 && pending[0].Engagement.EventID == secondEngagement.EventID
	})
	cancel()
	if err := <-publishDone; !errors.Is(err, context.Canceled) {
		t.Fatalf("PublishPending() error = %v, want context cancellation", err)
	}
	pending := state.PendingOutbox(10)
	if len(pending) != 1 || pending[0].Engagement.EventID != secondEngagement.EventID {
		t.Fatalf("pending outbox = %#v, want the second event still pending", pending)
	}

	bus.Resume()
	restartedPublisher, err := NewOutboxPublisher(state, bus, 10, time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithTimeout(context.Background(), time.Second)
	defer stop()
	queued, err := bus.Receive(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if queued.Engagement.EventID != first.EventID {
		t.Fatalf("first queued event ID = %q, want %q", queued.Engagement.EventID, first.EventID)
	}
	if err := restartedPublisher.PublishPending(context.Background()); err != nil {
		t.Fatalf("PublishPending() retry error = %v", err)
	}
	if pending := state.PendingOutbox(10); len(pending) != 0 {
		t.Fatalf("pending outbox count after retry = %d, want 0", len(pending))
	}
	queued, err = bus.Receive(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if queued.Engagement.EventID != secondEngagement.EventID {
		t.Fatalf("second queued event ID = %q, want %q", queued.Engagement.EventID, secondEngagement.EventID)
	}
}

func TestBoundedBusAppliesBackpressureAndPause(t *testing.T) {
	bus := newBus(t, 1, 1)
	bus.Pause()
	if err := bus.Publish(context.Background(), testOutboxEvent("event-1")); err != nil {
		t.Fatal(err)
	}
	if got := bus.QueueDepth(); got != 1 {
		t.Fatalf("QueueDepth() = %d, want 1", got)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := bus.Publish(ctx, testOutboxEvent("event-2")); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Publish() error = %v, want context deadline exceeded", err)
	}
}

func TestWorkerRetriesTransientFailures(t *testing.T) {
	bus := newBus(t, 2, 1)
	var calls atomic.Int32
	processor := ProcessorFunc(func(context.Context, domain.OutboxEvent) error {
		if calls.Add(1) < 3 {
			return errors.New("temporary failure")
		}
		return nil
	})
	pool := newWorker(t, bus, processor, WorkerConfig{
		Concurrency: 1, MaxAttempts: 3, InitialBackoff: 0, MaxBackoff: 0,
	})
	if err := bus.Publish(context.Background(), testOutboxEvent("retry-me")); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := runWorkers(pool, ctx)
	waitFor(t, func() bool { return calls.Load() == 3 })
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("WorkerPool.Run() error = %v", err)
	}
	if got := len(bus.DeadLetters()); got != 0 {
		t.Fatalf("dead-letter count = %d, want 0", got)
	}
}

func TestWorkerMovesExhaustedEventToDeadLetterAndReplays(t *testing.T) {
	bus := newBus(t, 2, 1)
	var failingCalls atomic.Int32
	pool := newWorker(t, bus, ProcessorFunc(func(context.Context, domain.OutboxEvent) error {
		failingCalls.Add(1)
		return errors.New("permanent failure")
	}), WorkerConfig{Concurrency: 1, MaxAttempts: 2})
	event := testOutboxEvent("dead-me")
	if err := bus.Publish(context.Background(), event); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := runWorkers(pool, ctx)
	waitFor(t, func() bool { return len(bus.DeadLetters()) == 1 })
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	dead := bus.DeadLetters()[0]
	if dead.Event.ID != event.ID || dead.Attempts != 2 || dead.Error == "" {
		t.Fatalf("dead letter = %#v", dead)
	}
	if got := failingCalls.Load(); got != 2 {
		t.Fatalf("processor calls = %d, want 2", got)
	}

	var replayed atomic.Int32
	replayPool := newWorker(t, bus, ProcessorFunc(func(context.Context, domain.OutboxEvent) error {
		replayed.Add(1)
		return nil
	}), WorkerConfig{Concurrency: 1, MaxAttempts: 1})
	replayCtx, stopReplay := context.WithCancel(context.Background())
	replayDone := runWorkers(replayPool, replayCtx)
	if err := bus.ReplayDeadLetter(context.Background(), event.ID); err != nil {
		t.Fatalf("ReplayDeadLetter() error = %v", err)
	}
	waitFor(t, func() bool { return replayed.Load() == 1 })
	stopReplay()
	if err := <-replayDone; err != nil {
		t.Fatal(err)
	}
	if got := len(bus.DeadLetters()); got != 0 {
		t.Fatalf("dead-letter count after replay = %d, want 0", got)
	}
}

func TestWorkerResumeAfterRestartWithSameBus(t *testing.T) {
	bus := newBus(t, 2, 1)
	bus.Pause()
	event := testOutboxEvent("survives-worker-restart")
	if err := bus.Publish(context.Background(), event); err != nil {
		t.Fatal(err)
	}
	firstPool := newWorker(t, bus, ProcessorFunc(func(context.Context, domain.OutboxEvent) error {
		t.Fatal("paused worker processed an event")
		return nil
	}), WorkerConfig{Concurrency: 1, MaxAttempts: 1})
	ctx, cancel := context.WithCancel(context.Background())
	done := runWorkers(firstPool, ctx)
	time.Sleep(10 * time.Millisecond)
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}

	var processed atomic.Int32
	secondPool := newWorker(t, bus, ProcessorFunc(func(_ context.Context, got domain.OutboxEvent) error {
		if got.ID != event.ID {
			return fmt.Errorf("event ID = %q, want %q", got.ID, event.ID)
		}
		processed.Add(1)
		return nil
	}), WorkerConfig{Concurrency: 1, MaxAttempts: 1})
	bus.Resume()
	secondCtx, stop := context.WithCancel(context.Background())
	secondDone := runWorkers(secondPool, secondCtx)
	waitFor(t, func() bool { return processed.Load() == 1 })
	stop()
	if err := <-secondDone; err != nil {
		t.Fatal(err)
	}
}

func TestWorkerRequeuesInFlightEventOnGracefulStop(t *testing.T) {
	bus := newBus(t, 1, 1)
	started := make(chan struct{})
	firstPool := newWorker(t, bus, ProcessorFunc(func(ctx context.Context, _ domain.OutboxEvent) error {
		close(started)
		<-ctx.Done()
		return ctx.Err()
	}), WorkerConfig{Concurrency: 1, MaxAttempts: 3})
	event := testOutboxEvent("in-flight")
	if err := bus.Publish(context.Background(), event); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := runWorkers(firstPool, ctx)
	<-started
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got := bus.QueueDepth(); got != 1 {
		t.Fatalf("QueueDepth() after stop = %d, want requeued event", got)
	}

	var processed atomic.Int32
	secondPool := newWorker(t, bus, ProcessorFunc(func(context.Context, domain.OutboxEvent) error {
		processed.Add(1)
		return nil
	}), WorkerConfig{Concurrency: 1, MaxAttempts: 1})
	secondCtx, stop := context.WithCancel(context.Background())
	secondDone := runWorkers(secondPool, secondCtx)
	waitFor(t, func() bool { return processed.Load() == 1 })
	stop()
	if err := <-secondDone; err != nil {
		t.Fatal(err)
	}
}

func TestDuplicateDeliveryRequiresIdempotentProcessor(t *testing.T) {
	bus := newBus(t, 2, 1)
	event := testOutboxEvent("duplicate")
	if err := bus.Publish(context.Background(), event); err != nil {
		t.Fatal(err)
	}
	if err := bus.InjectDuplicate(context.Background(), event); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	seen := make(map[string]struct{})
	var handlerCalls atomic.Int32
	var businessEffects atomic.Int32
	processor := ProcessorFunc(func(_ context.Context, event domain.OutboxEvent) error {
		handlerCalls.Add(1)
		mu.Lock()
		defer mu.Unlock()
		if _, exists := seen[event.ID]; exists {
			return nil
		}
		seen[event.ID] = struct{}{}
		businessEffects.Add(1)
		return nil
	})
	pool := newWorker(t, bus, processor, WorkerConfig{Concurrency: 1, MaxAttempts: 1})
	ctx, cancel := context.WithCancel(context.Background())
	done := runWorkers(pool, ctx)
	waitFor(t, func() bool { return handlerCalls.Load() == 2 })
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got := businessEffects.Load(); got != 1 {
		t.Fatalf("business effects = %d, want 1", got)
	}
}

func newBus(t *testing.T, queueCapacity, workerCount int) *MemoryBus {
	t.Helper()
	bus, err := NewMemoryBus(queueCapacity, workerCount)
	if err != nil {
		t.Fatal(err)
	}
	return bus
}

func newWorker(t *testing.T, bus *MemoryBus, processor Processor, config WorkerConfig) *WorkerPool {
	t.Helper()
	pool, err := NewWorkerPool(bus, processor, config)
	if err != nil {
		t.Fatal(err)
	}
	return pool
}

func runWorkers(pool *WorkerPool, ctx context.Context) <-chan error {
	done := make(chan error, 1)
	go func() { done <- pool.Run(ctx) }()
	return done
}

func waitFor(t *testing.T, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("timed out waiting for condition")
}

func seededStore(t *testing.T) *store.MemoryStore {
	t.Helper()
	state := store.NewMemoryStore()
	if err := state.AddPublisher(domain.Publisher{
		ID: "publisher-1", Name: "Publisher One", Status: domain.PublisherActive,
		AllowedEventTypes: []string{"GAME_SESSION_COMPLETED"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := state.AddCampaign(domain.Campaign{
		ID: "campaign-1", PublisherID: "publisher-1", Name: "Campaign One",
		Status: domain.CampaignActive,
	}); err != nil {
		t.Fatal(err)
	}
	return state
}

func testEngagement() domain.EngagementEvent {
	return domain.EngagementEvent{
		PublisherID:     "publisher-1",
		EventID:         "event-1",
		UserID:          "user-1",
		CampaignID:      "campaign-1",
		EventType:       "GAME_SESSION_COMPLETED",
		DurationSeconds: 600,
		OccurredAt:      time.Now().UTC(),
	}
}

func testOutboxEvent(id string) domain.OutboxEvent {
	return domain.OutboxEvent{
		ID:            id,
		EventType:     "engagement.accepted.v1",
		AggregateID:   id,
		CorrelationID: "corr-" + id,
		OccurredAt:    time.Now().UTC(),
		Engagement: domain.EngagementEvent{
			PublisherID: "publisher-1",
			EventID:     id,
			UserID:      "user-1",
			CampaignID:  "campaign-1",
			EventType:   "GAME_SESSION_COMPLETED",
			OccurredAt:  time.Now().UTC(),
		},
		CreatedAt: time.Now().UTC(),
	}
}
