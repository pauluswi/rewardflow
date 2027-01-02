package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/pauluswi/rewardflow/internal/callback"
	"github.com/pauluswi/rewardflow/internal/config"
	"github.com/pauluswi/rewardflow/internal/domain"
	"github.com/pauluswi/rewardflow/internal/eventing"
	"github.com/pauluswi/rewardflow/internal/httpapi"
	"github.com/pauluswi/rewardflow/internal/observability"
	"github.com/pauluswi/rewardflow/internal/partner"
	"github.com/pauluswi/rewardflow/internal/rewards"
	"github.com/pauluswi/rewardflow/internal/store"
	"github.com/pauluswi/rewardflow/internal/telemetry"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

var buildVersion = "dev"

const (
	demoOAuthCampaignID  = "CAM-DEMO-001"
	demoMTLSCampaignID   = "CAM-DEMO-MTLS-001"
	secondMockCampaignID = "CAM-MOCK-002"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	traceProvider, err := telemetry.InstallStdoutTracing(os.Stdout)
	if err != nil {
		logger.Error("initialize tracing", "error", err)
		os.Exit(1)
	}
	runErr := run(logger)
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	traceErr := traceProvider.Shutdown(shutdownCtx)
	cancel()
	if err := errors.Join(runErr, traceErr); err != nil {
		logger.Error("application stopped with an error", "error", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load configuration: %w", err)
	}
	callbackListener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("listen for mock publisher callbacks: %w", err)
	}
	defer callbackListener.Close()
	localCallbackBase := "http://" + callbackListener.Addr().String()
	callbackURL := cfg.DemoCallbackURL
	if callbackURL == "" {
		callbackURL = localCallbackBase + "/mock/publisher-one/callback"
	}
	secondPublisherID := cfg.DemoPublisherID + "-SIM-002"
	secondCallbackSecret, err := callback.GenerateSecret()
	if err != nil {
		return fmt.Errorf("generate second mock callback secret: %w", err)
	}

	state := store.NewMemoryStore()
	callbackSecret := cfg.DemoCallbackSecret
	if callbackSecret == "" {
		callbackSecret, err = callback.GenerateSecret()
		if err != nil {
			return fmt.Errorf("generate demo callback secret: %w", err)
		}
	}
	if err := state.AddPublisher(domain.Publisher{
		ID:                cfg.DemoPublisherID,
		Name:              "Local Demo Publisher",
		Status:            domain.PublisherActive,
		AllowedEventTypes: []string{"GAME_SESSION_COMPLETED"},
		CallbackURL:       callbackURL,
		CallbackSecret:    callbackSecret,
	}); err != nil {
		return fmt.Errorf("seed demo publisher: %w", err)
	}
	if err := state.AddPublisher(domain.Publisher{
		ID:                secondPublisherID,
		Name:              "Local Mock Publisher Two",
		Status:            domain.PublisherActive,
		AllowedEventTypes: []string{"GAME_SESSION_COMPLETED"},
		CallbackURL:       localCallbackBase + "/mock/publisher-two/callback",
		CallbackSecret:    secondCallbackSecret,
	}); err != nil {
		return fmt.Errorf("seed second mock publisher: %w", err)
	}
	if err := state.AddCampaign(domain.Campaign{
		ID:                demoOAuthCampaignID,
		PublisherID:       cfg.DemoPublisherID,
		Name:              "Local Demo Campaign",
		Status:            domain.CampaignActive,
		MaxRewardsPerUser: 3,
		MaxRewardsTotal:   100,
	}); err != nil {
		return fmt.Errorf("seed demo campaign: %w", err)
	}
	if err := state.AddCampaign(domain.Campaign{
		ID: demoMTLSCampaignID, PublisherID: cfg.DemoPublisherID, Name: "Local mTLS Demo Campaign",
		Status: domain.CampaignActive, MaxRewardsPerUser: 3, MaxRewardsTotal: 100,
	}); err != nil {
		return fmt.Errorf("seed local mTLS campaign: %w", err)
	}
	if err := state.AddCampaign(domain.Campaign{
		ID: secondMockCampaignID, PublisherID: secondPublisherID, Name: "Mock Publisher Two Campaign",
		Status: domain.CampaignActive, MaxRewardsPerUser: 3, MaxRewardsTotal: 100,
	}); err != nil {
		return fmt.Errorf("seed second mock campaign: %w", err)
	}
	for _, campaign := range []struct {
		id     string
		prefix string
	}{
		{id: demoOAuthCampaignID, prefix: "RULE-DEMO"},
		{id: demoMTLSCampaignID, prefix: "RULE-DEMO-MTLS"},
		{id: secondMockCampaignID, prefix: "RULE-MOCK-002"},
	} {
		for i, tier := range []struct {
			minimum int64
			amount  int64
		}{{300, 50}, {600, 100}, {1800, 350}} {
			rule := domain.RewardRule{
				ID: fmt.Sprintf("%s-%03d", campaign.prefix, i+1), CampaignID: campaign.id,
				Version: "v1", EventType: "GAME_SESSION_COMPLETED",
				MinimumDurationSeconds: tier.minimum, RewardAmount: tier.amount,
				RewardUnit: "points", Enabled: true,
			}
			if err := state.AddRewardRule(rule); err != nil {
				return fmt.Errorf("seed demo reward rule %s: %w", rule.ID, err)
			}
		}
	}
	rewardEngine, err := rewards.NewEngine(state)
	if err != nil {
		return fmt.Errorf("create reward engine: %w", err)
	}
	appMetrics := observability.NewMetrics()
	localPartners, err := partner.NewLocalDemo(appMetrics)
	if err != nil {
		return fmt.Errorf("start local partner simulators: %w", err)
	}
	defer localPartners.Close()
	mockPublisherOne, err := callback.NewSimulator(callbackSecret, cfg.CallbackMaxTimestampSkew)
	if err != nil {
		return fmt.Errorf("create first mock publisher: %w", err)
	}
	switch cfg.DemoCallbackScenario {
	case "retry":
		if err := mockPublisherOne.SetResponses(
			callback.SimulatedResponse{StatusCode: http.StatusTooManyRequests, RetryAfter: "0"},
			callback.SimulatedResponse{StatusCode: http.StatusOK},
		); err != nil {
			return fmt.Errorf("configure retry callback scenario: %w", err)
		}
	case "dead-letter":
		if err := mockPublisherOne.SetResponses(
			callback.SimulatedResponse{StatusCode: http.StatusBadRequest},
		); err != nil {
			return fmt.Errorf("configure dead-letter callback scenario: %w", err)
		}
	}
	mockPublisherTwo, err := callback.NewSimulator(secondCallbackSecret, cfg.CallbackMaxTimestampSkew)
	if err != nil {
		return fmt.Errorf("create second mock publisher: %w", err)
	}
	callbackDispatcher, err := callback.NewDispatcher(state, logger, callback.Config{
		ConnectTimeout: cfg.CallbackConnectTimeout,
		PollInterval:   25 * time.Millisecond,
		RequestTimeout: cfg.CallbackRequestTimeout,
		InitialBackoff: cfg.CallbackInitialBackoff,
		MaxBackoff:     cfg.CallbackMaxBackoff,
		MaxAttempts:    cfg.CallbackMaxAttempts,
		BatchSize:      cfg.CallbackConcurrency,
		Concurrency:    cfg.CallbackConcurrency,
		Metrics:        appMetrics,
	})
	if err != nil {
		return fmt.Errorf("create callback dispatcher: %w", err)
	}
	mockCallbackServer := &http.Server{
		Handler:           mockPublisherHandler(mockPublisherOne.Handler(), mockPublisherTwo.Handler()),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       30 * time.Second,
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
		ctx = otel.GetTextMapPropagator().Extract(ctx, propagation.MapCarrier{
			"traceparent": event.Engagement.Traceparent,
		})
		ctx, span := otel.Tracer("rewardflow/eventing").Start(
			ctx,
			"event.process",
			trace.WithSpanKind(trace.SpanKindConsumer),
			trace.WithAttributes(
				attribute.String("event.type", event.EventType),
				attribute.String("event.id", event.Engagement.EventID),
				attribute.String("rewardflow.correlation_id", event.CorrelationID),
			),
		)
		defer span.End()
		startedAt := time.Now()
		if err := rewardEngine.Process(ctx, event); err != nil {
			span.SetStatus(codes.Error, "event processing failed")
			appMetrics.ObserveEventProcessing(time.Since(startedAt), true)
			return err
		}
		if event.EventType == domain.EventPayoutCreated {
			var adapter partner.Adapter
			switch event.Reward.CampaignID {
			case demoOAuthCampaignID:
				adapter = localPartners.OAuth2
			case demoMTLSCampaignID, secondMockCampaignID:
				adapter = localPartners.MTLS
			default:
				span.SetStatus(codes.Error, "no partner payout adapter configured")
				appMetrics.ObserveEventProcessing(time.Since(startedAt), true)
				return fmt.Errorf("no partner payout adapter configured for campaign %s", event.Reward.CampaignID)
			}
			result, err := adapter.Pay(ctx, partner.Payout{
				RewardID:      event.Reward.RewardID,
				PublisherID:   event.Reward.PublisherID,
				UserID:        event.Reward.UserID,
				Amount:        event.Reward.Amount,
				Unit:          event.Reward.Unit,
				CorrelationID: event.CorrelationID,
			})
			if err != nil {
				span.SetStatus(codes.Error, "partner payout failed")
				appMetrics.ObserveEventProcessing(time.Since(startedAt), true)
				return fmt.Errorf("process %s partner payout: %w", adapter.Name(), err)
			}
			logger.Info("partner payout accepted",
				"partner", adapter.Name(),
				"partner_reference", result.Reference,
				"reward_id", event.Reward.RewardID,
				"correlation_id", event.CorrelationID,
			)
			delivery, created, err := state.EnqueueCallback(event.Reward, event.Engagement.OccurredAt, event.CorrelationID)
			if err != nil {
				span.SetStatus(codes.Error, "callback enqueue failed")
				appMetrics.ObserveEventProcessing(time.Since(startedAt), true)
				return err
			}
			if created {
				logger.Info("callback delivery queued",
					"delivery_id", delivery.ID,
					"reward_id", delivery.RewardID,
					"correlation_id", delivery.CorrelationID,
				)
			}
		}
		appMetrics.ObserveEventProcessing(time.Since(startedAt), false)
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
			Logger:                  logger,
			Metrics:                 appMetrics,
			QueueDepth:              bus.QueueDepth,
			CallbackQueueDepth:      state.PendingCallbackCount,
			Version:                 buildVersion,
		}),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	signalCtx, stopSignal := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignal()
	appCtx, cancelApp := context.WithCancel(context.Background())
	defer cancelApp()

	backgroundCount := 4
	componentErrors := make(chan error, backgroundCount)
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
	go func() {
		err := callbackDispatcher.Run(appCtx)
		if err != nil {
			componentErrors <- fmt.Errorf("callback dispatcher: %w", err)
		} else if appCtx.Err() == nil {
			componentErrors <- errors.New("callback dispatcher stopped unexpectedly")
		} else {
			componentErrors <- nil
		}
	}()
	go func() {
		err := mockCallbackServer.Serve(callbackListener)
		if errors.Is(err, http.ErrServerClosed) {
			componentErrors <- nil
		} else {
			componentErrors <- fmt.Errorf("mock publisher server: %w", err)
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
	callbackShutdownCtx, cancelCallbackShutdown := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	if err := mockCallbackServer.Shutdown(callbackShutdownCtx); err != nil {
		runErr = errors.Join(runErr, fmt.Errorf("shutdown mock publisher server: %w", err))
	}
	cancelCallbackShutdown()
	cancelApp()

	waitCtx, cancelWait := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancelWait()
	for backgroundExited < backgroundCount {
		select {
		case err := <-componentErrors:
			backgroundExited++
			if err != nil {
				runErr = errors.Join(runErr, err)
			}
		case <-waitCtx.Done():
			runErr = errors.Join(runErr, fmt.Errorf("wait for background workers: %w", waitCtx.Err()))
			backgroundExited = backgroundCount
		}
	}
	if runErr != nil {
		return runErr
	}
	logger.Info("RewardFlow server stopped")
	return nil
}

func mockPublisherHandler(first, second http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/mock/publisher-one/callback", first)
	mux.Handle("/mock/publisher-two/callback", second)
	return mux
}

func waitForPipelineDrain(ctx context.Context, state *store.MemoryStore, bus *eventing.MemoryBus) error {
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for len(state.PendingOutbox(1)) != 0 || bus.Outstanding() != 0 || state.PendingCallbackCount() != 0 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
	return nil
}
