package eventing

import (
	"context"
	"errors"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pauluswi/rewardflow/internal/domain"
)

var (
	ErrInvalidBusCapacity      = errors.New("bus capacities must be greater than zero")
	ErrDeadLetterNotFound      = errors.New("dead-letter event not found")
	ErrDeadLetterBeingReplayed = errors.New("dead-letter event is already being replayed")
)

type DeadLetter struct {
	Event          domain.OutboxEvent
	Attempts       int
	Error          string
	DeadLetteredAt time.Time
}

type MemoryBus struct {
	queue      chan domain.OutboxEvent
	redelivery chan domain.OutboxEvent
	inFlight   atomic.Int64

	pauseMu sync.Mutex
	paused  bool
	resume  chan struct{}

	deadMu    sync.Mutex
	dead      map[string]DeadLetter
	replaying map[string]struct{}
}

func NewMemoryBus(queueCapacity, workerCount int) (*MemoryBus, error) {
	if queueCapacity <= 0 || workerCount <= 0 {
		return nil, ErrInvalidBusCapacity
	}
	resume := make(chan struct{})
	close(resume)
	return &MemoryBus{
		queue:      make(chan domain.OutboxEvent, queueCapacity),
		redelivery: make(chan domain.OutboxEvent, workerCount),
		resume:     resume,
		dead:       make(map[string]DeadLetter),
		replaying:  make(map[string]struct{}),
	}, nil
}

func (b *MemoryBus) Publish(ctx context.Context, event domain.OutboxEvent) error {
	select {
	case b.queue <- event:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (b *MemoryBus) InjectDuplicate(ctx context.Context, event domain.OutboxEvent) error {
	return b.Publish(ctx, event)
}

func (b *MemoryBus) Receive(ctx context.Context) (domain.OutboxEvent, error) {
	for {
		b.pauseMu.Lock()
		paused, resume := b.paused, b.resume
		b.pauseMu.Unlock()
		if paused {
			select {
			case <-ctx.Done():
				return domain.OutboxEvent{}, ctx.Err()
			case <-resume:
				continue
			}
		}

		select {
		case <-ctx.Done():
			return domain.OutboxEvent{}, ctx.Err()
		case event := <-b.redelivery:
			b.inFlight.Add(1)
			return event, nil
		default:
		}

		select {
		case <-ctx.Done():
			return domain.OutboxEvent{}, ctx.Err()
		case event := <-b.redelivery:
			b.inFlight.Add(1)
			return event, nil
		case event := <-b.queue:
			b.inFlight.Add(1)
			return event, nil
		}
	}
}

func (b *MemoryBus) Requeue(event domain.OutboxEvent) {
	b.redelivery <- event
	b.inFlight.Add(-1)
}

func (b *MemoryBus) Ack() {
	b.inFlight.Add(-1)
}

func (b *MemoryBus) QueueDepth() int {
	return len(b.queue) + len(b.redelivery)
}

func (b *MemoryBus) Outstanding() int {
	return b.QueueDepth() + int(b.inFlight.Load())
}

func (b *MemoryBus) Pause() {
	b.pauseMu.Lock()
	defer b.pauseMu.Unlock()
	if b.paused {
		return
	}
	b.resume = make(chan struct{})
	b.paused = true
}

func (b *MemoryBus) Resume() {
	b.pauseMu.Lock()
	defer b.pauseMu.Unlock()
	if !b.paused {
		return
	}
	close(b.resume)
	b.paused = false
}

func (b *MemoryBus) RecordDeadLetter(event domain.OutboxEvent, attempts int, err error) {
	b.deadMu.Lock()
	defer b.deadMu.Unlock()
	b.dead[event.ID] = DeadLetter{
		Event:          event,
		Attempts:       attempts,
		Error:          err.Error(),
		DeadLetteredAt: time.Now().UTC(),
	}
}

func (b *MemoryBus) DeadLetters() []DeadLetter {
	b.deadMu.Lock()
	defer b.deadMu.Unlock()
	result := make([]DeadLetter, 0, len(b.dead))
	for _, event := range b.dead {
		result = append(result, event)
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].Event.ID < result[j].Event.ID
	})
	return result
}

func (b *MemoryBus) ReplayDeadLetter(ctx context.Context, eventID string) error {
	b.deadMu.Lock()
	if _, replaying := b.replaying[eventID]; replaying {
		b.deadMu.Unlock()
		return ErrDeadLetterBeingReplayed
	}
	deadLetter, exists := b.dead[eventID]
	if !exists {
		b.deadMu.Unlock()
		return ErrDeadLetterNotFound
	}
	b.replaying[eventID] = struct{}{}
	b.deadMu.Unlock()

	if err := b.Publish(ctx, deadLetter.Event); err != nil {
		b.deadMu.Lock()
		delete(b.replaying, eventID)
		b.deadMu.Unlock()
		return err
	}

	b.deadMu.Lock()
	delete(b.replaying, eventID)
	if current, exists := b.dead[eventID]; exists &&
		current.DeadLetteredAt.Equal(deadLetter.DeadLetteredAt) {
		delete(b.dead, eventID)
	}
	b.deadMu.Unlock()
	return nil
}
