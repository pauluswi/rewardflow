package store

import (
	"errors"
	"time"

	"github.com/pauluswi/rewardflow/internal/domain"
)

var (
	ErrDuplicatePublisher        = errors.New("publisher already exists")
	ErrDuplicateCampaign         = errors.New("campaign already exists")
	ErrDuplicateRewardRule       = errors.New("reward rule already exists")
	ErrIdempotencyConflict       = errors.New("event ID was reused with different data")
	ErrDuplicateReward           = errors.New("reward already exists")
	ErrRewardConflict            = errors.New("reward business key conflicts with existing reward")
	ErrPublisherNotFound         = errors.New("publisher not found")
	ErrPublisherInactive         = errors.New("publisher is inactive")
	ErrCampaignNotFound          = errors.New("campaign not found")
	ErrPublisherCampaignMismatch = errors.New("campaign does not belong to publisher")
	ErrCampaignInactive          = errors.New("campaign is inactive")
	ErrUnsupportedEventType      = errors.New("event type is not allowed for publisher")
	ErrEventNotFound             = errors.New("engagement event not found")
	ErrRewardSourceMismatch      = errors.New("reward does not match its source event")
	ErrOutboxEventNotFound       = errors.New("outbox event not found")
	ErrActiveRuleVersionConflict = errors.New("another reward rule version is already active")
	ErrRewardRuleNotFound        = errors.New("reward rule version not found")
	ErrRewardRuleChanged         = errors.New("reward rule changed before decision was committed")
	ErrRewardAlreadyExists       = errors.New("reward already exists for event and campaign")
	ErrCallbackConfiguration     = errors.New("publisher callback is not configured")
	ErrCallbackDeliveryNotFound  = errors.New("callback delivery not found")
	ErrCallbackDeliveryNotDead   = errors.New("callback delivery is not dead-lettered")
	ErrCallbackDeliveryState     = errors.New("callback delivery is not in sending state")
)

type Store interface {
	AddPublisher(domain.Publisher) error
	Publisher(string) (domain.Publisher, bool)
	AddCampaign(domain.Campaign) error
	AddRewardRule(domain.RewardRule) error
	ActivateRewardRuleVersion(string, string, string) error
	AcceptEngagement(domain.EngagementEvent, string) (domain.EngagementEvent, bool, error)
	RewardRulesFor(string, string) []domain.RewardRule
	Decision(string, string, string) (domain.RewardDecision, bool)
	CommitRewardDecision(domain.EngagementEvent, domain.RewardDecision, *domain.RewardLedgerEntry, string) (domain.RewardDecision, bool, error)
	EnqueueCallback(domain.RewardLedgerEntry, time.Time, string) (domain.CallbackDelivery, bool, error)
	ClaimCallbackDeliveries(time.Time, time.Duration, int) ([]domain.CallbackDelivery, error)
	RecordCallbackAttempt(string, domain.CallbackAttempt, domain.CallbackDeliveryStatus, time.Time) error
	ReplayCallbackDelivery(string, time.Time) error
	CallbackAttempts(string) []domain.CallbackAttempt
	PendingCallbackCount() int
	PublisherRewards(string, ReportQuery) ([]domain.RewardLedgerEntry, int, error)
	PublisherDeliveries(string, ReportQuery) ([]DeliveryRecord, int, error)
	PublisherStatistics(string, ReportQuery) (PublisherStatistics, error)
	PublisherDailyReports(string, ReportQuery) ([]DailyReport, int, error)
	PendingOutbox(int) []domain.OutboxEvent
	MarkOutboxPublished(string) error
}
