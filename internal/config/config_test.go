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
}

func TestLoadFromLookupConfiguredValues(t *testing.T) {
	values := map[string]string{
		"REWARDFLOW_HTTP_ADDR":        "127.0.0.1:9090",
		"REWARDFLOW_SHUTDOWN_TIMEOUT": "3s",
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
