package callback

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"
)

func TestSimulatorAcceptsSignedCallbackAndSuppressesDuplicates(t *testing.T) {
	simulator, err := NewSimulator("publisher-secret", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(simulator.Handler())
	defer server.Close()

	payload := testPayload()
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	timestamp := strconv.FormatInt(time.Now().Unix(), 10)
	signature := Sign("publisher-secret", timestamp, body)
	for range 2 {
		request, err := http.NewRequest(http.MethodPost, server.URL, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set(HeaderTimestamp, timestamp)
		request.Header.Set(HeaderSignature, signature)
		request.Header.Set(HeaderIdempotencyKey, payload.IdempotencyKey)
		request.Header.Set("Content-Type", "application/json")
		response, err := server.Client().Do(request)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != http.StatusOK {
			t.Fatalf("status = %d, want 200", response.StatusCode)
		}
	}
	if got := simulator.EffectCount(); got != 1 {
		t.Fatalf("effect count = %d, want 1", got)
	}
	if got := simulator.RequestCount(); got != 2 {
		t.Fatalf("request count = %d, want 2", got)
	}
	if got := len(simulator.History()); got != 1 {
		t.Fatalf("history length = %d, want one unique effect", got)
	}
}

func TestSimulatorRejectsInvalidAndExpiredSignatures(t *testing.T) {
	simulator, err := NewSimulator("publisher-secret", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(simulator.Handler())
	defer server.Close()
	payload := testPayload()
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}

	expiredTimestamp := strconv.FormatInt(time.Now().Add(-time.Hour).Unix(), 10)
	tests := []struct {
		name      string
		timestamp string
		signature string
	}{
		{name: "invalid signature", timestamp: strconv.FormatInt(time.Now().Unix(), 10), signature: "sha256=bad"},
		{name: "expired timestamp", timestamp: expiredTimestamp, signature: Sign("publisher-secret", expiredTimestamp, body)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			request, err := http.NewRequest(http.MethodPost, server.URL, bytes.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			request.Header.Set(HeaderTimestamp, tt.timestamp)
			request.Header.Set(HeaderSignature, tt.signature)
			request.Header.Set(HeaderIdempotencyKey, payload.IdempotencyKey)
			request.Header.Set("Content-Type", "application/json")
			response, err := server.Client().Do(request)
			if err != nil {
				t.Fatal(err)
			}
			response.Body.Close()
			if response.StatusCode != http.StatusUnauthorized {
				t.Fatalf("status = %d, want 401", response.StatusCode)
			}
		})
	}
	if got := simulator.EffectCount(); got != 0 {
		t.Fatalf("invalid requests caused %d effects, want 0", got)
	}
}

func testPayload() Payload {
	return Payload{
		Version:        "reward.callback.v1",
		RewardID:       "reward-1",
		PublisherID:    "publisher-1",
		UserID:         "user-1",
		Amount:         50,
		Unit:           "points",
		EventTimestamp: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC),
		IdempotencyKey: "reward-1",
	}
}
