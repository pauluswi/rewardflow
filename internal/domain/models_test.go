package domain

import (
	"errors"
	"testing"
	"time"
)

func TestEngagementEventValidation(t *testing.T) {
	valid := EngagementEvent{
		PublisherID:     "publisher-1",
		EventID:         "event-1",
		UserID:          "user-1",
		CampaignID:      "campaign-1",
		EventType:       "GAME_SESSION_COMPLETED",
		DurationSeconds: 0,
		OccurredAt:      time.Date(2026, 12, 31, 8, 0, 0, 0, time.UTC),
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}

	invalid := valid
	invalid.DurationSeconds = -1
	if err := invalid.Validate(); !errors.Is(err, ErrInvalidRecord) {
		t.Fatalf("Validate() error = %v, want %v", err, ErrInvalidRecord)
	}
}

func TestRewardRuleValidation(t *testing.T) {
	valid := RewardRule{
		ID:                     "rule-1",
		CampaignID:             "campaign-1",
		Version:                "v1",
		EventType:              "GAME_SESSION_COMPLETED",
		MinimumDurationSeconds: 300,
		RewardAmount:           50,
		RewardUnit:             "points",
		Enabled:                true,
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}

	invalid := valid
	invalid.RewardAmount = 0
	if err := invalid.Validate(); !errors.Is(err, ErrInvalidRecord) {
		t.Fatalf("Validate() error = %v, want %v", err, ErrInvalidRecord)
	}
}
