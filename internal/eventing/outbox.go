package eventing

import (
	"context"
	"errors"
	"time"

	"github.com/pauluswi/rewardflow/internal/domain"
)

var (
	ErrInvalidOutboxPublisher = errors.New("outbox publisher dependencies and settings must be valid")
)

type OutboxStore interface {
	PendingOutbox(int) []domain.OutboxEvent
	MarkOutboxPublished(string) error
}

type EventTransport interface {
	Publish(context.Context, domain.OutboxEvent) error
}

type OutboxPublisher struct {
	store        OutboxStore
	transport    EventTransport
	batchSize    int
	pollInterval time.Duration
}

func NewOutboxPublisher(state OutboxStore, transport EventTransport, batchSize int, pollInterval time.Duration) (*OutboxPublisher, error) {
	if state == nil || transport == nil || batchSize <= 0 || pollInterval <= 0 {
		return nil, ErrInvalidOutboxPublisher
	}
	return &OutboxPublisher{
		store:        state,
		transport:    transport,
		batchSize:    batchSize,
		pollInterval: pollInterval,
	}, nil
}

func (p *OutboxPublisher) Run(ctx context.Context) error {
	ticker := time.NewTicker(p.pollInterval)
	defer ticker.Stop()

	for {
		if err := p.publishPending(ctx); err != nil {
			if errors.Is(err, context.Canceled) && ctx.Err() != nil {
				return nil
			}
			return err
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

func (p *OutboxPublisher) publishPending(ctx context.Context) error {
	for {
		pending := p.store.PendingOutbox(p.batchSize)
		if len(pending) == 0 {
			return nil
		}
		for _, event := range pending {
			if err := p.transport.Publish(ctx, event); err != nil {
				return err
			}
			if err := p.store.MarkOutboxPublished(event.ID); err != nil {
				return err
			}
		}
	}
}

func (p *OutboxPublisher) PublishPending(ctx context.Context) error {
	return p.publishPending(ctx)
}

var _ EventTransport = (*MemoryBus)(nil)
