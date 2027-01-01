package callback

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pauluswi/rewardflow/internal/domain"
)

const (
	HeaderTimestamp      = "X-RewardFlow-Timestamp"
	HeaderSignature      = "X-RewardFlow-Signature"
	HeaderCorrelationID  = "X-Correlation-ID"
	HeaderIdempotencyKey = "Idempotency-Key"
	maxCallbackBodyBytes = 1 << 20
)

var ErrInvalidSimulator = errors.New("callback simulator secret and timestamp tolerance must be configured")

type Payload struct {
	Version        string    `json:"version"`
	RewardID       string    `json:"reward_id"`
	PublisherID    string    `json:"publisher_id"`
	UserID         string    `json:"user_id"`
	Amount         int64     `json:"amount"`
	Unit           string    `json:"unit"`
	EventTimestamp time.Time `json:"event_timestamp"`
	IdempotencyKey string    `json:"idempotency_key"`
}

func (p Payload) Validate() error {
	if p.Version != "reward.callback.v1" ||
		strings.TrimSpace(p.RewardID) == "" ||
		strings.TrimSpace(p.PublisherID) == "" ||
		strings.TrimSpace(p.UserID) == "" ||
		p.Amount <= 0 ||
		strings.TrimSpace(p.Unit) == "" ||
		p.EventTimestamp.IsZero() ||
		strings.TrimSpace(p.IdempotencyKey) == "" {
		return domain.ErrInvalidRecord
	}
	return nil
}

type SimulatedResponse struct {
	StatusCode int
	Delay      time.Duration
	RetryAfter string
}

type Simulator struct {
	secret  string
	maxSkew time.Duration
	now     func() time.Time

	mu           sync.Mutex
	seen         map[string]struct{}
	history      []Payload
	requestCount int
	responses    []SimulatedResponse
}

func NewSimulator(secret string, maxSkew time.Duration) (*Simulator, error) {
	if strings.TrimSpace(secret) == "" || maxSkew <= 0 {
		return nil, ErrInvalidSimulator
	}
	return &Simulator{
		secret:  secret,
		maxSkew: maxSkew,
		now:     time.Now,
		seen:    make(map[string]struct{}),
	}, nil
}

func GenerateSecret() (string, error) {
	value := make([]byte, 32)
	if _, err := rand.Read(value); err != nil {
		return "", fmt.Errorf("generate callback secret: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(value), nil
}

func (s *Simulator) Handler() http.Handler {
	return http.HandlerFunc(s.handle)
}

func (s *Simulator) SetResponses(responses ...SimulatedResponse) error {
	for _, response := range responses {
		if response.StatusCode < 200 || response.StatusCode > 599 || response.Delay < 0 {
			return fmt.Errorf("invalid simulated callback response")
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.responses = append([]SimulatedResponse(nil), responses...)
	return nil
}

func (s *Simulator) History() []Payload {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Payload(nil), s.history...)
}

func (s *Simulator) EffectCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.history)
}

func (s *Simulator) RequestCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.requestCount
}

func (s *Simulator) handle(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		http.Error(w, "callback content type must be application/json", http.StatusUnsupportedMediaType)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxCallbackBodyBytes))
	if err != nil {
		http.Error(w, "invalid callback body", http.StatusBadRequest)
		return
	}
	var payload Payload
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payload); err != nil || decoder.Decode(&struct{}{}) != io.EOF || payload.Validate() != nil {
		http.Error(w, "invalid callback payload", http.StatusBadRequest)
		return
	}
	timestampText := r.Header.Get(HeaderTimestamp)
	timestamp, err := strconv.ParseInt(timestampText, 10, 64)
	if err != nil {
		http.Error(w, "invalid callback timestamp", http.StatusUnauthorized)
		return
	}
	age := s.now().Sub(time.Unix(timestamp, 0))
	if age > s.maxSkew || age < -s.maxSkew {
		http.Error(w, "invalid callback timestamp", http.StatusUnauthorized)
		return
	}
	if r.Header.Get(HeaderIdempotencyKey) != payload.IdempotencyKey ||
		!Verify(s.secret, timestampText, body, r.Header.Get(HeaderSignature)) {
		http.Error(w, "invalid callback signature", http.StatusUnauthorized)
		return
	}

	s.mu.Lock()
	s.requestCount++
	if _, duplicate := s.seen[payload.IdempotencyKey]; duplicate {
		s.mu.Unlock()
		writeSimulatorResponse(w, SimulatedResponse{StatusCode: http.StatusOK}, true)
		return
	}
	response := SimulatedResponse{StatusCode: http.StatusOK}
	if len(s.responses) > 0 {
		response = s.responses[0]
		s.responses = s.responses[1:]
	}
	if response.StatusCode >= 200 && response.StatusCode < 300 {
		s.seen[payload.IdempotencyKey] = struct{}{}
		s.history = append(s.history, payload)
	}
	s.mu.Unlock()

	if response.Delay > 0 {
		timer := time.NewTimer(response.Delay)
		defer timer.Stop()
		select {
		case <-r.Context().Done():
			return
		case <-timer.C:
		}
	}
	writeSimulatorResponse(w, response, false)
}

func Sign(secret, timestamp string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(timestamp + "."))
	_, _ = mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func Verify(secret, timestamp string, body []byte, signature string) bool {
	const prefix = "sha256="
	if !strings.HasPrefix(signature, prefix) {
		return false
	}
	provided, err := hex.DecodeString(strings.TrimPrefix(signature, prefix))
	if err != nil {
		return false
	}
	expected, err := hex.DecodeString(strings.TrimPrefix(Sign(secret, timestamp, body), prefix))
	return err == nil && len(provided) == len(expected) &&
		subtle.ConstantTimeCompare(provided, expected) == 1
}

func writeSimulatorResponse(w http.ResponseWriter, response SimulatedResponse, duplicate bool) {
	if response.RetryAfter != "" {
		w.Header().Set("Retry-After", response.RetryAfter)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(response.StatusCode)
	status := "accepted"
	if duplicate {
		status = "duplicate"
	}
	_ = json.NewEncoder(w).Encode(struct {
		Status string `json:"status"`
	}{Status: status})
}
