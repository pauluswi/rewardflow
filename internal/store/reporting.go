package store

import (
	"errors"
	"sort"
	"time"

	"github.com/pauluswi/rewardflow/internal/domain"
)

var ErrInvalidReportQuery = errors.New("invalid reporting query")

type ReportQuery struct {
	Start  time.Time
	End    time.Time
	Limit  int
	Offset int
}

type RewardAmount struct {
	Unit   string `json:"unit"`
	Amount int64  `json:"amount"`
}

type DeliveryCounts struct {
	Pending   int `json:"pending"`
	Sending   int `json:"sending"`
	Succeeded int `json:"succeeded"`
	Dead      int `json:"dead"`
}

type PublisherStatistics struct {
	PublisherID           string         `json:"publisher_id"`
	EngagementCount       int            `json:"engagement_count"`
	RewardCount           int            `json:"reward_count"`
	RewardAmounts         []RewardAmount `json:"reward_amounts"`
	CallbackDeliveryCount int            `json:"callback_delivery_count"`
	CallbackDeliveries    DeliveryCounts `json:"callback_deliveries"`
	CallbackAttemptCount  int            `json:"callback_attempt_count"`
	CallbackRetryCount    int            `json:"callback_retry_count"`
}

type DeliveryRecord struct {
	ID             string                        `json:"id"`
	RewardID       string                        `json:"reward_id"`
	PublisherID    string                        `json:"publisher_id"`
	CorrelationID  string                        `json:"correlation_id"`
	EventTimestamp time.Time                     `json:"event_timestamp"`
	Status         domain.CallbackDeliveryStatus `json:"status"`
	AttemptCount   int                           `json:"attempt_count"`
	LastAttemptAt  *time.Time                    `json:"last_attempt_at,omitempty"`
	LastStatusCode int                           `json:"last_status_code,omitempty"`
}

type DailyReport struct {
	Date                  string         `json:"date"`
	EngagementCount       int            `json:"engagement_count"`
	RewardCount           int            `json:"reward_count"`
	RewardAmounts         []RewardAmount `json:"reward_amounts"`
	CallbackDeliveryCount int            `json:"callback_delivery_count"`
	CallbackDeliveries    DeliveryCounts `json:"callback_deliveries"`
	CallbackAttemptCount  int            `json:"callback_attempt_count"`
	CallbackRetryCount    int            `json:"callback_retry_count"`
}

func validateReportQuery(query ReportQuery, paginated bool) error {
	if !query.Start.IsZero() && !query.End.IsZero() && !query.Start.Before(query.End) {
		return ErrInvalidReportQuery
	}
	if paginated && (query.Limit <= 0 || query.Offset < 0) {
		return ErrInvalidReportQuery
	}
	return nil
}

func inReportRange(value time.Time, query ReportQuery) bool {
	return (query.Start.IsZero() || !value.Before(query.Start)) &&
		(query.End.IsZero() || value.Before(query.End))
}

func (s *MemoryStore) PublisherRewards(
	publisherID string,
	query ReportQuery,
) ([]domain.RewardLedgerEntry, int, error) {
	if err := validateReportQuery(query, true); err != nil {
		return nil, 0, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if _, exists := s.publishers[publisherID]; !exists {
		return nil, 0, ErrPublisherNotFound
	}
	rewards := make([]domain.RewardLedgerEntry, 0)
	for _, reward := range s.rewards {
		if reward.PublisherID == publisherID && inReportRange(reward.CreatedAt, query) {
			rewards = append(rewards, reward)
		}
	}
	sort.Slice(rewards, func(i, j int) bool {
		if rewards[i].CreatedAt.Equal(rewards[j].CreatedAt) {
			return rewards[i].RewardID < rewards[j].RewardID
		}
		return rewards[i].CreatedAt.After(rewards[j].CreatedAt)
	})
	total := len(rewards)
	return page(rewards, query.Offset, query.Limit), total, nil
}

func (s *MemoryStore) PublisherDeliveries(
	publisherID string,
	query ReportQuery,
) ([]DeliveryRecord, int, error) {
	if err := validateReportQuery(query, true); err != nil {
		return nil, 0, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if _, exists := s.publishers[publisherID]; !exists {
		return nil, 0, ErrPublisherNotFound
	}
	deliveries := make([]DeliveryRecord, 0)
	for _, delivery := range s.callbacks {
		if delivery.PublisherID != publisherID || !inReportRange(delivery.EventTimestamp, query) {
			continue
		}
		record := DeliveryRecord{
			ID: delivery.ID, RewardID: delivery.RewardID, PublisherID: delivery.PublisherID,
			CorrelationID: delivery.CorrelationID, EventTimestamp: delivery.EventTimestamp,
			Status: delivery.Status, AttemptCount: delivery.AttemptCount,
		}
		attempts := s.callbackLog[delivery.ID]
		if len(attempts) > 0 {
			last := attempts[len(attempts)-1]
			record.LastAttemptAt = &last.AttemptedAt
			record.LastStatusCode = last.StatusCode
		}
		deliveries = append(deliveries, record)
	}
	sort.Slice(deliveries, func(i, j int) bool {
		if deliveries[i].EventTimestamp.Equal(deliveries[j].EventTimestamp) {
			return deliveries[i].ID < deliveries[j].ID
		}
		return deliveries[i].EventTimestamp.After(deliveries[j].EventTimestamp)
	})
	total := len(deliveries)
	return page(deliveries, query.Offset, query.Limit), total, nil
}

func (s *MemoryStore) PublisherStatistics(
	publisherID string,
	query ReportQuery,
) (PublisherStatistics, error) {
	if err := validateReportQuery(query, false); err != nil {
		return PublisherStatistics{}, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if _, exists := s.publishers[publisherID]; !exists {
		return PublisherStatistics{}, ErrPublisherNotFound
	}
	result := PublisherStatistics{PublisherID: publisherID}
	rewardAmounts := make(map[string]int64)
	for _, engagement := range s.engagements {
		if engagement.PublisherID == publisherID && inReportRange(engagement.OccurredAt, query) {
			result.EngagementCount++
		}
	}
	for _, reward := range s.rewards {
		if reward.PublisherID == publisherID && inReportRange(reward.CreatedAt, query) {
			result.RewardCount++
			rewardAmounts[reward.Unit] += reward.Amount
		}
	}
	for _, delivery := range s.callbacks {
		if delivery.PublisherID != publisherID || !inReportRange(delivery.EventTimestamp, query) {
			continue
		}
		result.CallbackDeliveryCount++
		countDeliveryStatus(&result.CallbackDeliveries, delivery.Status)
		attempts := s.callbackLog[delivery.ID]
		result.CallbackAttemptCount += len(attempts)
		if delivery.AttemptCount > 1 {
			result.CallbackRetryCount += delivery.AttemptCount - 1
		}
	}
	result.RewardAmounts = sortedRewardAmounts(rewardAmounts)
	return result, nil
}

func (s *MemoryStore) PublisherDailyReports(
	publisherID string,
	query ReportQuery,
) ([]DailyReport, int, error) {
	if err := validateReportQuery(query, true); err != nil {
		return nil, 0, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if _, exists := s.publishers[publisherID]; !exists {
		return nil, 0, ErrPublisherNotFound
	}
	days := make(map[string]*DailyReport)
	amounts := make(map[string]map[string]int64)
	getDay := func(timestamp time.Time) *DailyReport {
		date := timestamp.UTC().Format("2006-01-02")
		report := days[date]
		if report == nil {
			report = &DailyReport{Date: date}
			days[date] = report
			amounts[date] = make(map[string]int64)
		}
		return report
	}
	for _, engagement := range s.engagements {
		if engagement.PublisherID == publisherID && inReportRange(engagement.OccurredAt, query) {
			getDay(engagement.OccurredAt).EngagementCount++
		}
	}
	for _, reward := range s.rewards {
		if reward.PublisherID == publisherID && inReportRange(reward.CreatedAt, query) {
			report := getDay(reward.CreatedAt)
			report.RewardCount++
			amounts[report.Date][reward.Unit] += reward.Amount
		}
	}
	for _, delivery := range s.callbacks {
		if delivery.PublisherID != publisherID || !inReportRange(delivery.EventTimestamp, query) {
			continue
		}
		report := getDay(delivery.EventTimestamp)
		report.CallbackDeliveryCount++
		countDeliveryStatus(&report.CallbackDeliveries, delivery.Status)
		attempts := s.callbackLog[delivery.ID]
		report.CallbackAttemptCount += len(attempts)
		if delivery.AttemptCount > 1 {
			report.CallbackRetryCount += delivery.AttemptCount - 1
		}
	}
	reports := make([]DailyReport, 0, len(days))
	for date, report := range days {
		report.RewardAmounts = sortedRewardAmounts(amounts[date])
		reports = append(reports, *report)
	}
	sort.Slice(reports, func(i, j int) bool { return reports[i].Date < reports[j].Date })
	total := len(reports)
	return page(reports, query.Offset, query.Limit), total, nil
}

func countDeliveryStatus(counts *DeliveryCounts, status domain.CallbackDeliveryStatus) {
	switch status {
	case domain.CallbackPending:
		counts.Pending++
	case domain.CallbackSending:
		counts.Sending++
	case domain.CallbackSucceeded:
		counts.Succeeded++
	case domain.CallbackDead:
		counts.Dead++
	}
}

func sortedRewardAmounts(amounts map[string]int64) []RewardAmount {
	units := make([]string, 0, len(amounts))
	for unit := range amounts {
		units = append(units, unit)
	}
	sort.Strings(units)
	result := make([]RewardAmount, 0, len(units))
	for _, unit := range units {
		result = append(result, RewardAmount{Unit: unit, Amount: amounts[unit]})
	}
	return result
}

func page[T any](items []T, offset, limit int) []T {
	if offset >= len(items) {
		return []T{}
	}
	end := offset + limit
	if end < offset || end > len(items) {
		end = len(items)
	}
	return append([]T(nil), items[offset:end]...)
}
