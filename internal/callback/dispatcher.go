package callback

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pauluswi/rewardflow/internal/domain"
	"github.com/pauluswi/rewardflow/internal/observability"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

var (
	ErrInvalidDispatcher      = errors.New("callback dispatcher store and retry settings must be valid")
	ErrInvalidCallbackRequest = errors.New("callback payload or request is invalid")
)

const maxDispatcherConcurrency = 1000

type Store interface {
	Publisher(string) (domain.Publisher, bool)
	ClaimCallbackDeliveries(time.Time, time.Duration, int) ([]domain.CallbackDelivery, error)
	RecordCallbackAttempt(string, domain.CallbackAttempt, domain.CallbackDeliveryStatus, time.Time) error
	ReplayCallbackDelivery(string, time.Time) error
}

type Config struct {
	ConnectTimeout time.Duration
	PollInterval   time.Duration
	RequestTimeout time.Duration
	InitialBackoff time.Duration
	MaxBackoff     time.Duration
	MaxAttempts    int
	BatchSize      int
	Concurrency    int
	Metrics        *observability.Metrics
}

type Dispatcher struct {
	store  Store
	logger *slog.Logger
	client *http.Client
	config Config
	now    func() time.Time
}

func NewDispatcher(state Store, logger *slog.Logger, config Config) (*Dispatcher, error) {
	if state == nil || logger == nil ||
		config.ConnectTimeout <= 0 ||
		config.PollInterval <= 0 ||
		config.RequestTimeout <= 0 ||
		config.InitialBackoff <= 0 ||
		config.MaxBackoff < config.InitialBackoff ||
		config.MaxAttempts <= 0 ||
		config.BatchSize <= 0 ||
		config.Concurrency < 0 ||
		config.Concurrency > maxDispatcherConcurrency {
		return nil, ErrInvalidDispatcher
	}
	if config.Concurrency == 0 {
		config.Concurrency = 1
	}
	transport := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   config.ConnectTimeout,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		TLSHandshakeTimeout:   config.ConnectTimeout,
		ResponseHeaderTimeout: config.RequestTimeout,
	}
	return &Dispatcher{
		store:  state,
		logger: logger,
		client: &http.Client{
			Transport:     transport,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		config: config,
		now:    func() time.Time { return time.Now().UTC() },
	}, nil
}

func (d *Dispatcher) Run(ctx context.Context) error {
	ticker := time.NewTicker(d.config.PollInterval)
	defer ticker.Stop()
	for {
		if err := d.DispatchDue(ctx); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

func (d *Dispatcher) DispatchDue(ctx context.Context) error {
	now := d.now()
	deliveries, err := d.store.ClaimCallbackDeliveries(
		now,
		d.config.RequestTimeout+time.Second,
		d.config.BatchSize,
	)
	if err != nil {
		return fmt.Errorf("claim callback deliveries: %w", err)
	}
	semaphore := make(chan struct{}, d.config.Concurrency)
	var workers sync.WaitGroup
	var errorsMu sync.Mutex
	var dispatchErrors []error
	for _, delivery := range deliveries {
		select {
		case semaphore <- struct{}{}:
		case <-ctx.Done():
			workers.Wait()
			return errors.Join(append(dispatchErrors, ctx.Err())...)
		}
		workers.Add(1)
		go func(delivery domain.CallbackDelivery) {
			defer workers.Done()
			defer func() { <-semaphore }()
			if err := d.dispatchOne(ctx, delivery); err != nil {
				errorsMu.Lock()
				dispatchErrors = append(dispatchErrors, err)
				errorsMu.Unlock()
			}
		}(delivery)
	}
	workers.Wait()
	return errors.Join(dispatchErrors...)
}

func (d *Dispatcher) Replay(deliveryID string) error {
	if err := d.store.ReplayCallbackDelivery(deliveryID, d.now()); err != nil {
		return fmt.Errorf("replay callback delivery: %w", err)
	}
	return nil
}

func (d *Dispatcher) dispatchOne(ctx context.Context, delivery domain.CallbackDelivery) error {
	publisher, exists := d.store.Publisher(delivery.PublisherID)
	attemptedAt := d.now()
	startedAt := time.Now()
	statusCode := 0
	var response *http.Response
	var sendErr error
	retryableSendError := true
	if !exists || publisher.CallbackSecret == "" || publisher.CallbackURL != delivery.CallbackURL {
		sendErr = errors.New("publisher callback configuration is unavailable")
		retryableSendError = false
	} else {
		response, sendErr = d.send(ctx, publisher.CallbackSecret, delivery, attemptedAt)
		if errors.Is(sendErr, ErrInvalidCallbackRequest) {
			retryableSendError = false
		}
	}
	if response != nil {
		statusCode = response.StatusCode
		defer response.Body.Close()
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
	}

	nextStatus := domain.CallbackSucceeded
	var nextAttemptAt time.Time
	errorText := ""
	switch {
	case sendErr == nil && statusCode >= 200 && statusCode < 300:
		nextStatus = domain.CallbackSucceeded
	case sendErr != nil:
		errorText = "callback request failed"
		if !retryableSendError {
			errorText = sendErr.Error()
		}
		nextStatus, nextAttemptAt = d.retryOrDead(delivery, attemptedAt, retryableSendError, "")
	case statusCode == http.StatusRequestTimeout || statusCode == http.StatusTooManyRequests || statusCode >= 500:
		errorText = fmt.Sprintf("callback receiver returned HTTP %d", statusCode)
		retryAfter := response.Header.Get("Retry-After")
		nextStatus, nextAttemptAt = d.retryOrDead(delivery, attemptedAt, true, retryAfter)
	default:
		errorText = fmt.Sprintf("callback receiver returned HTTP %d", statusCode)
		nextStatus = domain.CallbackDead
	}

	attempt := domain.CallbackAttempt{
		DeliveryID:    delivery.ID,
		AttemptNumber: delivery.AttemptCount + 1,
		StatusCode:    statusCode,
		Error:         errorText,
		AttemptedAt:   attemptedAt,
	}
	if err := d.store.RecordCallbackAttempt(delivery.ID, attempt, nextStatus, nextAttemptAt); err != nil {
		return fmt.Errorf("record callback attempt for %s: %w", delivery.ID, err)
	}
	if d.config.Metrics != nil {
		outcome := "succeeded"
		if nextStatus == domain.CallbackPending {
			outcome = "retry"
		} else if nextStatus == domain.CallbackDead {
			outcome = "dead"
		}
		d.config.Metrics.ObserveCallbackAttempt(outcome, time.Since(startedAt))
	}
	log := d.logger.Info
	if errorText != "" {
		log = d.logger.Warn
	}
	log("callback delivery attempt recorded",
		"delivery_id", delivery.ID,
		"publisher_id", delivery.PublisherID,
		"correlation_id", delivery.CorrelationID,
		"attempt", attempt.AttemptNumber,
		"status_code", statusCode,
		"delivery_status", nextStatus,
		"next_attempt_at", nextAttemptAt,
		"error", errorText,
	)
	return nil
}

func (d *Dispatcher) send(
	ctx context.Context,
	secret string,
	delivery domain.CallbackDelivery,
	attemptedAt time.Time,
) (*http.Response, error) {
	payload := Payload{
		Version:        "reward.callback.v1",
		RewardID:       delivery.Reward.RewardID,
		PublisherID:    delivery.Reward.PublisherID,
		UserID:         delivery.Reward.UserID,
		Amount:         delivery.Reward.Amount,
		Unit:           delivery.Reward.Unit,
		EventTimestamp: delivery.EventTimestamp,
		IdempotencyKey: delivery.IdempotencyKey,
	}
	if err := payload.Validate(); err != nil {
		return nil, ErrInvalidCallbackRequest
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, ErrInvalidCallbackRequest
	}
	timestamp := strconv.FormatInt(attemptedAt.Unix(), 10)
	parentCtx := otel.GetTextMapPropagator().Extract(
		ctx,
		propagation.MapCarrier{"traceparent": delivery.Traceparent},
	)
	requestCtx, cancel := context.WithTimeout(parentCtx, d.config.RequestTimeout)
	defer cancel()
	requestCtx, span := otel.Tracer("rewardflow/callback").Start(
		requestCtx,
		"callback.send",
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(
			attribute.String("publisher.id", delivery.PublisherID),
			attribute.String("reward.id", delivery.RewardID),
			attribute.String("rewardflow.correlation_id", delivery.CorrelationID),
		),
	)
	defer span.End()
	request, err := http.NewRequestWithContext(requestCtx, http.MethodPost, delivery.CallbackURL, bytes.NewReader(body))
	if err != nil {
		span.SetStatus(codes.Error, "invalid callback request")
		return nil, ErrInvalidCallbackRequest
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set(HeaderTimestamp, timestamp)
	request.Header.Set(HeaderSignature, Sign(secret, timestamp, body))
	request.Header.Set(HeaderCorrelationID, delivery.CorrelationID)
	request.Header.Set(HeaderIdempotencyKey, delivery.IdempotencyKey)
	otel.GetTextMapPropagator().Inject(requestCtx, propagation.HeaderCarrier(request.Header))
	response, err := d.client.Do(request)
	if err != nil {
		span.SetStatus(codes.Error, "callback request failed")
		return nil, fmt.Errorf("send callback request: %w", err)
	}
	span.SetAttributes(attribute.Int("http.response.status_code", response.StatusCode))
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		span.SetStatus(codes.Error, http.StatusText(response.StatusCode))
	}
	return response, nil
}

func (d *Dispatcher) retryOrDead(
	delivery domain.CallbackDelivery,
	now time.Time,
	retryable bool,
	retryAfter string,
) (domain.CallbackDeliveryStatus, time.Time) {
	if !retryable || delivery.CycleAttemptCount+1 >= d.config.MaxAttempts {
		return domain.CallbackDead, time.Time{}
	}
	if delay, ok := parseRetryAfter(retryAfter, now); ok {
		return domain.CallbackPending, now.Add(delay)
	}
	return domain.CallbackPending, now.Add(d.backoff(delivery.CycleAttemptCount + 1))
}

func (d *Dispatcher) backoff(attempt int) time.Duration {
	delay := d.config.InitialBackoff
	for i := 1; i < attempt && delay < d.config.MaxBackoff; i++ {
		if delay > d.config.MaxBackoff/2 {
			delay = d.config.MaxBackoff
			break
		}
		delay *= 2
	}
	if delay > d.config.MaxBackoff {
		delay = d.config.MaxBackoff
	}
	jitter := time.Duration(rand.Int63n(int64(delay/2) + 1))
	if delay+jitter > d.config.MaxBackoff {
		return d.config.MaxBackoff
	}
	return delay + jitter
}

func parseRetryAfter(value string, now time.Time) (time.Duration, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, false
	}
	if seconds, err := strconv.ParseInt(value, 10, 64); err == nil && seconds >= 0 &&
		seconds <= int64((1<<63-1)/int64(time.Second)) {
		return time.Duration(seconds) * time.Second, true
	}
	when, err := http.ParseTime(value)
	if err != nil || !when.After(now) {
		return 0, false
	}
	return when.Sub(now), true
}
