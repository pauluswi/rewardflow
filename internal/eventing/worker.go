package eventing

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"sync"
	"time"

	"github.com/pauluswi/rewardflow/internal/domain"
)

var ErrInvalidWorkerConfig = errors.New("worker config and dependencies must be valid")

type Processor interface {
	Process(context.Context, domain.OutboxEvent) error
}

type ProcessorFunc func(context.Context, domain.OutboxEvent) error

func (f ProcessorFunc) Process(ctx context.Context, event domain.OutboxEvent) error {
	return f(ctx, event)
}

type WorkerConfig struct {
	Concurrency    int
	MaxAttempts    int
	InitialBackoff time.Duration
	MaxBackoff     time.Duration
}

type WorkerPool struct {
	bus       *MemoryBus
	processor Processor
	config    WorkerConfig
}

func NewWorkerPool(bus *MemoryBus, processor Processor, config WorkerConfig) (*WorkerPool, error) {
	if bus == nil || processor == nil ||
		config.Concurrency <= 0 || config.MaxAttempts <= 0 ||
		config.Concurrency > cap(bus.redelivery) ||
		config.InitialBackoff < 0 || config.MaxBackoff < config.InitialBackoff {
		return nil, ErrInvalidWorkerConfig
	}
	return &WorkerPool{bus: bus, processor: processor, config: config}, nil
}

func (p *WorkerPool) Run(ctx context.Context) error {
	var workers sync.WaitGroup
	workers.Add(p.config.Concurrency)
	for range p.config.Concurrency {
		go func() {
			defer workers.Done()
			p.runWorker(ctx)
		}()
	}
	workers.Wait()
	return nil
}

func (p *WorkerPool) runWorker(ctx context.Context) {
	for {
		event, err := p.bus.Receive(ctx)
		if err != nil {
			return
		}
		attempts, processErr, interrupted := p.process(ctx, event)
		switch {
		case interrupted:
			p.bus.Requeue(event)
			return
		case processErr != nil:
			p.bus.RecordDeadLetter(event, attempts, processErr)
		}
		p.bus.Ack()
	}
}

func (p *WorkerPool) process(ctx context.Context, event domain.OutboxEvent) (int, error, bool) {
	var lastErr error
	for attempt := 1; attempt <= p.config.MaxAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return attempt - 1, err, true
		}
		if err := p.processor.Process(ctx, event); err == nil {
			return attempt, nil, false
		} else {
			lastErr = err
		}
		if ctx.Err() != nil {
			return attempt, ctx.Err(), true
		}
		if attempt == p.config.MaxAttempts {
			break
		}
		if err := waitContext(ctx, p.backoff(attempt)); err != nil {
			return attempt, err, true
		}
	}
	return p.config.MaxAttempts, fmt.Errorf("processing failed after %d attempts: %w", p.config.MaxAttempts, lastErr), false
}

func (p *WorkerPool) backoff(attempt int) time.Duration {
	delay := p.config.InitialBackoff
	for i := 1; i < attempt && delay < p.config.MaxBackoff; i++ {
		if delay > p.config.MaxBackoff/2 {
			delay = p.config.MaxBackoff
			break
		}
		delay *= 2
	}
	if delay > p.config.MaxBackoff {
		delay = p.config.MaxBackoff
	}
	if delay <= 1 {
		return delay
	}
	jitter := time.Duration(rand.Int63n(int64(delay/2) + 1))
	if delay+jitter > p.config.MaxBackoff {
		return p.config.MaxBackoff
	}
	return delay + jitter
}

func waitContext(ctx context.Context, duration time.Duration) error {
	if duration <= 0 {
		return nil
	}
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
