package config

import (
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	defaultHTTPAddr        = "127.0.0.1:8080"
	defaultShutdownTimeout = 10 * time.Second
	defaultDemoPublisherID = "PUB-DEMO-001"
	defaultDemoToken       = "local-demo-token"
	defaultMaxEventAge     = 7 * 24 * time.Hour
	defaultFutureSkew      = 5 * time.Minute
	defaultMaxDuration     = int64(24 * 60 * 60)
)

type Config struct {
	HTTPAddr                string
	ShutdownTimeout         time.Duration
	DemoPublisherID         string
	DemoPublisherToken      string
	MaxEventAge             time.Duration
	MaxFutureSkew           time.Duration
	MaxEventDurationSeconds int64
}

func Load() (Config, error) {
	return LoadFromLookup(os.LookupEnv)
}

func LoadFromLookup(lookup func(string) (string, bool)) (Config, error) {
	cfg := Config{
		HTTPAddr:                defaultHTTPAddr,
		ShutdownTimeout:         defaultShutdownTimeout,
		DemoPublisherID:         defaultDemoPublisherID,
		DemoPublisherToken:      defaultDemoToken,
		MaxEventAge:             defaultMaxEventAge,
		MaxFutureSkew:           defaultFutureSkew,
		MaxEventDurationSeconds: defaultMaxDuration,
	}

	if value, ok := lookup("REWARDFLOW_HTTP_ADDR"); ok {
		cfg.HTTPAddr = strings.TrimSpace(value)
	}
	if err := validateHTTPAddr(cfg.HTTPAddr); err != nil {
		return Config{}, fmt.Errorf("REWARDFLOW_HTTP_ADDR: %w", err)
	}

	if value, ok := lookup("REWARDFLOW_SHUTDOWN_TIMEOUT"); ok {
		timeout, err := parsePositiveDuration("REWARDFLOW_SHUTDOWN_TIMEOUT", value)
		if err != nil {
			return Config{}, err
		}
		cfg.ShutdownTimeout = timeout
	}

	if value, ok := lookup("REWARDFLOW_DEMO_PUBLISHER_ID"); ok {
		cfg.DemoPublisherID = strings.TrimSpace(value)
	}
	if cfg.DemoPublisherID == "" {
		return Config{}, fmt.Errorf("REWARDFLOW_DEMO_PUBLISHER_ID must not be empty")
	}

	if value, ok := lookup("REWARDFLOW_DEMO_PUBLISHER_TOKEN"); ok {
		cfg.DemoPublisherToken = strings.TrimSpace(value)
	}
	if cfg.DemoPublisherToken == "" {
		return Config{}, fmt.Errorf("REWARDFLOW_DEMO_PUBLISHER_TOKEN must not be empty")
	}

	if value, ok := lookup("REWARDFLOW_MAX_EVENT_AGE"); ok {
		duration, err := parsePositiveDuration("REWARDFLOW_MAX_EVENT_AGE", value)
		if err != nil {
			return Config{}, err
		}
		cfg.MaxEventAge = duration
	}

	if value, ok := lookup("REWARDFLOW_MAX_FUTURE_SKEW"); ok {
		duration, err := time.ParseDuration(strings.TrimSpace(value))
		if err != nil || duration < 0 {
			return Config{}, fmt.Errorf("REWARDFLOW_MAX_FUTURE_SKEW must be a non-negative duration")
		}
		cfg.MaxFutureSkew = duration
	}

	if value, ok := lookup("REWARDFLOW_MAX_EVENT_DURATION_SECONDS"); ok {
		seconds, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
		if err != nil || seconds <= 0 {
			return Config{}, fmt.Errorf("REWARDFLOW_MAX_EVENT_DURATION_SECONDS must be a positive integer")
		}
		cfg.MaxEventDurationSeconds = seconds
	}
	return cfg, nil
}

func parsePositiveDuration(name, value string) (time.Duration, error) {
	duration, err := time.ParseDuration(strings.TrimSpace(value))
	if err != nil || duration <= 0 {
		return 0, fmt.Errorf("%s must be a positive duration", name)
	}
	return duration, nil
}

func validateHTTPAddr(address string) error {
	host, portText, err := net.SplitHostPort(address)
	if err != nil {
		return fmt.Errorf("must be a host:port address: %w", err)
	}
	if strings.ContainsAny(host, " \t\r\n") {
		return fmt.Errorf("host must not contain whitespace")
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return fmt.Errorf("port must be an integer from 1 to 65535")
	}
	return nil
}
