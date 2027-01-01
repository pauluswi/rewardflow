package partner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/pauluswi/rewardflow/internal/observability"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

var (
	ErrInvalidPayout       = errors.New("payout data is invalid")
	ErrInvalidPartnerReply = errors.New("partner returned an invalid payout response")
)

const defaultPartnerTimeout = 5 * time.Second

type Payout struct {
	RewardID      string `json:"reward_id"`
	PublisherID   string `json:"publisher_id"`
	UserID        string `json:"user_id"`
	Amount        int64  `json:"amount"`
	Unit          string `json:"unit"`
	CorrelationID string `json:"correlation_id"`
}

func (p Payout) Validate() error {
	if strings.TrimSpace(p.RewardID) == "" ||
		strings.TrimSpace(p.PublisherID) == "" ||
		strings.TrimSpace(p.UserID) == "" ||
		p.Amount <= 0 ||
		strings.TrimSpace(p.Unit) == "" ||
		strings.TrimSpace(p.CorrelationID) == "" {
		return ErrInvalidPayout
	}
	return nil
}

type Result struct {
	Reference string `json:"reference"`
	Status    string `json:"status"`
}

type Adapter interface {
	Name() string
	Pay(context.Context, Payout) (Result, error)
}

type payoutResponse struct {
	Reference string `json:"reference"`
	Status    string `json:"status"`
}

func postPayout(
	ctx context.Context,
	client *http.Client,
	endpoint string,
	protocol string,
	authorization string,
	payout Payout,
	metrics *observability.Metrics,
) (Result, error) {
	if err := payout.Validate(); err != nil {
		return Result{}, err
	}
	ctx, span := otel.Tracer("rewardflow/partner").Start(
		ctx,
		"partner.payout",
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(
			attribute.String("partner.protocol", protocol),
			attribute.String("reward.id", payout.RewardID),
			attribute.String("publisher.id", payout.PublisherID),
			attribute.String("rewardflow.correlation_id", payout.CorrelationID),
		),
	)
	defer span.End()
	startedAt := time.Now()
	body, err := json.Marshal(payout)
	if err != nil {
		span.SetStatus(codes.Error, "payout encoding failed")
		return Result{}, fmt.Errorf("encode partner payout: %w", err)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		span.SetStatus(codes.Error, "invalid payout endpoint")
		return Result{}, fmt.Errorf("create partner payout request: %w", err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Idempotency-Key", payout.RewardID)
	request.Header.Set("X-Correlation-ID", payout.CorrelationID)
	if authorization != "" {
		request.Header.Set("Authorization", authorization)
	}
	otel.GetTextMapPropagator().Inject(ctx, propagation.HeaderCarrier(request.Header))
	response, err := client.Do(request)
	if err != nil {
		span.SetStatus(codes.Error, "partner payout request failed")
		if metrics != nil {
			metrics.ObservePartnerRequest(protocol, 0, time.Since(startedAt))
		}
		return Result{}, fmt.Errorf("send %s partner payout: %w", protocol, err)
	}
	defer response.Body.Close()
	span.SetAttributes(attribute.Int("http.response.status_code", response.StatusCode))
	if metrics != nil {
		metrics.ObservePartnerRequest(protocol, response.StatusCode, time.Since(startedAt))
	}
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		span.SetStatus(codes.Error, http.StatusText(response.StatusCode))
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 64<<10))
		return Result{}, fmt.Errorf("%s partner returned HTTP %d", protocol, response.StatusCode)
	}
	var decoded payoutResponse
	decoder := json.NewDecoder(io.LimitReader(response.Body, 64<<10))
	if err := decoder.Decode(&decoded); err != nil ||
		strings.TrimSpace(decoded.Reference) == "" ||
		strings.TrimSpace(decoded.Status) == "" {
		span.SetStatus(codes.Error, "invalid partner response")
		return Result{}, ErrInvalidPartnerReply
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		span.SetStatus(codes.Error, "invalid partner response")
		return Result{}, ErrInvalidPartnerReply
	}
	return Result{Reference: decoded.Reference, Status: decoded.Status}, nil
}

func newHTTPClient() *http.Client {
	return &http.Client{
		Timeout:       defaultPartnerTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}
