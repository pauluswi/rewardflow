package config

import (
	"testing"
	"time"
)

func TestLoadFromLookupDefaults(t *testing.T) {
	cfg, err := LoadFromLookup(func(string) (string, bool) {
		return "", false
	})
	if err != nil {
		t.Fatalf("LoadFromLookup() error = %v", err)
	}
	if cfg.HTTPAddr != defaultHTTPAddr {
		t.Errorf("HTTPAddr = %q, want %q", cfg.HTTPAddr, defaultHTTPAddr)
	}
	if cfg.ShutdownTimeout != defaultShutdownTimeout {
		t.Errorf("ShutdownTimeout = %s, want %s", cfg.ShutdownTimeout, defaultShutdownTimeout)
	}
	if cfg.DemoPublisherID != defaultDemoPublisherID || cfg.DemoPublisherToken != defaultDemoToken {
		t.Errorf("demo publisher defaults = (%q, token set %t), want (%q, token set true)",
			cfg.DemoPublisherID, cfg.DemoPublisherToken != "", defaultDemoPublisherID)
	}
	if cfg.DemoCallbackURL != "" || cfg.DemoCallbackSecret != "" {
		t.Errorf("callback defaults = (%q, secret set %t), want local listener and generated secret", cfg.DemoCallbackURL, cfg.DemoCallbackSecret != "")
	}
	if cfg.DemoCallbackScenario != defaultDemoCallbackScenario {
		t.Errorf("DemoCallbackScenario = %q, want %q", cfg.DemoCallbackScenario, defaultDemoCallbackScenario)
	}
	if cfg.CallbackConnectTimeout != defaultCallbackConnectTimeout ||
		cfg.CallbackRequestTimeout != defaultCallbackRequestTimeout ||
		cfg.CallbackInitialBackoff != defaultCallbackInitialBackoff ||
		cfg.CallbackMaxBackoff != defaultCallbackMaxBackoff ||
		cfg.CallbackMaxAttempts != defaultCallbackMaxAttempts ||
		cfg.CallbackConcurrency != defaultCallbackConcurrency ||
		cfg.CallbackMaxTimestampSkew != defaultCallbackMaxTimestampSkew {
		t.Errorf("callback retry defaults = %#v", cfg)
	}
}

func TestLoadFromLookupConfiguredValues(t *testing.T) {
	values := map[string]string{
		"REWARDFLOW_HTTP_ADDR":                   "127.0.0.1:9090",
		"REWARDFLOW_SHUTDOWN_TIMEOUT":            "3s",
		"REWARDFLOW_DEMO_PUBLISHER_ID":           "publisher-42",
		"REWARDFLOW_DEMO_PUBLISHER_TOKEN":        "test-token",
		"REWARDFLOW_MAX_EVENT_AGE":               "48h",
		"REWARDFLOW_MAX_FUTURE_SKEW":             "2m",
		"REWARDFLOW_MAX_EVENT_DURATION_SECONDS":  "7200",
		"REWARDFLOW_DEMO_CALLBACK_URL":           "http://127.0.0.1:9090/mock/callback",
		"REWARDFLOW_DEMO_CALLBACK_SECRET":        "test-secret",
		"REWARDFLOW_CALLBACK_CONNECT_TIMEOUT":    "200ms",
		"REWARDFLOW_CALLBACK_REQUEST_TIMEOUT":    "1s",
		"REWARDFLOW_CALLBACK_INITIAL_BACKOFF":    "50ms",
		"REWARDFLOW_CALLBACK_MAX_BACKOFF":        "500ms",
		"REWARDFLOW_CALLBACK_MAX_ATTEMPTS":       "7",
		"REWARDFLOW_CALLBACK_CONCURRENCY":        "24",
		"REWARDFLOW_CALLBACK_MAX_TIMESTAMP_SKEW": "2m",
		"REWARDFLOW_DEMO_CALLBACK_SCENARIO":      "retry",
	}
	cfg, err := LoadFromLookup(func(key string) (string, bool) {
		value, ok := values[key]
		return value, ok
	})
	if err != nil {
		t.Fatalf("LoadFromLookup() error = %v", err)
	}
	if cfg.HTTPAddr != values["REWARDFLOW_HTTP_ADDR"] {
		t.Errorf("HTTPAddr = %q, want %q", cfg.HTTPAddr, values["REWARDFLOW_HTTP_ADDR"])
	}
	if cfg.ShutdownTimeout != 3*time.Second {
		t.Errorf("ShutdownTimeout = %s, want 3s", cfg.ShutdownTimeout)
	}
	if cfg.DemoPublisherID != "publisher-42" || cfg.DemoPublisherToken != "test-token" {
		t.Errorf("demo credentials = (%q, %q), want configured values", cfg.DemoPublisherID, cfg.DemoPublisherToken)
	}
	if cfg.MaxEventAge != 48*time.Hour || cfg.MaxFutureSkew != 2*time.Minute || cfg.MaxEventDurationSeconds != 7200 {
		t.Errorf("event limits = (%s, %s, %d), want (48h, 2m, 7200)",
			cfg.MaxEventAge, cfg.MaxFutureSkew, cfg.MaxEventDurationSeconds)
	}
	if cfg.DemoCallbackURL != values["REWARDFLOW_DEMO_CALLBACK_URL"] ||
		cfg.DemoCallbackSecret != values["REWARDFLOW_DEMO_CALLBACK_SECRET"] {
		t.Errorf("callback configuration = (%q, %q), want configured values", cfg.DemoCallbackURL, cfg.DemoCallbackSecret)
	}
	if cfg.CallbackConnectTimeout != 200*time.Millisecond ||
		cfg.CallbackRequestTimeout != time.Second ||
		cfg.CallbackInitialBackoff != 50*time.Millisecond ||
		cfg.CallbackMaxBackoff != 500*time.Millisecond ||
		cfg.CallbackMaxAttempts != 7 ||
		cfg.CallbackConcurrency != 24 ||
		cfg.CallbackMaxTimestampSkew != 2*time.Minute {
		t.Errorf("callback retry configuration = %#v", cfg)
	}
	if cfg.DemoCallbackScenario != "retry" {
		t.Errorf("DemoCallbackScenario = %q, want retry", cfg.DemoCallbackScenario)
	}
}

func TestLoadFromLookupRejectsInvalidConfiguration(t *testing.T) {
	tests := []struct {
		name   string
		values map[string]string
	}{
		{name: "invalid address", values: map[string]string{"REWARDFLOW_HTTP_ADDR": "localhost"}},
		{name: "invalid port", values: map[string]string{"REWARDFLOW_HTTP_ADDR": "localhost:70000"}},
		{name: "invalid timeout", values: map[string]string{"REWARDFLOW_SHUTDOWN_TIMEOUT": "soon"}},
		{name: "zero timeout", values: map[string]string{"REWARDFLOW_SHUTDOWN_TIMEOUT": "0s"}},
		{name: "empty publisher ID", values: map[string]string{"REWARDFLOW_DEMO_PUBLISHER_ID": "  "}},
		{name: "empty publisher token", values: map[string]string{"REWARDFLOW_DEMO_PUBLISHER_TOKEN": ""}},
		{name: "invalid max event age", values: map[string]string{"REWARDFLOW_MAX_EVENT_AGE": "-1h"}},
		{name: "invalid future skew", values: map[string]string{"REWARDFLOW_MAX_FUTURE_SKEW": "-1s"}},
		{name: "invalid duration limit", values: map[string]string{"REWARDFLOW_MAX_EVENT_DURATION_SECONDS": "0"}},
		{name: "invalid callback scheme", values: map[string]string{"REWARDFLOW_DEMO_CALLBACK_URL": "ftp://localhost/callback"}},
		{name: "callback url credentials", values: map[string]string{"REWARDFLOW_DEMO_CALLBACK_URL": "http://user:pass@localhost/callback"}},
		{name: "callback url requires secret", values: map[string]string{"REWARDFLOW_DEMO_CALLBACK_URL": "http://localhost/callback"}},
		{name: "empty callback secret", values: map[string]string{"REWARDFLOW_DEMO_CALLBACK_SECRET": " "}},
		{name: "invalid callback connect timeout", values: map[string]string{"REWARDFLOW_CALLBACK_CONNECT_TIMEOUT": "soon"}},
		{name: "invalid callback max attempts", values: map[string]string{"REWARDFLOW_CALLBACK_MAX_ATTEMPTS": "0"}},
		{name: "invalid callback concurrency", values: map[string]string{"REWARDFLOW_CALLBACK_CONCURRENCY": "0"}},
		{name: "excessive callback concurrency", values: map[string]string{"REWARDFLOW_CALLBACK_CONCURRENCY": "1001"}},
		{name: "invalid callback timestamp skew", values: map[string]string{"REWARDFLOW_CALLBACK_MAX_TIMESTAMP_SKEW": "0s"}},
		{name: "max callback backoff below initial", values: map[string]string{
			"REWARDFLOW_CALLBACK_INITIAL_BACKOFF": "2s",
			"REWARDFLOW_CALLBACK_MAX_BACKOFF":     "1s",
		}},
		{name: "invalid callback scenario", values: map[string]string{"REWARDFLOW_DEMO_CALLBACK_SCENARIO": "invalid"}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := LoadFromLookup(func(key string) (string, bool) {
				value, ok := test.values[key]
				return value, ok
			})
			if err == nil {
				t.Fatal("LoadFromLookup() error = nil, want validation error")
			}
		})
	}
}
