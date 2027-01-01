package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/pauluswi/rewardflow/internal/config"
	"github.com/pauluswi/rewardflow/internal/domain"
	"github.com/pauluswi/rewardflow/internal/eventing"
	"github.com/pauluswi/rewardflow/internal/httpapi"
	"github.com/pauluswi/rewardflow/internal/rewards"
	"github.com/pauluswi/rewardflow/internal/store"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(logger); err != nil {
		logger.Error("application stopped with an error", "error", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load configuration: %w", err)
	}

	state := store.NewMemoryStore()
	if err := state.AddPublisher(domain.Publisher{
		ID:                cfg.DemoPublisherID,
		Name:              "Local Demo Publisher",
		Status:            domain.PublisherActive,
		AllowedEventTypes: []string{"GAME_SESSION_COMPLETED"},
	}); err != nil {
		return fmt.Errorf("seed demo publisher: %w", err)
	}
	if err := state.AddCampaign(domain.Campaign{
		ID:                "CAM-DEMO-001",
		PublisherID:       cfg.DemoPublisherID,
		Name:              "Local Demo Campaign",
		Status:            domain.CampaignActive,
		MaxRewardsPerUser: 3,
		MaxRewardsTotal:   100,
	}); err != nil {
		return fmt.Errorf("seed demo campaign: %w", err)
	}
	for _, rule := range []domain.RewardRule{
		{ID: "RULE-DEMO-001", CampaignID: "CAM-DEMO-001", Version: "v1", EventType: "GAME_SESSION_COMPLETED", MinimumDurationSeconds: 300, RewardAmount: 50, RewardUnit: "points", Enabled: true},
		{ID: "RULE-DEMO-002", CampaignID: "CAM-DEMO-001", Version: "v1", EventType: "GAME_SESSION_COMPLETED", MinimumDurationSeconds: 600, RewardAmount: 100, RewardUnit: "points", Enabled: true},
		{ID: "RULE-DEMO-003", CampaignID: "CAM-DEMO-001", Version: "v1", EventType: "GAME_SESSION_COMPLETED", MinimumDurationSeconds: 1800, RewardAmount: 350, RewardUnit: "points", Enabled: true},
	} {
		if err := state.AddRewardRule(rule); err != nil {
			return fmt.Errorf("seed demo reward rule %s: %w", rule.ID, err)
		}
	}
	rewardEngine, err := rewards.NewEngine(state)
	if err != nil {
		return fmt.Errorf("create reward engine: %w", err)
	}
	const workerCount = 4
	bus, err := eventing.NewMemoryBus(32, workerCount)
	if err != nil {
		return fmt.Errorf("create event transport: %w", err)
	}
	outboxPublisher, err := eventing.NewOutboxPublisher(state, bus, 32, 25*time.Millisecond)
	if err != nil {
		return fmt.Errorf("create outbox publisher: %w", err)
	}
	workers, err := eventing.NewWorkerPool(bus, eventing.ProcessorFunc(func(ctx context.Context, event domain.OutboxEvent) error {
		if err := rewardEngine.Process(ctx, event); err != nil {
			return err
		}
		logger.Info("event consumed",
			"event_type", event.EventType,
			"event_id", event.Engagement.EventID,
			"reward_id", event.Reward.RewardID,
			"reward_amount", event.Reward.Amount,
			"reward_unit", event.Reward.Unit,
			"correlation_id", event.CorrelationID,
		)
		return nil
	}), eventing.WorkerConfig{
		Concurrency:    workerCount,
		MaxAttempts:    3,
		InitialBackoff: 100 * time.Millisecond,
		MaxBackoff:     2 * time.Second,
	})
	if err != nil {
		return fmt.Errorf("create event workers: %w", err)
	}
	server := &http.Server{
		Addr: cfg.HTTPAddr,
		Handler: httpapi.NewHandler(state, httpapi.Config{
			PublisherID:             cfg.DemoPublisherID,
			PublisherToken:          cfg.DemoPublisherToken,
			MaxEventAge:             cfg.MaxEventAge,
			MaxFutureSkew:           cfg.MaxFutureSkew,
			MaxEventDurationSeconds: cfg.MaxEventDurationSeconds,
		}),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	signalCtx, stopSignal := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignal()
	appCtx, cancelApp := context.WithCancel(context.Background())
	defer cancelApp()

	componentErrors := make(chan error, 2)
	go func() {
		err := outboxPublisher.Run(appCtx)
		if err != nil {
			componentErrors <- fmt.Errorf("outbox publisher: %w", err)
		} else if appCtx.Err() == nil {
			componentErrors <- errors.New("outbox publisher stopped unexpectedly")
		} else {
			componentErrors <- nil
		}
	}()
	go func() {
		err := workers.Run(appCtx)
		if err != nil {
			componentErrors <- fmt.Errorf("event workers: %w", err)
		} else if appCtx.Err() == nil {
			componentErrors <- errors.New("event workers stopped unexpectedly")
		} else {
			componentErrors <- nil
		}
	}()
	serverErrors := make(chan error, 1)
	go func() {
		logger.Info("RewardFlow server starting", "address", cfg.HTTPAddr)
		serverErrors <- server.ListenAndServe()
	}()

	var runErr error
	backgroundExited := 0
	select {
	case err := <-serverErrors:
		if errors.Is(err, http.ErrServerClosed) {
			runErr = nil
		} else if err != nil {
			runErr = fmt.Errorf("serve HTTP: %w", err)
		}
	case err := <-componentErrors:
		runErr = err
		backgroundExited++
	case <-signalCtx.Done():
		logger.Info("shutdown signal received")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	shutdownErr := server.Shutdown(shutdownCtx)
	cancel()
	if shutdownErr != nil {
		runErr = errors.Join(runErr, fmt.Errorf("shutdown HTTP server: %w", shutdownErr))
	}
	if runErr == nil {
		drainCtx, cancelDrain := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
		if err := waitForPipelineDrain(drainCtx, state, bus); err != nil {
			runErr = errors.Join(runErr, fmt.Errorf("drain event pipeline: %w", err))
		}
		cancelDrain()
	}
	cancelApp()

	waitCtx, cancelWait := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancelWait()
	for backgroundExited < 2 {
		select {
		case err := <-componentErrors:
			backgroundExited++
			if err != nil {
				runErr = errors.Join(runErr, err)
			}
		case <-waitCtx.Done():
			runErr = errors.Join(runErr, fmt.Errorf("wait for background workers: %w", waitCtx.Err()))
			backgroundExited = 2
		}
	}
	if runErr != nil {
		return runErr
	}
	logger.Info("RewardFlow server stopped")
	return nil
}

func waitForPipelineDrain(ctx context.Context, state *store.MemoryStore, bus *eventing.MemoryBus) error {
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for len(state.PendingOutbox(1)) != 0 || bus.Outstanding() != 0 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
	return nil
}
