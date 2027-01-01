package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/pauluswi/rewardflow/internal/store"
)

func TestPublisherReportingEndpoints(t *testing.T) {
	state := testStore(t)
	handler := NewHandler(state, testHandlerConfig())
	now := time.Now().UTC()
	if response := postEngagement(handler, validEngagementJSON(now), true); response.Code != http.StatusAccepted {
		t.Fatalf("engagement status = %d, want 202: %s", response.Code, response.Body)
	}
	date := now.Format("2006-01-02")
	base := "/api/v1/publishers/PUB-DEMO-001"

	statsResponse := authorizedGet(handler, base+"/statistics?start_date="+date+"&end_date="+date)
	if statsResponse.Code != http.StatusOK {
		t.Fatalf("statistics status = %d: %s", statsResponse.Code, statsResponse.Body)
	}
	var stats store.PublisherStatistics
	if err := json.Unmarshal(statsResponse.Body.Bytes(), &stats); err != nil {
		t.Fatal(err)
	}
	if stats.PublisherID != "PUB-DEMO-001" || stats.EngagementCount != 1 {
		t.Fatalf("statistics = %#v", stats)
	}

	rewardsResponse := authorizedGet(handler, base+"/rewards?limit=1&offset=0")
	if rewardsResponse.Code != http.StatusOK {
		t.Fatalf("rewards status = %d: %s", rewardsResponse.Code, rewardsResponse.Body)
	}
	assertReportPage(t, rewardsResponse, `[]`)

	deliveriesResponse := authorizedGet(handler, base+"/deliveries")
	if deliveriesResponse.Code != http.StatusOK {
		t.Fatalf("deliveries status = %d: %s", deliveriesResponse.Code, deliveriesResponse.Body)
	}
	assertReportPage(t, deliveriesResponse, `[]`)

	dailyResponse := authorizedGet(handler, base+"/reports/daily?start_date="+date+"&end_date="+date)
	if dailyResponse.Code != http.StatusOK {
		t.Fatalf("daily report status = %d: %s", dailyResponse.Code, dailyResponse.Body)
	}
	assertReportPage(t, dailyResponse, `"date":"`+date+`"`)
}

func TestPublisherReportingAuthorizationAndQueryValidation(t *testing.T) {
	handler := NewHandler(testStore(t), testHandlerConfig())
	tests := []struct {
		name   string
		path   string
		token  string
		status int
		code   string
	}{
		{name: "unauthenticated", path: "/api/v1/publishers/PUB-DEMO-001/statistics", status: http.StatusUnauthorized, code: "UNAUTHORIZED"},
		{name: "publisher scope", path: "/api/v1/publishers/PUB-OTHER/statistics", token: "local-demo-token", status: http.StatusForbidden, code: "PUBLISHER_FORBIDDEN"},
		{name: "invalid date", path: "/api/v1/publishers/PUB-DEMO-001/statistics?start_date=tomorrow", token: "local-demo-token", status: http.StatusBadRequest, code: "INVALID_QUERY"},
		{name: "inverted range", path: "/api/v1/publishers/PUB-DEMO-001/rewards?start_date=2027-01-02&end_date=2027-01-01", token: "local-demo-token", status: http.StatusBadRequest, code: "INVALID_QUERY"},
		{name: "limit too high", path: "/api/v1/publishers/PUB-DEMO-001/deliveries?limit=101", token: "local-demo-token", status: http.StatusBadRequest, code: "INVALID_QUERY"},
		{name: "unknown query", path: "/api/v1/publishers/PUB-DEMO-001/reports/daily?sort=amount", token: "local-demo-token", status: http.StatusBadRequest, code: "INVALID_QUERY"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, test.path, nil)
			if test.token != "" {
				request.Header.Set("Authorization", "Bearer "+test.token)
			}
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != test.status {
				t.Fatalf("status = %d, want %d: %s", response.Code, test.status, response.Body)
			}
			var body errorResponse
			if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if body.Code != test.code || body.CorrelationID == "" {
				t.Fatalf("error body = %#v, want code %q with correlation ID", body, test.code)
			}
		})
	}
}

func authorizedGet(handler http.Handler, path string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodGet, path, nil)
	request.Header.Set("Authorization", "Bearer local-demo-token")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func assertReportPage(t *testing.T, response *httptest.ResponseRecorder, expected string) {
	t.Helper()
	var body struct {
		PublisherID string          `json:"publisher_id"`
		Total       int             `json:"total"`
		Limit       int             `json:"limit"`
		Offset      int             `json:"offset"`
		Items       json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.PublisherID != "PUB-DEMO-001" || body.Limit == 0 || body.Offset != 0 {
		t.Fatalf("page metadata = %#v", body)
	}
	if !strings.Contains(string(body.Items), strings.Trim(expected, `"`)) {
		t.Fatalf("items = %s, want to contain %s", body.Items, expected)
	}
}
