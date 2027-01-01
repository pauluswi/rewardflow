package httpapi

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/pauluswi/rewardflow/internal/domain"
	"github.com/pauluswi/rewardflow/internal/store"
)

const maxEngagementBodyBytes = 1 << 20

var correlationSequence atomic.Uint64

type Config struct {
	PublisherID             string
	PublisherToken          string
	MaxEventAge             time.Duration
	MaxFutureSkew           time.Duration
	MaxEventDurationSeconds int64
}

type handler struct {
	store  store.Store
	config Config
}

type engagementRequest struct {
	PublisherID     string    `json:"publisher_id"`
	UserID          string    `json:"user_id"`
	CampaignID      string    `json:"campaign_id"`
	EventType       string    `json:"event_type"`
	DurationSeconds int64     `json:"duration_seconds"`
	EventID         string    `json:"event_id"`
	OccurredAt      time.Time `json:"occurred_at"`
}

type engagementResponse struct {
	PublisherID   string `json:"publisher_id"`
	EventID       string `json:"event_id"`
	Status        string `json:"status"`
	CorrelationID string `json:"correlation_id"`
}

type errorResponse struct {
	Code          string `json:"code"`
	Message       string `json:"message"`
	CorrelationID string `json:"correlation_id"`
}

func NewHandler(state store.Store, config Config) http.Handler {
	h := &handler{store: state, config: config}
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", h.health)
	mux.HandleFunc("/readyz", h.ready)
	mux.HandleFunc("/api/v1/engagements", h.acceptEngagement)
	return mux
}

func (h *handler) health(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok\n"))
}

func (h *handler) ready(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if h.store == nil {
		http.Error(w, "not ready", http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ready\n"))
}

func (h *handler) acceptEngagement(w http.ResponseWriter, r *http.Request) {
	correlationID := nextCorrelationID()
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		h.writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Use POST for engagement submission.", correlationID)
		return
	}
	if h.store == nil {
		h.writeError(w, http.StatusServiceUnavailable, "NOT_READY", "The service is not ready.", correlationID)
		return
	}
	if !h.authenticated(r) {
		w.Header().Set("WWW-Authenticate", `Bearer realm="rewardflow"`)
		h.writeError(w, http.StatusUnauthorized, "UNAUTHORIZED", "Valid publisher credentials are required.", correlationID)
		return
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		h.writeError(w, http.StatusUnsupportedMediaType, "UNSUPPORTED_MEDIA_TYPE", "Content-Type must be application/json.", correlationID)
		return
	}

	var request engagementRequest
	r.Body = http.MaxBytesReader(w, r.Body, maxEngagementBodyBytes)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			h.writeError(w, http.StatusRequestEntityTooLarge, "REQUEST_TOO_LARGE", "The request body exceeds the allowed size.", correlationID)
			return
		}
		h.writeError(w, http.StatusBadRequest, "INVALID_JSON", "The request body must be valid JSON.", correlationID)
		return
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		h.writeError(w, http.StatusBadRequest, "INVALID_JSON", "The request body must contain exactly one JSON value.", correlationID)
		return
	}
	if strings.TrimSpace(request.PublisherID) != h.config.PublisherID {
		h.writeError(w, http.StatusForbidden, "PUBLISHER_MISMATCH", "The request publisher does not match the authenticated publisher.", correlationID)
		return
	}

	event := domain.EngagementEvent{
		PublisherID:     request.PublisherID,
		EventID:         request.EventID,
		UserID:          request.UserID,
		CampaignID:      request.CampaignID,
		EventType:       request.EventType,
		DurationSeconds: request.DurationSeconds,
		OccurredAt:      request.OccurredAt.UTC(),
	}
	if err := event.Validate(); err != nil {
		h.writeError(w, http.StatusBadRequest, "INVALID_ENGAGEMENT", "Required engagement fields are missing or invalid.", correlationID)
		return
	}
	if event.DurationSeconds > h.config.MaxEventDurationSeconds {
		h.writeError(w, http.StatusBadRequest, "INVALID_DURATION", "duration_seconds exceeds the configured maximum.", correlationID)
		return
	}
	now := time.Now().UTC()
	if event.OccurredAt.Before(now.Add(-h.config.MaxEventAge)) ||
		event.OccurredAt.After(now.Add(h.config.MaxFutureSkew)) {
		h.writeError(w, http.StatusUnprocessableEntity, "EVENT_TIMESTAMP_OUT_OF_RANGE", "occurred_at is outside the configured time window.", correlationID)
		return
	}

	accepted, _, err := h.store.AcceptEngagement(event, correlationID)
	if err != nil {
		h.writeStoreError(w, err, correlationID)
		return
	}
	h.writeJSON(w, http.StatusAccepted, engagementResponse{
		PublisherID:   accepted.PublisherID,
		EventID:       accepted.EventID,
		Status:        "accepted",
		CorrelationID: correlationID,
	})
}

func (h *handler) authenticated(r *http.Request) bool {
	if h.config.PublisherID == "" || h.config.PublisherToken == "" {
		return false
	}
	fields := strings.Fields(r.Header.Get("Authorization"))
	if len(fields) != 2 || !strings.EqualFold(fields[0], "Bearer") {
		return false
	}
	expected := sha256.Sum256([]byte(h.config.PublisherToken))
	provided := sha256.Sum256([]byte(fields[1]))
	return subtle.ConstantTimeCompare(expected[:], provided[:]) == 1
}

func (h *handler) writeStoreError(w http.ResponseWriter, err error, correlationID string) {
	switch {
	case errors.Is(err, domain.ErrInvalidRecord):
		h.writeError(w, http.StatusBadRequest, "INVALID_ENGAGEMENT", "Required engagement fields are missing or invalid.", correlationID)
	case errors.Is(err, store.ErrIdempotencyConflict):
		h.writeError(w, http.StatusConflict, "IDEMPOTENCY_CONFLICT", "The event ID was already used with different data.", correlationID)
	case errors.Is(err, store.ErrUnsupportedEventType):
		h.writeError(w, http.StatusUnprocessableEntity, "UNSUPPORTED_EVENT_TYPE", "The publisher is not allowed to submit this event type.", correlationID)
	case errors.Is(err, store.ErrCampaignNotFound):
		h.writeError(w, http.StatusNotFound, "CAMPAIGN_NOT_FOUND", "The campaign does not exist.", correlationID)
	case errors.Is(err, store.ErrPublisherNotFound), errors.Is(err, store.ErrPublisherInactive):
		h.writeError(w, http.StatusForbidden, "PUBLISHER_UNAVAILABLE", "The publisher is not active.", correlationID)
	case errors.Is(err, store.ErrPublisherCampaignMismatch):
		h.writeError(w, http.StatusForbidden, "CAMPAIGN_FORBIDDEN", "The campaign does not belong to this publisher.", correlationID)
	case errors.Is(err, store.ErrCampaignInactive):
		h.writeError(w, http.StatusUnprocessableEntity, "CAMPAIGN_INACTIVE", "The campaign is not active.", correlationID)
	default:
		h.writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "The engagement could not be accepted.", correlationID)
	}
}

func (h *handler) writeError(w http.ResponseWriter, status int, code, message, correlationID string) {
	h.writeJSON(w, status, errorResponse{
		Code:          code,
		Message:       message,
		CorrelationID: correlationID,
	})
}

func (h *handler) writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func nextCorrelationID() string {
	return fmt.Sprintf("rf-%d", correlationSequence.Add(1))
}
