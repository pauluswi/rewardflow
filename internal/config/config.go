package config

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	defaultHTTPAddr                 = "127.0.0.1:8080"
	defaultShutdownTimeout          = 10 * time.Second
	defaultDemoPublisherID          = "PUB-DEMO-001"
	defaultDemoToken                = "local-demo-token"
	defaultMaxEventAge              = 7 * 24 * time.Hour
	defaultFutureSkew               = 5 * time.Minute
	defaultMaxDuration              = int64(24 * 60 * 60)
	defaultCallbackConnectTimeout   = 500 * time.Millisecond
	defaultCallbackRequestTimeout   = 2 * time.Second
	defaultCallbackInitialBackoff   = 100 * time.Millisecond
	defaultCallbackMaxBackoff       = 2 * time.Second
	defaultCallbackMaxAttempts      = 5
	defaultCallbackConcurrency      = 100
	maxCallbackConcurrency          = 1000
	defaultCallbackMaxTimestampSkew = 5 * time.Minute
	defaultDemoCallbackScenario     = "success"
)

type Config struct {
	HTTPAddr                 string
	ShutdownTimeout          time.Duration
	DemoPublisherID          string
	DemoPublisherToken       string
	MaxEventAge              time.Duration
	MaxFutureSkew            time.Duration
	MaxEventDurationSeconds  int64
	DemoCallbackURL          string
	DemoCallbackSecret       string
	CallbackConnectTimeout   time.Duration
	CallbackRequestTimeout   time.Duration
	CallbackInitialBackoff   time.Duration
	CallbackMaxBackoff       time.Duration
	CallbackMaxAttempts      int
	CallbackConcurrency      int
	CallbackMaxTimestampSkew time.Duration
	DemoCallbackScenario     string
}

func Load() (Config, error) {
	return LoadFromLookup(os.LookupEnv)
}

func LoadFromLookup(lookup func(string) (string, bool)) (Config, error) {
	cfg := Config{
		HTTPAddr:                 defaultHTTPAddr,
		ShutdownTimeout:          defaultShutdownTimeout,
		DemoPublisherID:          defaultDemoPublisherID,
		DemoPublisherToken:       defaultDemoToken,
		MaxEventAge:              defaultMaxEventAge,
		MaxFutureSkew:            defaultFutureSkew,
		MaxEventDurationSeconds:  defaultMaxDuration,
		CallbackConnectTimeout:   defaultCallbackConnectTimeout,
		CallbackRequestTimeout:   defaultCallbackRequestTimeout,
		CallbackInitialBackoff:   defaultCallbackInitialBackoff,
		CallbackMaxBackoff:       defaultCallbackMaxBackoff,
		CallbackMaxAttempts:      defaultCallbackMaxAttempts,
		CallbackConcurrency:      defaultCallbackConcurrency,
		CallbackMaxTimestampSkew: defaultCallbackMaxTimestampSkew,
		DemoCallbackScenario:     defaultDemoCallbackScenario,
	}

	if value, ok := lookup("REWARDFLOW_HTTP_ADDR"); ok {
		cfg.HTTPAddr = strings.TrimSpace(value)
	}
	if err := validateHTTPAddr(cfg.HTTPAddr); err != nil {
		return Config{}, fmt.Errorf("REWARDFLOW_HTTP_ADDR: %w", err)
	}
	if value, ok := lookup("REWARDFLOW_DEMO_CALLBACK_URL"); ok {
		cfg.DemoCallbackURL = strings.TrimSpace(value)
		if err := validateCallbackURL(cfg.DemoCallbackURL); err != nil {
			return Config{}, fmt.Errorf("REWARDFLOW_DEMO_CALLBACK_URL: %w", err)
		}
	}
	if value, ok := lookup("REWARDFLOW_DEMO_CALLBACK_SECRET"); ok {
		cfg.DemoCallbackSecret = strings.TrimSpace(value)
		if cfg.DemoCallbackSecret == "" {
			return Config{}, fmt.Errorf("REWARDFLOW_DEMO_CALLBACK_SECRET must not be empty when set")
		}
	}
	if cfg.DemoCallbackURL != "" && cfg.DemoCallbackSecret == "" {
		return Config{}, fmt.Errorf("REWARDFLOW_DEMO_CALLBACK_SECRET is required when REWARDFLOW_DEMO_CALLBACK_URL is set")
	}
	if value, ok := lookup("REWARDFLOW_CALLBACK_CONNECT_TIMEOUT"); ok {
		timeout, err := parsePositiveDuration("REWARDFLOW_CALLBACK_CONNECT_TIMEOUT", value)
		if err != nil {
			return Config{}, err
		}
		cfg.CallbackConnectTimeout = timeout
	}
	if value, ok := lookup("REWARDFLOW_CALLBACK_REQUEST_TIMEOUT"); ok {
		timeout, err := parsePositiveDuration("REWARDFLOW_CALLBACK_REQUEST_TIMEOUT", value)
		if err != nil {
			return Config{}, err
		}
		cfg.CallbackRequestTimeout = timeout
	}
	if value, ok := lookup("REWARDFLOW_CALLBACK_INITIAL_BACKOFF"); ok {
		delay, err := parsePositiveDuration("REWARDFLOW_CALLBACK_INITIAL_BACKOFF", value)
		if err != nil {
			return Config{}, err
		}
		cfg.CallbackInitialBackoff = delay
	}
	if value, ok := lookup("REWARDFLOW_CALLBACK_MAX_BACKOFF"); ok {
		delay, err := parsePositiveDuration("REWARDFLOW_CALLBACK_MAX_BACKOFF", value)
		if err != nil {
			return Config{}, err
		}
		cfg.CallbackMaxBackoff = delay
	}
	if value, ok := lookup("REWARDFLOW_CALLBACK_MAX_ATTEMPTS"); ok {
		maxAttempts, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil || maxAttempts <= 0 {
			return Config{}, fmt.Errorf("REWARDFLOW_CALLBACK_MAX_ATTEMPTS must be a positive integer")
		}
		cfg.CallbackMaxAttempts = maxAttempts
	}
	if value, ok := lookup("REWARDFLOW_CALLBACK_CONCURRENCY"); ok {
		concurrency, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil || concurrency <= 0 || concurrency > maxCallbackConcurrency {
			return Config{}, fmt.Errorf("REWARDFLOW_CALLBACK_CONCURRENCY must be an integer from 1 to %d", maxCallbackConcurrency)
		}
		cfg.CallbackConcurrency = concurrency
	}
	if value, ok := lookup("REWARDFLOW_CALLBACK_MAX_TIMESTAMP_SKEW"); ok {
		tolerance, err := parsePositiveDuration("REWARDFLOW_CALLBACK_MAX_TIMESTAMP_SKEW", value)
		if err != nil {
			return Config{}, err
		}
		cfg.CallbackMaxTimestampSkew = tolerance
	}
	if cfg.CallbackMaxBackoff < cfg.CallbackInitialBackoff {
		return Config{}, fmt.Errorf("REWARDFLOW_CALLBACK_MAX_BACKOFF must be at least the initial backoff")
	}
	if value, ok := lookup("REWARDFLOW_DEMO_CALLBACK_SCENARIO"); ok {
		cfg.DemoCallbackScenario = strings.TrimSpace(strings.ToLower(value))
	}
	switch cfg.DemoCallbackScenario {
	case "success", "retry", "dead-letter":
	default:
		return Config{}, fmt.Errorf("REWARDFLOW_DEMO_CALLBACK_SCENARIO must be success, retry, or dead-letter")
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

func validateCallbackURL(value string) error {
	parsed, err := url.ParseRequestURI(value)
	if err != nil ||
		(parsed.Scheme != "http" && parsed.Scheme != "https") ||
		parsed.Host == "" ||
		parsed.User != nil ||
		parsed.Fragment != "" {
		return fmt.Errorf("must be an HTTP or HTTPS URL with a host and no credentials or fragment")
	}
	return nil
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
