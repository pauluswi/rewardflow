package domain

import (
	"errors"
	"strings"
	"time"
)

var ErrInvalidRecord = errors.New("invalid domain record")

type PublisherStatus string

const (
	PublisherActive    PublisherStatus = "active"
	PublisherSuspended PublisherStatus = "suspended"
)

type Publisher struct {
	ID                string
	Name              string
	Status            PublisherStatus
	AllowedEventTypes []string
}

func (p Publisher) Validate() error {
	if strings.TrimSpace(p.ID) == "" ||
		strings.TrimSpace(p.Name) == "" ||
		(p.Status != PublisherActive && p.Status != PublisherSuspended) ||
		len(p.AllowedEventTypes) == 0 {
		return ErrInvalidRecord
	}
	for _, eventType := range p.AllowedEventTypes {
		if strings.TrimSpace(eventType) == "" {
			return ErrInvalidRecord
		}
	}
	return nil
}

type CampaignStatus string

const (
	CampaignActive    CampaignStatus = "active"
	CampaignSuspended CampaignStatus = "suspended"
)

type Campaign struct {
	ID          string
	PublisherID string
	Name        string
	Status      CampaignStatus
}

func (c Campaign) Validate() error {
	if strings.TrimSpace(c.ID) == "" ||
		strings.TrimSpace(c.PublisherID) == "" ||
		strings.TrimSpace(c.Name) == "" ||
		(c.Status != CampaignActive && c.Status != CampaignSuspended) {
		return ErrInvalidRecord
	}
	return nil
}

type RewardRule struct {
	ID                     string
	CampaignID             string
	Version                string
	EventType              string
	MinimumDurationSeconds int64
	RewardAmount           int64
	RewardUnit             string
	Enabled                bool
}

func (r RewardRule) Validate() error {
	if strings.TrimSpace(r.ID) == "" ||
		strings.TrimSpace(r.CampaignID) == "" ||
		strings.TrimSpace(r.Version) == "" ||
		strings.TrimSpace(r.EventType) == "" ||
		r.MinimumDurationSeconds < 0 ||
		r.RewardAmount <= 0 ||
		strings.TrimSpace(r.RewardUnit) == "" {
		return ErrInvalidRecord
	}
	return nil
}

type EngagementEvent struct {
	PublisherID     string
	EventID         string
	UserID          string
	CampaignID      string
	EventType       string
	DurationSeconds int64
	OccurredAt      time.Time
}

func (e EngagementEvent) Validate() error {
	if strings.TrimSpace(e.PublisherID) == "" ||
		strings.TrimSpace(e.EventID) == "" ||
		strings.TrimSpace(e.UserID) == "" ||
		strings.TrimSpace(e.CampaignID) == "" ||
		strings.TrimSpace(e.EventType) == "" ||
		e.DurationSeconds < 0 ||
		e.OccurredAt.IsZero() {
		return ErrInvalidRecord
	}
	return nil
}

type RewardStatus string

const RewardPosted RewardStatus = "posted"

type RewardLedgerEntry struct {
	RewardID    string
	PublisherID string
	UserID      string
	CampaignID  string
	EventID     string
	RuleVersion string
	Amount      int64
	Unit        string
	CreatedAt   time.Time
	Status      RewardStatus
}

func (r RewardLedgerEntry) Validate() error {
	if strings.TrimSpace(r.RewardID) == "" ||
		strings.TrimSpace(r.PublisherID) == "" ||
		strings.TrimSpace(r.UserID) == "" ||
		strings.TrimSpace(r.CampaignID) == "" ||
		strings.TrimSpace(r.EventID) == "" ||
		strings.TrimSpace(r.RuleVersion) == "" ||
		r.Amount <= 0 ||
		strings.TrimSpace(r.Unit) == "" ||
		r.CreatedAt.IsZero() ||
		r.Status != RewardPosted {
		return ErrInvalidRecord
	}
	return nil
}

type OutboxEvent struct {
	ID            string
	EventType     string
	AggregateID   string
	CorrelationID string
	OccurredAt    time.Time
	Engagement    EngagementEvent
	CreatedAt     time.Time
	Published     bool
}

type CallbackDeliveryStatus string

const (
	CallbackPending   CallbackDeliveryStatus = "pending"
	CallbackSucceeded CallbackDeliveryStatus = "succeeded"
	CallbackDead      CallbackDeliveryStatus = "dead"
)

type CallbackDelivery struct {
	ID            string
	RewardID      string
	PublisherID   string
	Status        CallbackDeliveryStatus
	AttemptCount  int
	NextAttemptAt time.Time
}

type CallbackAttempt struct {
	DeliveryID    string
	AttemptNumber int
	StatusCode    int
	Error         string
	AttemptedAt   time.Time
}
