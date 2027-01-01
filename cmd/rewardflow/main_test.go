package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/pauluswi/rewardflow/internal/callback"
)

func TestMockPublisherHandlerRoutesToBothReceivers(t *testing.T) {
	tests := []struct {
		name string
		path string
		id   string
	}{
		{name: "first publisher", path: "/mock/publisher-one/callback", id: "publisher-one"},
		{name: "second publisher", path: "/mock/publisher-two/callback", id: "publisher-two"},
	}
	simulators := make([]*callback.Simulator, len(tests))
	handlers := make([]http.Handler, len(tests))
	for i := range tests {
		simulator, err := callback.NewSimulator("secret-"+tests[i].id, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		simulators[i] = simulator
		handlers[i] = simulator.Handler()
	}
	server := httptest.NewServer(mockPublisherHandler(handlers[0], handlers[1]))
	defer server.Close()

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			payload := callback.Payload{
				Version:        "reward.callback.v1",
				RewardID:       "reward-" + test.id,
				PublisherID:    test.id,
				UserID:         "user-1",
				Amount:         50,
				Unit:           "points",
				EventTimestamp: time.Now().UTC(),
				IdempotencyKey: "reward-" + test.id,
			}
			body, err := json.Marshal(payload)
			if err != nil {
				t.Fatal(err)
			}
			timestamp := strconv.FormatInt(time.Now().Unix(), 10)
			request, err := http.NewRequest(http.MethodPost, server.URL+test.path, bytes.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			request.Header.Set(callback.HeaderTimestamp, timestamp)
			request.Header.Set(callback.HeaderSignature, callback.Sign("secret-"+test.id, timestamp, body))
			request.Header.Set(callback.HeaderIdempotencyKey, payload.IdempotencyKey)
			request.Header.Set("Content-Type", "application/json")
			response, err := server.Client().Do(request)
			if err != nil {
				t.Fatal(err)
			}
			response.Body.Close()
			if response.StatusCode != http.StatusOK {
				t.Fatalf("status = %d, want 200", response.StatusCode)
			}
		})
	}
	for i, simulator := range simulators {
		if got := simulator.EffectCount(); got != 1 {
			t.Errorf("%s effect count = %d, want 1", tests[i].name, got)
		}
	}
}
