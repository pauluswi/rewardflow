package observability

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestMetricsExposePipelineAndDeliveryMeasurements(t *testing.T) {
	metrics := NewMetrics()
	metrics.ObserveHTTP(http.MethodPost, "/api/v1/engagements", http.StatusAccepted, 25*time.Millisecond)
	metrics.ObserveCallbackAttempt("retry", 50*time.Millisecond)
	metrics.ObservePartnerRequest("oauth2", http.StatusOK, 40*time.Millisecond)
	metrics.ObserveEventProcessing(10*time.Millisecond, true)
	metrics.SetQueueDepth(3, 2)

	response := httptest.NewRecorder()
	metrics.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", response.Code)
	}
	for _, expected := range []string{
		`rewardflow_http_requests_total{method="POST",route="/api/v1/engagements",status="202"} 1`,
		`rewardflow_callback_attempts_total{outcome="retry"} 1`,
		`rewardflow_partner_requests_total{protocol="oauth2",status="200"} 1`,
		"rewardflow_event_processing_failures_total 1",
		"rewardflow_event_queue_depth 3",
		"rewardflow_callback_queue_depth 2",
	} {
		if !strings.Contains(response.Body.String(), expected) {
			t.Errorf("metrics output missing %q:\n%s", expected, response.Body)
		}
	}
}

func TestMetricsRejectNonGetRequests(t *testing.T) {
	response := httptest.NewRecorder()
	NewMetrics().ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/metrics", nil))
	if response.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", response.Code)
	}
	if got := response.Header().Get("Allow"); got != http.MethodGet {
		t.Fatalf("Allow = %q, want GET", got)
	}
}
