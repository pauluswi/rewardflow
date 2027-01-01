package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/pauluswi/rewardflow/internal/domain"
	"github.com/pauluswi/rewardflow/internal/store"
)

func TestAcceptEngagement(t *testing.T) {
	state := testStore(t)
	handler := NewHandler(state, testHandlerConfig())
	body := validEngagementJSON(time.Now().UTC())

	first := postEngagement(handler, body, true)
	if first.Code != http.StatusAccepted {
		t.Fatalf("first status = %d, want %d: %s", first.Code, http.StatusAccepted, first.Body)
	}
	firstResponse := decodeEngagementResponse(t, first)
	if firstResponse.PublisherID != "PUB-DEMO-001" ||
		firstResponse.EventID != "event-1" ||
		firstResponse.Status != "accepted" ||
		firstResponse.CorrelationID == "" {
		t.Fatalf("unexpected accepted response: %#v", firstResponse)
	}
	if strings.Contains(first.Body.String(), "local-demo-token") {
		t.Fatal("response contains publisher credential")
	}

	second := postEngagement(handler, body, true)
	if second.Code != http.StatusAccepted {
		t.Fatalf("duplicate status = %d, want %d: %s", second.Code, http.StatusAccepted, second.Body)
	}
	secondResponse := decodeEngagementResponse(t, second)
	if secondResponse.EventID != firstResponse.EventID {
		t.Fatalf("duplicate event ID = %q, want stable ID %q", secondResponse.EventID, firstResponse.EventID)
	}
	if secondResponse.CorrelationID == firstResponse.CorrelationID {
		t.Fatal("separate API requests should have distinct correlation IDs")
	}
	if _, exists := state.Engagement("PUB-DEMO-001", "event-1"); !exists {
		t.Fatal("accepted event was not stored")
	}
}

func TestAcceptEngagementRejectsInvalidRequests(t *testing.T) {
	tests := []struct {
		name        string
		body        string
		contentType string
		token       string
		status      int
		code        string
	}{
		{
			name: "missing credentials", body: validEngagementJSON(time.Now().UTC()),
			contentType: "application/json", status: http.StatusUnauthorized, code: "UNAUTHORIZED",
		},
		{
			name: "invalid credentials", body: validEngagementJSON(time.Now().UTC()),
			contentType: "application/json", token: "wrong-token", status: http.StatusUnauthorized, code: "UNAUTHORIZED",
		},
		{
			name: "publisher mismatch", body: strings.Replace(validEngagementJSON(time.Now().UTC()), "PUB-DEMO-001", "PUB-OTHER", 1),
			contentType: "application/json", token: "local-demo-token", status: http.StatusForbidden, code: "PUBLISHER_MISMATCH",
		},
		{
			name: "unsupported content type", body: validEngagementJSON(time.Now().UTC()),
			contentType: "text/plain", token: "local-demo-token", status: http.StatusUnsupportedMediaType, code: "UNSUPPORTED_MEDIA_TYPE",
		},
		{
			name: "malformed JSON", body: `{"publisher_id":`, contentType: "application/json",
			token: "local-demo-token", status: http.StatusBadRequest, code: "INVALID_JSON",
		},
		{
			name: "unknown field", body: strings.TrimSuffix(validEngagementJSON(time.Now().UTC()), "}") + `,"unexpected":true}`,
			contentType: "application/json", token: "local-demo-token", status: http.StatusBadRequest, code: "INVALID_JSON",
		},
		{
			name: "multiple JSON values", body: validEngagementJSON(time.Now().UTC()) + `{}`,
			contentType: "application/json", token: "local-demo-token", status: http.StatusBadRequest, code: "INVALID_JSON",
		},
		{
			name: "missing event ID", body: strings.Replace(validEngagementJSON(time.Now().UTC()), `"event_id":"event-1"`, `"event_id":""`, 1),
			contentType: "application/json", token: "local-demo-token", status: http.StatusBadRequest, code: "INVALID_ENGAGEMENT",
		},
		{
			name: "invalid duration", body: strings.Replace(validEngagementJSON(time.Now().UTC()), `"duration_seconds":600`, `"duration_seconds":90000`, 1),
			contentType: "application/json", token: "local-demo-token", status: http.StatusBadRequest, code: "INVALID_DURATION",
		},
		{
			name: "unsupported event type", body: strings.Replace(validEngagementJSON(time.Now().UTC()), "GAME_SESSION_COMPLETED", "UNSUPPORTED", 1),
			contentType: "application/json", token: "local-demo-token", status: http.StatusUnprocessableEntity, code: "UNSUPPORTED_EVENT_TYPE",
		},
		{
			name: "unknown campaign", body: strings.Replace(validEngagementJSON(time.Now().UTC()), "CAM-DEMO-001", "CAM-UNKNOWN", 1),
			contentType: "application/json", token: "local-demo-token", status: http.StatusNotFound, code: "CAMPAIGN_NOT_FOUND",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			state := testStore(t)
			handler := NewHandler(state, testHandlerConfig())
			response := postEngagementWithContentType(handler, test.body, test.contentType, test.token)

			if response.Code != test.status {
				t.Fatalf("status = %d, want %d: %s", response.Code, test.status, response.Body)
			}
			var body errorResponse
			if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode error response: %v", err)
			}
			if body.Code != test.code || body.CorrelationID == "" {
				t.Fatalf("error response = %#v, want code %q and correlation ID", body, test.code)
			}
			if _, exists := state.Engagement("PUB-DEMO-001", "event-1"); exists {
				t.Fatal("invalid request created an engagement record")
			}
		})
	}
}

func TestAcceptEngagementRejectsTimestampOutsideConfiguredWindow(t *testing.T) {
	tests := []struct {
		name     string
		occurred time.Time
	}{
		{name: "too old", occurred: time.Now().UTC().Add(-2 * time.Hour)},
		{name: "too far in future", occurred: time.Now().UTC().Add(10 * time.Minute)},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			config := testHandlerConfig()
			config.MaxEventAge = time.Hour
			state := testStore(t)
			response := postEngagement(NewHandler(state, config), validEngagementJSON(test.occurred), true)
			assertErrorResponse(t, response, http.StatusUnprocessableEntity, "EVENT_TIMESTAMP_OUT_OF_RANGE")
			if _, exists := state.Engagement("PUB-DEMO-001", "event-1"); exists {
				t.Fatal("out-of-window event was stored")
			}
		})
	}
}

func TestAcceptEngagementEnforcesBodySizeLimit(t *testing.T) {
	state := testStore(t)
	body := `{"padding":"` + strings.Repeat("x", maxEngagementBodyBytes) + `"}`
	response := postEngagement(NewHandler(state, testHandlerConfig()), body, true)
	assertErrorResponse(t, response, http.StatusRequestEntityTooLarge, "REQUEST_TOO_LARGE")
}

func TestAcceptEngagementRejectsConflictingDuplicate(t *testing.T) {
	state := testStore(t)
	handler := NewHandler(state, testHandlerConfig())
	body := validEngagementJSON(time.Now().UTC())
	first := postEngagement(handler, body, true)
	if first.Code != http.StatusAccepted {
		t.Fatalf("first status = %d: %s", first.Code, first.Body)
	}

	conflict := strings.Replace(body, `"duration_seconds":600`, `"duration_seconds":601`, 1)
	response := postEngagement(handler, conflict, true)
	assertErrorResponse(t, response, http.StatusConflict, "IDEMPOTENCY_CONFLICT")
}

func postEngagement(handler http.Handler, body string, authenticated bool) *httptest.ResponseRecorder {
	token := ""
	if authenticated {
		token = "local-demo-token"
	}
	return postEngagementWithContentType(handler, body, "application/json", token)
}

func postEngagementWithContentType(handler http.Handler, body, contentType, token string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, "/api/v1/engagements", strings.NewReader(body))
	request.Header.Set("Content-Type", contentType)
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func decodeEngagementResponse(t *testing.T, response *httptest.ResponseRecorder) engagementResponse {
	t.Helper()
	var body engagementResponse
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode engagement response: %v", err)
	}
	return body
}

func assertErrorResponse(t *testing.T, response *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if response.Code != status {
		t.Fatalf("status = %d, want %d: %s", response.Code, status, response.Body)
	}
	var body errorResponse
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode error response: %v", err)
	}
	if body.Code != code || body.CorrelationID == "" {
		t.Fatalf("error response = %#v, want code %q and correlation ID", body, code)
	}
}

func testStore(t *testing.T) *store.MemoryStore {
	t.Helper()
	state := store.NewMemoryStore()
	if err := state.AddPublisher(domain.Publisher{
		ID:                "PUB-DEMO-001",
		Name:              "Local Demo Publisher",
		Status:            domain.PublisherActive,
		AllowedEventTypes: []string{"GAME_SESSION_COMPLETED"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := state.AddCampaign(domain.Campaign{
		ID:          "CAM-DEMO-001",
		PublisherID: "PUB-DEMO-001",
		Name:        "Local Demo Campaign",
		Status:      domain.CampaignActive,
	}); err != nil {
		t.Fatal(err)
	}
	return state
}

func testHandlerConfig() Config {
	return Config{
		PublisherID:             "PUB-DEMO-001",
		PublisherToken:          "local-demo-token",
		MaxEventAge:             7 * 24 * time.Hour,
		MaxFutureSkew:           5 * time.Minute,
		MaxEventDurationSeconds: 24 * 60 * 60,
	}
}

func validEngagementJSON(occurredAt time.Time) string {
	return fmt.Sprintf(
		`{"publisher_id":"PUB-DEMO-001","user_id":"USER-1001","campaign_id":"CAM-DEMO-001","event_type":"GAME_SESSION_COMPLETED","duration_seconds":600,"event_id":"event-1","occurred_at":%q}`,
		occurredAt.UTC().Format(time.RFC3339Nano),
	)
}
