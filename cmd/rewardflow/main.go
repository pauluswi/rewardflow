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
	"github.com/pauluswi/rewardflow/internal/httpapi"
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
		ID:          "CAM-DEMO-001",
		PublisherID: cfg.DemoPublisherID,
		Name:        "Local Demo Campaign",
		Status:      domain.CampaignActive,
	}); err != nil {
		return fmt.Errorf("seed demo campaign: %w", err)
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

	serverErrors := make(chan error, 1)
	go func() {
		logger.Info("RewardFlow server starting", "address", cfg.HTTPAddr)
		serverErrors <- server.ListenAndServe()
	}()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	select {
	case err := <-serverErrors:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return fmt.Errorf("serve HTTP: %w", err)
	case <-ctx.Done():
		logger.Info("shutdown signal received")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shutdown HTTP server: %w", err)
	}
	if err := <-serverErrors; !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("serve HTTP: %w", err)
	}
	logger.Info("RewardFlow server stopped")
	return nil
}
