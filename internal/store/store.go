package store

import (
	"errors"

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
)

type Store interface {
	AddPublisher(domain.Publisher) error
	AddCampaign(domain.Campaign) error
	AddRewardRule(domain.RewardRule) error
	AcceptEngagement(domain.EngagementEvent, string) (domain.EngagementEvent, bool, error)
	CreateReward(domain.RewardLedgerEntry) (bool, error)
	PendingOutbox(int) []domain.OutboxEvent
	MarkOutboxPublished(string) error
}
