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
	CallbackURL       string
	CallbackSecret    string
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
	if (strings.TrimSpace(p.CallbackURL) == "") != (strings.TrimSpace(p.CallbackSecret) == "") {
		return ErrInvalidRecord
	}
	return nil
}

type CampaignStatus string

const (
	CampaignActive    CampaignStatus = "active"
	CampaignSuspended CampaignStatus = "suspended"
)

type Campaign struct {
	ID                string
	PublisherID       string
	Name              string
	Status            CampaignStatus
	MaxRewardsPerUser int
	MaxRewardsTotal   int
}

func (c Campaign) Validate() error {
	if strings.TrimSpace(c.ID) == "" ||
		strings.TrimSpace(c.PublisherID) == "" ||
		strings.TrimSpace(c.Name) == "" ||
		c.MaxRewardsPerUser < 0 ||
		c.MaxRewardsTotal < 0 ||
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
	Traceparent     string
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
	RewardID    string       `json:"reward_id"`
	PublisherID string       `json:"publisher_id"`
	UserID      string       `json:"user_id"`
	CampaignID  string       `json:"campaign_id"`
	EventID     string       `json:"event_id"`
	RuleVersion string       `json:"rule_version"`
	Amount      int64        `json:"amount"`
	Unit        string       `json:"unit"`
	CreatedAt   time.Time    `json:"created_at"`
	Status      RewardStatus `json:"status"`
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

type RewardDecision struct {
	PublisherID string
	EventID     string
	CampaignID  string
	RuleID      string
	RuleVersion string
	Eligible    bool
	ReasonCode  string
	Amount      int64
	Unit        string
	EvaluatedAt time.Time
}

func (d RewardDecision) Validate() error {
	if strings.TrimSpace(d.PublisherID) == "" ||
		strings.TrimSpace(d.EventID) == "" ||
		strings.TrimSpace(d.CampaignID) == "" ||
		strings.TrimSpace(d.ReasonCode) == "" ||
		d.EvaluatedAt.IsZero() {
		return ErrInvalidRecord
	}
	if d.Eligible &&
		(strings.TrimSpace(d.RuleID) == "" ||
			strings.TrimSpace(d.RuleVersion) == "" ||
			d.ReasonCode != RewardReasonEligible ||
			d.Amount <= 0 ||
			strings.TrimSpace(d.Unit) == "") {
		return ErrInvalidRecord
	}
	if !d.Eligible && (d.Amount != 0 || strings.TrimSpace(d.Unit) != "") {
		return ErrInvalidRecord
	}
	return nil
}

const (
	RewardReasonEligible         = "ELIGIBLE"
	RewardReasonNoActiveRule     = "NO_ACTIVE_REWARD_RULE"
	RewardReasonActivityTooShort = "ACTIVITY_TOO_SHORT"
	RewardReasonUserLimitReached = "USER_REWARD_LIMIT_REACHED"
	RewardReasonCampaignLimitHit = "CAMPAIGN_REWARD_LIMIT_REACHED"
	RewardReasonCampaignInactive = "CAMPAIGN_INACTIVE"
)

const (
	EventEngagementAccepted = "engagement.accepted.v1"
	EventRewardCalculated   = "reward.calculated.v1"
	EventPayoutCreated      = "payout.created.v1"
)

type OutboxEvent struct {
	ID            string
	EventType     string
	AggregateID   string
	CorrelationID string
	OccurredAt    time.Time
	Engagement    EngagementEvent
	Reward        RewardLedgerEntry
	CreatedAt     time.Time
	Published     bool
}

type CallbackDeliveryStatus string

const (
	CallbackPending   CallbackDeliveryStatus = "pending"
	CallbackSending   CallbackDeliveryStatus = "sending"
	CallbackSucceeded CallbackDeliveryStatus = "succeeded"
	CallbackDead      CallbackDeliveryStatus = "dead"
)

type CallbackDelivery struct {
	ID                string
	RewardID          string
	PublisherID       string
	CallbackURL       string
	IdempotencyKey    string
	CorrelationID     string
	Traceparent       string
	Reward            RewardLedgerEntry
	EventTimestamp    time.Time
	Status            CallbackDeliveryStatus
	AttemptCount      int
	CycleAttemptCount int
	NextAttemptAt     time.Time
	LeaseUntil        time.Time
}

func (d CallbackDelivery) Validate() error {
	if strings.TrimSpace(d.ID) == "" ||
		strings.TrimSpace(d.RewardID) == "" ||
		strings.TrimSpace(d.PublisherID) == "" ||
		strings.TrimSpace(d.CallbackURL) == "" ||
		strings.TrimSpace(d.CorrelationID) == "" ||
		d.IdempotencyKey != d.RewardID ||
		d.EventTimestamp.IsZero() ||
		d.Reward.RewardID != d.RewardID ||
		d.Reward.PublisherID != d.PublisherID ||
		d.AttemptCount < 0 ||
		d.CycleAttemptCount < 0 ||
		d.CycleAttemptCount > d.AttemptCount ||
		d.Reward.Validate() != nil {
		return ErrInvalidRecord
	}
	switch d.Status {
	case CallbackPending:
		if d.NextAttemptAt.IsZero() || !d.LeaseUntil.IsZero() {
			return ErrInvalidRecord
		}
	case CallbackSending:
		if d.LeaseUntil.IsZero() {
			return ErrInvalidRecord
		}
	case CallbackSucceeded, CallbackDead:
		if !d.NextAttemptAt.IsZero() || !d.LeaseUntil.IsZero() {
			return ErrInvalidRecord
		}
	default:
		return ErrInvalidRecord
	}
	return nil
}

type CallbackAttempt struct {
	DeliveryID    string
	AttemptNumber int
	StatusCode    int
	Error         string
	AttemptedAt   time.Time
}

func (a CallbackAttempt) Validate() error {
	if strings.TrimSpace(a.DeliveryID) == "" ||
		a.AttemptNumber <= 0 ||
		a.StatusCode < 0 ||
		a.StatusCode > 599 ||
		a.AttemptedAt.IsZero() {
		return ErrInvalidRecord
	}
	return nil
}
