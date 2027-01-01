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
}

type decisionKey struct {
	publisherID string
	eventID     string
	campaignID  string
}

type ruleKey struct {
	campaignID             string
	version                string
	eventType              string
	minimumDurationSeconds int64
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
	decisions   map[decisionKey]domain.RewardDecision
	callbacks   map[string]domain.CallbackDelivery
	callbackLog map[string][]domain.CallbackAttempt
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
		decisions:   make(map[decisionKey]domain.RewardDecision),
		callbacks:   make(map[string]domain.CallbackDelivery),
		callbackLog: make(map[string][]domain.CallbackAttempt),
		outbox:      make(map[string]domain.OutboxEvent),
	}
}

func (s *MemoryStore) AddPublisher(publisher domain.Publisher) error {
	publisher.ID = strings.TrimSpace(publisher.ID)
	publisher.Name = strings.TrimSpace(publisher.Name)
	publisher.CallbackURL = strings.TrimSpace(publisher.CallbackURL)
	publisher.CallbackSecret = strings.TrimSpace(publisher.CallbackSecret)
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

func (s *MemoryStore) Publisher(publisherID string) (domain.Publisher, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	publisher, exists := s.publishers[strings.TrimSpace(publisherID)]
	return publisher, exists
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
		campaignID:             rule.CampaignID,
		version:                rule.Version,
		eventType:              rule.EventType,
		minimumDurationSeconds: rule.MinimumDurationSeconds,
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
	if rule.Enabled && s.hasConflictingActiveRuleVersion(key.campaignID, key.eventType, key.version) {
		return ErrActiveRuleVersionConflict
	}
	s.rewardRules[rule.ID] = rule
	s.ruleKeys[key] = rule.ID
	return nil
}

func (s *MemoryStore) ActivateRewardRuleVersion(campaignID, eventType, version string) error {
	campaignID = strings.TrimSpace(campaignID)
	eventType = strings.TrimSpace(eventType)
	version = strings.TrimSpace(version)
	if campaignID == "" || eventType == "" || version == "" {
		return domain.ErrInvalidRecord
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.campaigns[campaignID]; !exists {
		return ErrCampaignNotFound
	}
	found := false
	for _, rule := range s.rewardRules {
		if rule.CampaignID == campaignID && rule.EventType == eventType && rule.Version == version {
			found = true
			break
		}
	}
	if !found {
		return ErrRewardRuleNotFound
	}
	for id, rule := range s.rewardRules {
		if rule.CampaignID == campaignID && rule.EventType == eventType {
			rule.Enabled = rule.Version == version
			s.rewardRules[id] = rule
		}
	}
	return nil
}

func (s *MemoryStore) RewardRulesFor(campaignID, eventType string) []domain.RewardRule {
	s.mu.RLock()
	defer s.mu.RUnlock()
	rules := make([]domain.RewardRule, 0)
	for _, rule := range s.rewardRules {
		if rule.Enabled && rule.CampaignID == campaignID && rule.EventType == eventType {
			rules = append(rules, rule)
		}
	}
	sort.Slice(rules, func(i, j int) bool {
		if rules[i].MinimumDurationSeconds == rules[j].MinimumDurationSeconds {
			return rules[i].ID < rules[j].ID
		}
		return rules[i].MinimumDurationSeconds > rules[j].MinimumDurationSeconds
	})
	return rules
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
	outboxID := outboxEventID(event.PublisherID, event.EventID, domain.EventEngagementAccepted)
	s.outbox[outboxID] = domain.OutboxEvent{
		ID:            outboxID,
		EventType:     domain.EventEngagementAccepted,
		AggregateID:   event.EventID,
		CorrelationID: correlationID,
		OccurredAt:    event.OccurredAt,
		Engagement:    event,
		CreatedAt:     time.Now().UTC(),
	}
	return event, true, nil
}

func (s *MemoryStore) CommitRewardDecision(
	event domain.EngagementEvent,
	decision domain.RewardDecision,
	reward *domain.RewardLedgerEntry,
	correlationID string,
) (domain.RewardDecision, bool, error) {
	event.PublisherID = strings.TrimSpace(event.PublisherID)
	event.EventID = strings.TrimSpace(event.EventID)
	event.CampaignID = strings.TrimSpace(event.CampaignID)
	decision.PublisherID = strings.TrimSpace(decision.PublisherID)
	decision.EventID = strings.TrimSpace(decision.EventID)
	decision.CampaignID = strings.TrimSpace(decision.CampaignID)
	decision.RuleID = strings.TrimSpace(decision.RuleID)
	decision.RuleVersion = strings.TrimSpace(decision.RuleVersion)
	decision.ReasonCode = strings.TrimSpace(decision.ReasonCode)
	decision.Unit = strings.TrimSpace(decision.Unit)
	if err := decision.Validate(); err != nil {
		return domain.RewardDecision{}, false, err
	}
	if strings.TrimSpace(correlationID) == "" ||
		decision.PublisherID != event.PublisherID ||
		decision.EventID != event.EventID ||
		decision.CampaignID != event.CampaignID {
		return domain.RewardDecision{}, false, domain.ErrInvalidRecord
	}
	var rewardEntry domain.RewardLedgerEntry
	if decision.Eligible {
		if reward == nil {
			return domain.RewardDecision{}, false, domain.ErrInvalidRecord
		}
		rewardEntry = *reward
		rewardEntry.RewardID = strings.TrimSpace(rewardEntry.RewardID)
		rewardEntry.PublisherID = strings.TrimSpace(rewardEntry.PublisherID)
		rewardEntry.UserID = strings.TrimSpace(rewardEntry.UserID)
		rewardEntry.CampaignID = strings.TrimSpace(rewardEntry.CampaignID)
		rewardEntry.EventID = strings.TrimSpace(rewardEntry.EventID)
		rewardEntry.RuleVersion = strings.TrimSpace(rewardEntry.RuleVersion)
		rewardEntry.Unit = strings.TrimSpace(rewardEntry.Unit)
		if err := rewardEntry.Validate(); err != nil {
			return domain.RewardDecision{}, false, err
		}
		if rewardEntry.PublisherID != event.PublisherID ||
			rewardEntry.EventID != event.EventID ||
			rewardEntry.CampaignID != event.CampaignID ||
			rewardEntry.UserID != event.UserID ||
			rewardEntry.RuleVersion != decision.RuleVersion ||
			rewardEntry.Amount != decision.Amount ||
			rewardEntry.Unit != decision.Unit {
			return domain.RewardDecision{}, false, ErrRewardSourceMismatch
		}
	} else if reward != nil {
		return domain.RewardDecision{}, false, domain.ErrInvalidRecord
	}

	sourceKey := eventKey{publisherID: event.PublisherID, eventID: event.EventID}
	dKey := decisionKey{publisherID: event.PublisherID, eventID: event.EventID, campaignID: event.CampaignID}
	rKey := rewardKey{publisherID: event.PublisherID, eventID: event.EventID, campaignID: event.CampaignID}

	s.mu.Lock()
	defer s.mu.Unlock()
	if existing, exists := s.decisions[dKey]; exists {
		return existing, false, nil
	}
	accepted, exists := s.engagements[sourceKey]
	if !exists {
		return domain.RewardDecision{}, false, ErrEventNotFound
	}
	if !sameEngagement(accepted, event) {
		return domain.RewardDecision{}, false, ErrRewardSourceMismatch
	}
	campaign, exists := s.campaigns[event.CampaignID]
	if !exists || campaign.PublisherID != event.PublisherID {
		return domain.RewardDecision{}, false, ErrRewardSourceMismatch
	}

	if !s.isCurrentDecision(event, decision) {
		return domain.RewardDecision{}, false, ErrRewardRuleChanged
	}
	if campaign.Status != domain.CampaignActive {
		decision = makeIneligible(decision, domain.RewardReasonCampaignInactive)
	}
	if decision.Eligible {
		if campaign.MaxRewardsPerUser > 0 &&
			s.rewardCount(event.CampaignID, event.PublisherID, event.UserID) >= campaign.MaxRewardsPerUser {
			decision = makeIneligible(decision, domain.RewardReasonUserLimitReached)
		} else if campaign.MaxRewardsTotal > 0 &&
			s.rewardCount(event.CampaignID, event.PublisherID, "") >= campaign.MaxRewardsTotal {
			decision = makeIneligible(decision, domain.RewardReasonCampaignLimitHit)
		}
	}
	if err := decision.Validate(); err != nil {
		return domain.RewardDecision{}, false, err
	}
	if decision.Eligible {
		if _, exists := s.rewards[rKey]; exists {
			return domain.RewardDecision{}, false, ErrRewardAlreadyExists
		}
		if _, exists := s.rewardIDs[rewardEntry.RewardID]; exists {
			return domain.RewardDecision{}, false, ErrDuplicateReward
		}
		s.rewards[rKey] = rewardEntry
		s.rewardIDs[rewardEntry.RewardID] = rKey
		outboxID := outboxEventID(event.PublisherID, event.EventID, domain.EventPayoutCreated)
		s.outbox[outboxID] = domain.OutboxEvent{
			ID:            outboxID,
			EventType:     domain.EventPayoutCreated,
			AggregateID:   rewardEntry.RewardID,
			CorrelationID: correlationID,
			OccurredAt:    rewardEntry.CreatedAt,
			Engagement:    event,
			Reward:        rewardEntry,
			CreatedAt:     rewardEntry.CreatedAt,
		}
	}
	s.decisions[dKey] = decision
	return decision, decision.Eligible, nil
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
	}]
	return reward, exists && reward.RuleVersion == strings.TrimSpace(ruleVersion)
}

func (s *MemoryStore) Decision(publisherID, eventID, campaignID string) (domain.RewardDecision, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	decision, exists := s.decisions[decisionKey{
		publisherID: strings.TrimSpace(publisherID),
		eventID:     strings.TrimSpace(eventID),
		campaignID:  strings.TrimSpace(campaignID),
	}]
	return decision, exists
}

func (s *MemoryStore) EnqueueCallback(
	reward domain.RewardLedgerEntry,
	eventTimestamp time.Time,
	correlationID string,
) (domain.CallbackDelivery, bool, error) {
	if err := reward.Validate(); err != nil {
		return domain.CallbackDelivery{}, false, err
	}
	if eventTimestamp.IsZero() || strings.TrimSpace(correlationID) == "" {
		return domain.CallbackDelivery{}, false, domain.ErrInvalidRecord
	}
	key := rewardKey{publisherID: reward.PublisherID, eventID: reward.EventID, campaignID: reward.CampaignID}

	s.mu.Lock()
	defer s.mu.Unlock()
	storedReward, exists := s.rewards[key]
	if !exists || storedReward != reward {
		return domain.CallbackDelivery{}, false, ErrRewardSourceMismatch
	}
	event, exists := s.engagements[eventKey{publisherID: reward.PublisherID, eventID: reward.EventID}]
	if !exists {
		return domain.CallbackDelivery{}, false, ErrEventNotFound
	}
	if event.CampaignID != reward.CampaignID || !event.OccurredAt.Equal(eventTimestamp) {
		return domain.CallbackDelivery{}, false, ErrRewardSourceMismatch
	}
	publisher, exists := s.publishers[reward.PublisherID]
	if !exists {
		return domain.CallbackDelivery{}, false, ErrPublisherNotFound
	}
	if publisher.CallbackURL == "" || publisher.CallbackSecret == "" {
		return domain.CallbackDelivery{}, false, ErrCallbackConfiguration
	}
	if existing, exists := s.callbacks[reward.RewardID]; exists {
		return existing, false, nil
	}
	delivery := domain.CallbackDelivery{
		ID:             reward.RewardID,
		RewardID:       reward.RewardID,
		PublisherID:    reward.PublisherID,
		CallbackURL:    publisher.CallbackURL,
		IdempotencyKey: reward.RewardID,
		CorrelationID:  correlationID,
		Traceparent:    event.Traceparent,
		Reward:         reward,
		EventTimestamp: eventTimestamp,
		Status:         domain.CallbackPending,
		NextAttemptAt:  time.Now().UTC(),
	}
	if err := delivery.Validate(); err != nil {
		return domain.CallbackDelivery{}, false, err
	}
	s.callbacks[delivery.ID] = delivery
	return delivery, true, nil
}

func (s *MemoryStore) ClaimCallbackDeliveries(now time.Time, leaseDuration time.Duration, limit int) ([]domain.CallbackDelivery, error) {
	if now.IsZero() || leaseDuration <= 0 || limit <= 0 {
		return nil, domain.ErrInvalidRecord
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	candidates := make([]domain.CallbackDelivery, 0)
	for _, delivery := range s.callbacks {
		due := delivery.Status == domain.CallbackPending && !delivery.NextAttemptAt.After(now)
		leaseExpired := delivery.Status == domain.CallbackSending && !delivery.LeaseUntil.After(now)
		if !due && !leaseExpired {
			continue
		}
		candidates = append(candidates, delivery)
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].NextAttemptAt.Equal(candidates[j].NextAttemptAt) {
			return candidates[i].ID < candidates[j].ID
		}
		return candidates[i].NextAttemptAt.Before(candidates[j].NextAttemptAt)
	})
	if len(candidates) > limit {
		candidates = candidates[:limit]
	}
	deliveries := make([]domain.CallbackDelivery, 0, len(candidates))
	for _, delivery := range candidates {
		delivery.Status = domain.CallbackSending
		delivery.LeaseUntil = now.Add(leaseDuration)
		s.callbacks[delivery.ID] = delivery
		deliveries = append(deliveries, delivery)
	}
	return deliveries, nil
}

func (s *MemoryStore) RecordCallbackAttempt(
	deliveryID string,
	attempt domain.CallbackAttempt,
	nextStatus domain.CallbackDeliveryStatus,
	nextAttemptAt time.Time,
) error {
	deliveryID = strings.TrimSpace(deliveryID)
	if attempt.AttemptedAt.IsZero() ||
		attempt.Error != strings.TrimSpace(attempt.Error) {
		return domain.ErrInvalidRecord
	}
	if err := attempt.Validate(); err != nil {
		return err
	}
	if nextStatus != domain.CallbackPending &&
		nextStatus != domain.CallbackSucceeded &&
		nextStatus != domain.CallbackDead {
		return domain.ErrInvalidRecord
	}
	if (nextStatus == domain.CallbackPending) != !nextAttemptAt.IsZero() {
		return domain.ErrInvalidRecord
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	delivery, exists := s.callbacks[deliveryID]
	if !exists {
		return ErrCallbackDeliveryNotFound
	}
	if delivery.Status != domain.CallbackSending {
		return ErrCallbackDeliveryState
	}
	if attempt.DeliveryID != deliveryID || attempt.AttemptNumber != delivery.AttemptCount+1 {
		return domain.ErrInvalidRecord
	}
	delivery.AttemptCount++
	delivery.CycleAttemptCount++
	delivery.Status = nextStatus
	delivery.NextAttemptAt = nextAttemptAt
	delivery.LeaseUntil = time.Time{}
	if err := delivery.Validate(); err != nil {
		return err
	}
	s.callbacks[deliveryID] = delivery
	s.callbackLog[deliveryID] = append(s.callbackLog[deliveryID], attempt)
	return nil
}

func (s *MemoryStore) ReplayCallbackDelivery(deliveryID string, now time.Time) error {
	deliveryID = strings.TrimSpace(deliveryID)
	if deliveryID == "" || now.IsZero() {
		return domain.ErrInvalidRecord
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delivery, exists := s.callbacks[deliveryID]
	if !exists {
		return ErrCallbackDeliveryNotFound
	}
	if delivery.Status != domain.CallbackDead {
		return ErrCallbackDeliveryNotDead
	}
	delivery.Status = domain.CallbackPending
	delivery.CycleAttemptCount = 0
	delivery.NextAttemptAt = now
	delivery.LeaseUntil = time.Time{}
	s.callbacks[deliveryID] = delivery
	return nil
}

func (s *MemoryStore) CallbackDelivery(deliveryID string) (domain.CallbackDelivery, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	delivery, exists := s.callbacks[strings.TrimSpace(deliveryID)]
	return delivery, exists
}

func (s *MemoryStore) CallbackAttempts(deliveryID string) []domain.CallbackAttempt {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]domain.CallbackAttempt(nil), s.callbackLog[strings.TrimSpace(deliveryID)]...)
}

func (s *MemoryStore) PendingCallbackCount() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	count := 0
	for _, delivery := range s.callbacks {
		if delivery.Status == domain.CallbackPending || delivery.Status == domain.CallbackSending {
			count++
		}
	}
	return count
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

func outboxEventID(publisherID, eventID, eventType string) string {
	return fmt.Sprintf("%d:%s:%d:%s:%d:%s", len(publisherID), publisherID, len(eventID), eventID, len(eventType), eventType)
}

func (s *MemoryStore) hasConflictingActiveRuleVersion(campaignID, eventType, version string) bool {
	for _, existing := range s.rewardRules {
		if existing.Enabled &&
			existing.CampaignID == campaignID &&
			existing.EventType == eventType &&
			existing.Version != version {
			return true
		}
	}
	return false
}

func (s *MemoryStore) isCurrentDecision(event domain.EngagementEvent, decision domain.RewardDecision) bool {
	var best *domain.RewardRule
	hasActiveRule := false
	for _, rule := range s.rewardRules {
		if !rule.Enabled ||
			rule.CampaignID != event.CampaignID ||
			rule.EventType != event.EventType {
			continue
		}
		hasActiveRule = true
		if rule.Version != decision.RuleVersion {
			return false
		}
		if rule.MinimumDurationSeconds > event.DurationSeconds {
			continue
		}
		if best == nil || rule.MinimumDurationSeconds > best.MinimumDurationSeconds {
			candidate := rule
			best = &candidate
		}
	}
	if !hasActiveRule {
		return decision.ReasonCode == domain.RewardReasonNoActiveRule && !decision.Eligible
	}
	if best == nil {
		return decision.ReasonCode == domain.RewardReasonActivityTooShort && !decision.Eligible
	}
	return decision.Eligible &&
		decision.ReasonCode == domain.RewardReasonEligible &&
		best.ID == decision.RuleID &&
		best.RewardAmount == decision.Amount &&
		best.RewardUnit == decision.Unit
}

func (s *MemoryStore) rewardCount(campaignID, publisherID, userID string) int {
	count := 0
	for key, reward := range s.rewards {
		if key.campaignID == campaignID &&
			key.publisherID == publisherID &&
			(userID == "" || reward.UserID == userID) {
			count++
		}
	}
	return count
}

func makeIneligible(decision domain.RewardDecision, reason string) domain.RewardDecision {
	decision.Eligible = false
	decision.ReasonCode = reason
	decision.Amount = 0
	decision.Unit = ""
	return decision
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
