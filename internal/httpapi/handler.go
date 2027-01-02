package httpapi

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"github.com/pauluswi/rewardflow/internal/domain"
	"github.com/pauluswi/rewardflow/internal/observability"
	"github.com/pauluswi/rewardflow/internal/store"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

const (
	maxEngagementBodyBytes = 1 << 20
	correlationIDHeader    = "X-Correlation-ID"
)

var correlationSequence atomic.Uint64

type correlationContextKey struct{}

type Config struct {
	PublisherID             string
	PublisherToken          string
	MaxEventAge             time.Duration
	MaxFutureSkew           time.Duration
	MaxEventDurationSeconds int64
	Logger                  *slog.Logger
	Metrics                 *observability.Metrics
	QueueDepth              func() int
	CallbackQueueDepth      func() int
	Version                 string
}

type handler struct {
	store   store.Store
	config  Config
	metrics *observability.Metrics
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
	metrics := config.Metrics
	if metrics == nil {
		metrics = observability.NewMetrics()
	}
	if config.Version == "" {
		config.Version = "dev"
	}
	h := &handler{store: state, config: config, metrics: metrics}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", h.dashboard)
	mux.HandleFunc("GET /assets/dashboard.css", h.dashboardAsset("dashboard.css", "text/css; charset=utf-8"))
	mux.HandleFunc("GET /assets/dashboard.js", h.dashboardAsset("dashboard.js", "text/javascript; charset=utf-8"))
	mux.HandleFunc("/healthz", h.health)
	mux.HandleFunc("/readyz", h.ready)
	mux.HandleFunc("/api/v1/engagements", h.acceptEngagement)
	mux.HandleFunc("GET /api/v1/publishers/{publisher_id}/statistics", h.reportStatistics)
	mux.HandleFunc("GET /api/v1/publishers/{publisher_id}/rewards", h.reportRewards)
	mux.HandleFunc("GET /api/v1/publishers/{publisher_id}/deliveries", h.reportDeliveries)
	mux.HandleFunc("GET /api/v1/publishers/{publisher_id}/reports/daily", h.reportDaily)
	mux.HandleFunc("/version", h.version)
	mux.HandleFunc("/metrics", h.metricsHandler)
	return h.instrument(mux)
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

func (h *handler) version(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	h.writeJSON(w, http.StatusOK, struct {
		Service   string `json:"service"`
		Version   string `json:"version"`
		GoVersion string `json:"go_version"`
	}{Service: "rewardflow", Version: h.config.Version, GoVersion: runtime.Version()})
}

func (h *handler) metricsHandler(w http.ResponseWriter, r *http.Request) {
	eventDepth, callbackDepth := 0, 0
	if h.config.QueueDepth != nil {
		eventDepth = h.config.QueueDepth()
	}
	if h.config.CallbackQueueDepth != nil {
		callbackDepth = h.config.CallbackQueueDepth()
	}
	h.metrics.SetQueueDepth(eventDepth, callbackDepth)
	h.metrics.ServeHTTP(w, r)
}

func (h *handler) instrument(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		correlationID := r.Header.Get(correlationIDHeader)
		if !validCorrelationID(correlationID) {
			correlationID = nextCorrelationID()
		}
		w.Header().Set(correlationIDHeader, correlationID)
		ctx := otel.GetTextMapPropagator().Extract(r.Context(), propagation.HeaderCarrier(r.Header))
		ctx = context.WithValue(ctx, correlationContextKey{}, correlationID)
		route := metricRoute(r.URL.Path)
		ctx, span := otel.Tracer("rewardflow/httpapi").Start(
			ctx,
			r.Method+" "+route,
			trace.WithSpanKind(trace.SpanKindServer),
			trace.WithAttributes(
				attribute.String("http.request.method", r.Method),
				attribute.String("http.route", route),
				attribute.String("rewardflow.correlation_id", correlationID),
			),
		)
		defer span.End()
		recorder := &statusRecorder{ResponseWriter: w}
		startedAt := time.Now()
		next.ServeHTTP(recorder, r.WithContext(ctx))
		status := recorder.status
		if status == 0 {
			status = http.StatusOK
		}
		duration := time.Since(startedAt)
		span.SetAttributes(attribute.Int("http.response.status_code", status))
		if status >= http.StatusInternalServerError {
			span.SetStatus(codes.Error, http.StatusText(status))
		}
		h.metrics.ObserveHTTP(r.Method, route, status, duration)
		if h.config.Logger != nil {
			h.config.Logger.Info("HTTP request completed",
				"method", r.Method,
				"route", route,
				"status_code", status,
				"duration_seconds", duration.Seconds(),
				"correlation_id", correlationID,
			)
		}
	})
}

func validCorrelationID(value string) bool {
	if len(value) == 0 || len(value) > 128 {
		return false
	}
	for _, char := range value {
		if !(char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' ||
			char >= '0' && char <= '9' || char == '-' || char == '_' ||
			char == '.' || char == ':') {
			return false
		}
	}
	return true
}

func metricRoute(path string) string {
	switch path {
	case "/", "/assets/dashboard.css", "/assets/dashboard.js",
		"/healthz", "/readyz", "/version", "/metrics", "/api/v1/engagements":
		return path
	}
	const publisherRoutePrefix = "/api/v1/publishers/"
	if strings.HasPrefix(path, publisherRoutePrefix) {
		switch {
		case strings.HasSuffix(path, "/statistics"):
			return publisherRoutePrefix + "{publisher_id}/statistics"
		case strings.HasSuffix(path, "/rewards"):
			return publisherRoutePrefix + "{publisher_id}/rewards"
		case strings.HasSuffix(path, "/deliveries"):
			return publisherRoutePrefix + "{publisher_id}/deliveries"
		case strings.HasSuffix(path, "/reports/daily"):
			return publisherRoutePrefix + "{publisher_id}/reports/daily"
		}
	}
	return "unmatched"
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (w *statusRecorder) WriteHeader(status int) {
	if w.status != 0 {
		return
	}
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusRecorder) Write(body []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(body)
}

func (w *statusRecorder) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func (h *handler) acceptEngagement(w http.ResponseWriter, r *http.Request) {
	correlationID, _ := r.Context().Value(correlationContextKey{}).(string)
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
	traceCarrier := propagation.MapCarrier{}
	otel.GetTextMapPropagator().Inject(r.Context(), traceCarrier)
	event.Traceparent = traceCarrier.Get("traceparent")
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
