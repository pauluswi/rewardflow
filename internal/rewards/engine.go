package rewards

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/pauluswi/rewardflow/internal/domain"
)

var ErrInvalidEngine = errors.New("reward engine store must be configured")

type Store interface {
	RewardRulesFor(string, string) []domain.RewardRule
	Decision(string, string, string) (domain.RewardDecision, bool)
	CommitRewardDecision(domain.EngagementEvent, domain.RewardDecision, *domain.RewardLedgerEntry, string) (domain.RewardDecision, bool, error)
}

type Engine struct {
	store Store
	clock func() time.Time
}

func NewEngine(state Store) (*Engine, error) {
	if state == nil {
		return nil, ErrInvalidEngine
	}
	return &Engine{store: state, clock: func() time.Time { return time.Now().UTC() }}, nil
}

func (e *Engine) Process(ctx context.Context, outbox domain.OutboxEvent) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	switch outbox.EventType {
	case domain.EventEngagementAccepted:
		return e.processEngagement(outbox)
	case domain.EventPayoutCreated:
		return nil
	default:
		return fmt.Errorf("unsupported reward input event type %q", outbox.EventType)
	}
}

func (e *Engine) processEngagement(outbox domain.OutboxEvent) error {
	event := outbox.Engagement
	if err := event.Validate(); err != nil {
		return fmt.Errorf("validate engagement for reward processing: %w", err)
	}
	if _, exists := e.store.Decision(event.PublisherID, event.EventID, event.CampaignID); exists {
		return nil
	}

	rules := e.store.RewardRulesFor(event.CampaignID, event.EventType)
	decision := domain.RewardDecision{
		PublisherID: event.PublisherID,
		EventID:     event.EventID,
		CampaignID:  event.CampaignID,
		EvaluatedAt: e.clock(),
	}
	if len(rules) == 0 {
		decision.ReasonCode = domain.RewardReasonNoActiveRule
		_, _, err := e.store.CommitRewardDecision(event, decision, nil, outbox.CorrelationID)
		return err
	}

	decision.RuleVersion = rules[0].Version
	selected := qualifyingRule(rules, event.DurationSeconds)
	if selected == nil {
		decision.ReasonCode = domain.RewardReasonActivityTooShort
		_, _, err := e.store.CommitRewardDecision(event, decision, nil, outbox.CorrelationID)
		return err
	}

	decision.RuleID = selected.ID
	decision.Eligible = true
	decision.ReasonCode = domain.RewardReasonEligible
	decision.Amount = selected.RewardAmount
	decision.Unit = selected.RewardUnit
	reward := domain.RewardLedgerEntry{
		RewardID:    rewardID(event),
		PublisherID: event.PublisherID,
		UserID:      event.UserID,
		CampaignID:  event.CampaignID,
		EventID:     event.EventID,
		RuleVersion: selected.Version,
		Amount:      selected.RewardAmount,
		Unit:        selected.RewardUnit,
		CreatedAt:   decision.EvaluatedAt,
		Status:      domain.RewardPosted,
	}
	_, _, err := e.store.CommitRewardDecision(event, decision, &reward, outbox.CorrelationID)
	return err
}

func qualifyingRule(rules []domain.RewardRule, durationSeconds int64) *domain.RewardRule {
	for i := range rules {
		if rules[i].MinimumDurationSeconds <= durationSeconds {
			return &rules[i]
		}
	}
	return nil
}

func rewardID(event domain.EngagementEvent) string {
	return fmt.Sprintf(
		"reward:%d:%s:%d:%s:%d:%s",
		len(event.PublisherID), event.PublisherID,
		len(event.EventID), event.EventID,
		len(event.CampaignID), event.CampaignID,
	)
}

var _ interface {
	Process(context.Context, domain.OutboxEvent) error
} = (*Engine)(nil)
