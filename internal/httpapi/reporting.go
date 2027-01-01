package httpapi

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/pauluswi/rewardflow/internal/domain"
	"github.com/pauluswi/rewardflow/internal/store"
)

const (
	defaultReportLimit = 50
	maxReportLimit     = 100
)

type paginatedReportResponse[T any] struct {
	PublisherID string `json:"publisher_id"`
	Total       int    `json:"total"`
	Limit       int    `json:"limit"`
	Offset      int    `json:"offset"`
	Items       []T    `json:"items"`
}

func (h *handler) reportStatistics(w http.ResponseWriter, r *http.Request) {
	publisherID, ok := h.authorizedReportPublisher(w, r)
	if !ok {
		return
	}
	query, err := parseReportQuery(r, false)
	if err != nil {
		h.writeError(w, http.StatusBadRequest, "INVALID_QUERY", err.Error(), requestCorrelationID(r))
		return
	}
	result, err := h.store.PublisherStatistics(publisherID, query)
	if err != nil {
		h.writeReportStoreError(w, err, r)
		return
	}
	h.writeJSON(w, http.StatusOK, result)
}

func (h *handler) reportRewards(w http.ResponseWriter, r *http.Request) {
	publisherID, ok := h.authorizedReportPublisher(w, r)
	if !ok {
		return
	}
	query, err := parseReportQuery(r, true)
	if err != nil {
		h.writeError(w, http.StatusBadRequest, "INVALID_QUERY", err.Error(), requestCorrelationID(r))
		return
	}
	items, total, err := h.store.PublisherRewards(publisherID, query)
	if err != nil {
		h.writeReportStoreError(w, err, r)
		return
	}
	h.writeJSON(w, http.StatusOK, paginatedReportResponse[domain.RewardLedgerEntry]{
		PublisherID: publisherID, Total: total, Limit: query.Limit, Offset: query.Offset,
		Items: items,
	})
}

func (h *handler) reportDeliveries(w http.ResponseWriter, r *http.Request) {
	publisherID, ok := h.authorizedReportPublisher(w, r)
	if !ok {
		return
	}
	query, err := parseReportQuery(r, true)
	if err != nil {
		h.writeError(w, http.StatusBadRequest, "INVALID_QUERY", err.Error(), requestCorrelationID(r))
		return
	}
	items, total, err := h.store.PublisherDeliveries(publisherID, query)
	if err != nil {
		h.writeReportStoreError(w, err, r)
		return
	}
	h.writeJSON(w, http.StatusOK, paginatedReportResponse[store.DeliveryRecord]{
		PublisherID: publisherID, Total: total, Limit: query.Limit, Offset: query.Offset, Items: items,
	})
}

func (h *handler) reportDaily(w http.ResponseWriter, r *http.Request) {
	publisherID, ok := h.authorizedReportPublisher(w, r)
	if !ok {
		return
	}
	query, err := parseReportQuery(r, true)
	if err != nil {
		h.writeError(w, http.StatusBadRequest, "INVALID_QUERY", err.Error(), requestCorrelationID(r))
		return
	}
	items, total, err := h.store.PublisherDailyReports(publisherID, query)
	if err != nil {
		h.writeReportStoreError(w, err, r)
		return
	}
	h.writeJSON(w, http.StatusOK, paginatedReportResponse[store.DailyReport]{
		PublisherID: publisherID, Total: total, Limit: query.Limit, Offset: query.Offset, Items: items,
	})
}

func (h *handler) authorizedReportPublisher(w http.ResponseWriter, r *http.Request) (string, bool) {
	correlationID := requestCorrelationID(r)
	if h.store == nil {
		h.writeError(w, http.StatusServiceUnavailable, "NOT_READY", "The service is not ready.", correlationID)
		return "", false
	}
	if !h.authenticated(r) {
		w.Header().Set("WWW-Authenticate", `Bearer realm="rewardflow"`)
		h.writeError(w, http.StatusUnauthorized, "UNAUTHORIZED", "Valid publisher credentials are required.", correlationID)
		return "", false
	}
	publisherID := r.PathValue("publisher_id")
	if publisherID != h.config.PublisherID {
		h.writeError(w, http.StatusForbidden, "PUBLISHER_FORBIDDEN", "The authenticated publisher cannot access this report.", correlationID)
		return "", false
	}
	if _, exists := h.store.Publisher(publisherID); !exists {
		h.writeError(w, http.StatusNotFound, "PUBLISHER_NOT_FOUND", "The publisher does not exist.", correlationID)
		return "", false
	}
	return publisherID, true
}

func parseReportQuery(r *http.Request, paginated bool) (store.ReportQuery, error) {
	allowed := map[string]bool{"start_date": true, "end_date": true}
	if paginated {
		allowed["limit"] = true
		allowed["offset"] = true
	}
	for key, values := range r.URL.Query() {
		if !allowed[key] || len(values) != 1 {
			return store.ReportQuery{}, errors.New("query parameters are invalid or repeated")
		}
	}

	query := store.ReportQuery{Limit: defaultReportLimit}
	if !paginated {
		query.Limit = 0
	}
	startText := r.URL.Query().Get("start_date")
	if startText != "" {
		start, err := time.Parse("2006-01-02", startText)
		if err != nil {
			return store.ReportQuery{}, errors.New("start_date must use YYYY-MM-DD")
		}
		query.Start = start.UTC()
	}
	endText := r.URL.Query().Get("end_date")
	if endText != "" {
		end, err := time.Parse("2006-01-02", endText)
		if err != nil {
			return store.ReportQuery{}, errors.New("end_date must use YYYY-MM-DD")
		}
		query.End = end.UTC().AddDate(0, 0, 1)
	}
	if !query.Start.IsZero() && !query.End.IsZero() && !query.Start.Before(query.End) {
		return store.ReportQuery{}, errors.New("start_date must not be after end_date")
	}
	if paginated {
		if value := r.URL.Query().Get("limit"); value != "" {
			limit, err := strconv.Atoi(value)
			if err != nil || limit < 1 || limit > maxReportLimit {
				return store.ReportQuery{}, errors.New("limit must be an integer from 1 to 100")
			}
			query.Limit = limit
		}
		if value := r.URL.Query().Get("offset"); value != "" {
			offset, err := strconv.Atoi(value)
			if err != nil || offset < 0 {
				return store.ReportQuery{}, errors.New("offset must be a non-negative integer")
			}
			query.Offset = offset
		}
	}
	return query, nil
}

func (h *handler) writeReportStoreError(w http.ResponseWriter, err error, r *http.Request) {
	switch {
	case errors.Is(err, store.ErrPublisherNotFound):
		h.writeError(w, http.StatusNotFound, "PUBLISHER_NOT_FOUND", "The publisher does not exist.", requestCorrelationID(r))
	case errors.Is(err, store.ErrInvalidReportQuery):
		h.writeError(w, http.StatusBadRequest, "INVALID_QUERY", "The reporting query is invalid.", requestCorrelationID(r))
	default:
		h.writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "The report could not be generated.", requestCorrelationID(r))
	}
}

func requestCorrelationID(r *http.Request) string {
	correlationID, _ := r.Context().Value(correlationContextKey{}).(string)
	return correlationID
}
