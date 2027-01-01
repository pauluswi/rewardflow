package httpapi

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/pauluswi/rewardflow/internal/observability"
	"github.com/pauluswi/rewardflow/internal/store"
)

func TestHealthEndpoints(t *testing.T) {
	handler := NewHandler(store.NewMemoryStore(), testHandlerConfig())

	for _, path := range []string{"/healthz", "/readyz"} {
		t.Run(path, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, path, nil)
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
			}
		})
	}
}

func TestHealthEndpointsRejectNonGet(t *testing.T) {
	handler := NewHandler(store.NewMemoryStore(), testHandlerConfig())
	request := httptest.NewRequest(http.MethodPost, "/healthz", nil)
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)
	if response.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusMethodNotAllowed)
	}
	if got := response.Header().Get("Allow"); got != http.MethodGet {
		t.Fatalf("Allow = %q, want %q", got, http.MethodGet)
	}
}

func TestReadinessRequiresStore(t *testing.T) {
	handler := NewHandler(nil, testHandlerConfig())
	request := httptest.NewRequest(http.MethodGet, "/readyz", nil)
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusServiceUnavailable)
	}
}

func TestMetricsAndVersionEndpoints(t *testing.T) {
	config := testHandlerConfig()
	config.Metrics = observability.NewMetrics()
	config.QueueDepth = func() int { return 7 }
	config.CallbackQueueDepth = func() int { return 2 }
	config.Version = "test-build"
	handler := NewHandler(store.NewMemoryStore(), config)

	metricsResponse := httptest.NewRecorder()
	handler.ServeHTTP(metricsResponse, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if metricsResponse.Code != http.StatusOK ||
		!strings.Contains(metricsResponse.Body.String(), "rewardflow_event_queue_depth 7") ||
		!strings.Contains(metricsResponse.Body.String(), "rewardflow_callback_queue_depth 2") {
		t.Fatalf("metrics response status=%d body=%s", metricsResponse.Code, metricsResponse.Body)
	}

	versionResponse := httptest.NewRecorder()
	handler.ServeHTTP(versionResponse, httptest.NewRequest(http.MethodGet, "/version", nil))
	var version struct {
		Service string `json:"service"`
		Version string `json:"version"`
	}
	if err := json.Unmarshal(versionResponse.Body.Bytes(), &version); err != nil {
		t.Fatal(err)
	}
	if version.Service != "rewardflow" || version.Version != "test-build" {
		t.Fatalf("version response = %#v", version)
	}
}

func TestRequestCorrelationIDIsReturnedAndLogged(t *testing.T) {
	var logs bytes.Buffer
	config := testHandlerConfig()
	config.Logger = slog.New(slog.NewJSONHandler(&logs, nil))
	handler := NewHandler(store.NewMemoryStore(), config)
	request := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	request.Header.Set("X-Correlation-ID", "external-request-42")
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)
	if got := response.Header().Get("X-Correlation-ID"); got != "external-request-42" {
		t.Fatalf("response correlation ID = %q", got)
	}
	if !strings.Contains(logs.String(), `"correlation_id":"external-request-42"`) {
		t.Fatalf("structured log does not include correlation ID: %s", logs.String())
	}
}
