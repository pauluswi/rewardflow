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
}

func TestLoadFromLookupConfiguredValues(t *testing.T) {
	values := map[string]string{
		"REWARDFLOW_HTTP_ADDR":                  "127.0.0.1:9090",
		"REWARDFLOW_SHUTDOWN_TIMEOUT":           "3s",
		"REWARDFLOW_DEMO_PUBLISHER_ID":          "publisher-42",
		"REWARDFLOW_DEMO_PUBLISHER_TOKEN":       "test-token",
		"REWARDFLOW_MAX_EVENT_AGE":              "48h",
		"REWARDFLOW_MAX_FUTURE_SKEW":            "2m",
		"REWARDFLOW_MAX_EVENT_DURATION_SECONDS": "7200",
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
