package store

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/pauluswi/rewardflow/internal/domain"
)

type eventKey struct {
	publisherID string
	eventID     string
}

type rewardKey struct {
	publisherID string
	eventID     string
	campaignID  string
	ruleVersion string
}

type ruleKey struct {
	campaignID string
	version    string
	eventType  string
}

type MemoryStore struct {
	mu sync.RWMutex

	publishers  map[string]domain.Publisher
	campaigns   map[string]domain.Campaign
	rewardRules map[string]domain.RewardRule
	ruleKeys    map[ruleKey]string
	engagements map[eventKey]domain.EngagementEvent
	rewards     map[rewardKey]domain.RewardLedgerEntry
	rewardIDs   map[string]rewardKey
	outbox      map[string]domain.OutboxEvent
}

var _ Store = (*MemoryStore)(nil)

func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		publishers:  make(map[string]domain.Publisher),
		campaigns:   make(map[string]domain.Campaign),
		rewardRules: make(map[string]domain.RewardRule),
		ruleKeys:    make(map[ruleKey]string),
		engagements: make(map[eventKey]domain.EngagementEvent),
		rewards:     make(map[rewardKey]domain.RewardLedgerEntry),
		rewardIDs:   make(map[string]rewardKey),
		outbox:      make(map[string]domain.OutboxEvent),
	}
}

func (s *MemoryStore) AddPublisher(publisher domain.Publisher) error {
	publisher.ID = strings.TrimSpace(publisher.ID)
	publisher.Name = strings.TrimSpace(publisher.Name)
	publisher.AllowedEventTypes = normalizeEventTypes(publisher.AllowedEventTypes)
	if err := publisher.Validate(); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.publishers[publisher.ID]; exists {
		return ErrDuplicatePublisher
	}
	s.publishers[publisher.ID] = publisher
	return nil
}

func (s *MemoryStore) AddCampaign(campaign domain.Campaign) error {
	campaign.ID = strings.TrimSpace(campaign.ID)
	campaign.PublisherID = strings.TrimSpace(campaign.PublisherID)
	campaign.Name = strings.TrimSpace(campaign.Name)
	if err := campaign.Validate(); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.publishers[campaign.PublisherID]; !exists {
		return ErrPublisherNotFound
	}
	if _, exists := s.campaigns[campaign.ID]; exists {
		return ErrDuplicateCampaign
	}
	s.campaigns[campaign.ID] = campaign
	return nil
}

func (s *MemoryStore) AddRewardRule(rule domain.RewardRule) error {
	rule.ID = strings.TrimSpace(rule.ID)
	rule.CampaignID = strings.TrimSpace(rule.CampaignID)
	rule.Version = strings.TrimSpace(rule.Version)
	rule.EventType = strings.TrimSpace(rule.EventType)
	rule.RewardUnit = strings.TrimSpace(rule.RewardUnit)
	if err := rule.Validate(); err != nil {
		return err
	}
	key := ruleKey{
		campaignID: rule.CampaignID,
		version:    rule.Version,
		eventType:  rule.EventType,
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.campaigns[key.campaignID]; !exists {
		return ErrCampaignNotFound
	}
	if _, exists := s.rewardRules[rule.ID]; exists {
		return ErrDuplicateRewardRule
	}
	if _, exists := s.ruleKeys[key]; exists {
		return ErrDuplicateRewardRule
	}
	s.rewardRules[rule.ID] = rule
	s.ruleKeys[key] = rule.ID
	return nil
}

func (s *MemoryStore) AcceptEngagement(event domain.EngagementEvent, correlationID string) (domain.EngagementEvent, bool, error) {
	event.PublisherID = strings.TrimSpace(event.PublisherID)
	event.EventID = strings.TrimSpace(event.EventID)
	event.UserID = strings.TrimSpace(event.UserID)
	event.CampaignID = strings.TrimSpace(event.CampaignID)
	event.EventType = strings.TrimSpace(event.EventType)
	if err := event.Validate(); err != nil {
		return domain.EngagementEvent{}, false, err
	}
	if strings.TrimSpace(correlationID) == "" {
		return domain.EngagementEvent{}, false, domain.ErrInvalidRecord
	}
	key := eventKey{
		publisherID: event.PublisherID,
		eventID:     event.EventID,
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if existing, exists := s.engagements[key]; exists {
		if !sameEngagement(existing, event) {
			return domain.EngagementEvent{}, false, ErrIdempotencyConflict
		}
		return existing, false, nil
	}

	publisher, exists := s.publishers[event.PublisherID]
	if !exists {
		return domain.EngagementEvent{}, false, ErrPublisherNotFound
	}
	if publisher.Status != domain.PublisherActive {
		return domain.EngagementEvent{}, false, ErrPublisherInactive
	}
	if !containsEventType(publisher.AllowedEventTypes, event.EventType) {
		return domain.EngagementEvent{}, false, ErrUnsupportedEventType
	}
	campaign, exists := s.campaigns[event.CampaignID]
	if !exists {
		return domain.EngagementEvent{}, false, ErrCampaignNotFound
	}
	if campaign.PublisherID != event.PublisherID {
		return domain.EngagementEvent{}, false, ErrPublisherCampaignMismatch
	}
	if campaign.Status != domain.CampaignActive {
		return domain.EngagementEvent{}, false, ErrCampaignInactive
	}
	s.engagements[key] = event
	outboxID := outboxEventID(event.PublisherID, event.EventID)
	s.outbox[outboxID] = domain.OutboxEvent{
		ID:            outboxID,
		EventType:     "engagement.accepted.v1",
		AggregateID:   event.EventID,
		CorrelationID: correlationID,
		OccurredAt:    event.OccurredAt,
		Engagement:    event,
		CreatedAt:     time.Now().UTC(),
	}
	return event, true, nil
}

func (s *MemoryStore) CreateReward(reward domain.RewardLedgerEntry) (bool, error) {
	reward.RewardID = strings.TrimSpace(reward.RewardID)
	reward.PublisherID = strings.TrimSpace(reward.PublisherID)
	reward.UserID = strings.TrimSpace(reward.UserID)
	reward.CampaignID = strings.TrimSpace(reward.CampaignID)
	reward.EventID = strings.TrimSpace(reward.EventID)
	reward.RuleVersion = strings.TrimSpace(reward.RuleVersion)
	reward.Unit = strings.TrimSpace(reward.Unit)
	if err := reward.Validate(); err != nil {
		return false, err
	}
	key := rewardKey{
		publisherID: reward.PublisherID,
		eventID:     reward.EventID,
		campaignID:  reward.CampaignID,
		ruleVersion: reward.RuleVersion,
	}
	sourceEventKey := eventKey{publisherID: key.publisherID, eventID: key.eventID}

	s.mu.Lock()
	defer s.mu.Unlock()
	event, exists := s.engagements[sourceEventKey]
	if !exists {
		return false, ErrEventNotFound
	}
	if event.CampaignID != key.campaignID || event.UserID != reward.UserID {
		return false, ErrRewardSourceMismatch
	}
	if existing, exists := s.rewards[key]; exists {
		if existing.Amount != reward.Amount || existing.Unit != reward.Unit {
			return false, ErrRewardConflict
		}
		return false, nil
	}
	if _, exists := s.rewardIDs[reward.RewardID]; exists {
		return false, ErrDuplicateReward
	}
	s.rewards[key] = reward
	s.rewardIDs[reward.RewardID] = key
	return true, nil
}

func (s *MemoryStore) Engagement(publisherID, eventID string) (domain.EngagementEvent, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	event, exists := s.engagements[eventKey{
		publisherID: strings.TrimSpace(publisherID),
		eventID:     strings.TrimSpace(eventID),
	}]
	return event, exists
}

func (s *MemoryStore) Reward(publisherID, eventID, campaignID, ruleVersion string) (domain.RewardLedgerEntry, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	reward, exists := s.rewards[rewardKey{
		publisherID: strings.TrimSpace(publisherID),
		eventID:     strings.TrimSpace(eventID),
		campaignID:  strings.TrimSpace(campaignID),
		ruleVersion: strings.TrimSpace(ruleVersion),
	}]
	return reward, exists
}

func (s *MemoryStore) PendingOutbox(limit int) []domain.OutboxEvent {
	if limit <= 0 {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	events := make([]domain.OutboxEvent, 0, len(s.outbox))
	for _, event := range s.outbox {
		if !event.Published {
			events = append(events, event)
		}
	}
	sort.Slice(events, func(i, j int) bool {
		if events[i].CreatedAt.Equal(events[j].CreatedAt) {
			return events[i].ID < events[j].ID
		}
		return events[i].CreatedAt.Before(events[j].CreatedAt)
	})
	if len(events) > limit {
		events = events[:limit]
	}
	return events
}

func (s *MemoryStore) MarkOutboxPublished(eventID string) error {
	eventID = strings.TrimSpace(eventID)
	s.mu.Lock()
	defer s.mu.Unlock()
	event, exists := s.outbox[eventID]
	if !exists {
		return ErrOutboxEventNotFound
	}
	event.Published = true
	s.outbox[eventID] = event
	return nil
}

func outboxEventID(publisherID, eventID string) string {
	return fmt.Sprintf("%d:%s:%d:%s", len(publisherID), publisherID, len(eventID), eventID)
}

func sameEngagement(left, right domain.EngagementEvent) bool {
	return left.PublisherID == right.PublisherID &&
		left.EventID == right.EventID &&
		left.UserID == right.UserID &&
		left.CampaignID == right.CampaignID &&
		left.EventType == right.EventType &&
		left.DurationSeconds == right.DurationSeconds &&
		left.OccurredAt.Equal(right.OccurredAt)
}

func normalizeEventTypes(eventTypes []string) []string {
	normalized := make([]string, 0, len(eventTypes))
	for _, eventType := range eventTypes {
		normalized = append(normalized, strings.TrimSpace(eventType))
	}
	return normalized
}

func containsEventType(eventTypes []string, value string) bool {
	for _, eventType := range eventTypes {
		if eventType == value {
			return true
		}
	}
	return false
}
