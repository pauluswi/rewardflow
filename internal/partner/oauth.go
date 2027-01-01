package partner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/pauluswi/rewardflow/internal/observability"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
)

var ErrInvalidOAuthConfig = errors.New("OAuth2 client-credentials configuration is invalid")

type TokenSourceConfig struct {
	TokenURL     string
	ClientID     string
	ClientSecret string
	HTTPClient   *http.Client
	Now          func() time.Time
}

type TokenSource struct {
	config       TokenSourceConfig
	mu           sync.Mutex
	accessToken  string
	refreshAfter time.Time
}

type tokenReply struct {
	AccessToken string `json:"access_token"`
	TokenType   string `json:"token_type"`
	ExpiresIn   int64  `json:"expires_in"`
}

func NewTokenSource(config TokenSourceConfig) (*TokenSource, error) {
	if !validHTTPURL(config.TokenURL, false) ||
		strings.TrimSpace(config.ClientID) == "" ||
		strings.TrimSpace(config.ClientSecret) == "" {
		return nil, ErrInvalidOAuthConfig
	}
	config.HTTPClient = safeHTTPClient(config.HTTPClient)
	if config.Now == nil {
		config.Now = time.Now
	}
	return &TokenSource{config: config}, nil
}

func (s *TokenSource) Token(ctx context.Context) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.config.Now()
	if s.accessToken != "" && now.Before(s.refreshAfter) {
		return s.accessToken, nil
	}

	tokenContext, span := otel.Tracer("rewardflow/partner").Start(ctx, "oauth2.token")
	defer span.End()
	request, err := http.NewRequestWithContext(
		tokenContext,
		http.MethodPost,
		s.config.TokenURL,
		strings.NewReader("grant_type=client_credentials"),
	)
	if err != nil {
		span.SetStatus(codes.Error, "invalid token endpoint")
		return "", fmt.Errorf("create OAuth2 token request: %w", err)
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.SetBasicAuth(s.config.ClientID, s.config.ClientSecret)
	otel.GetTextMapPropagator().Inject(tokenContext, propagation.HeaderCarrier(request.Header))
	response, err := s.config.HTTPClient.Do(request)
	if err != nil {
		span.SetStatus(codes.Error, "OAuth2 token request failed")
		return "", fmt.Errorf("request OAuth2 client-credentials token: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 64<<10))
		span.SetStatus(codes.Error, http.StatusText(response.StatusCode))
		return "", fmt.Errorf("OAuth2 token endpoint returned HTTP %d", response.StatusCode)
	}
	var reply tokenReply
	decoder := json.NewDecoder(io.LimitReader(response.Body, 64<<10))
	if err := decoder.Decode(&reply); err != nil ||
		!validBearerToken(reply.AccessToken) ||
		!strings.EqualFold(reply.TokenType, "Bearer") ||
		reply.ExpiresIn <= 0 ||
		reply.ExpiresIn > int64((1<<63-1)/int64(time.Second)) {
		span.SetStatus(codes.Error, "invalid OAuth2 token response")
		return "", errors.New("OAuth2 token endpoint returned an invalid response")
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		span.SetStatus(codes.Error, "invalid OAuth2 token response")
		return "", errors.New("OAuth2 token endpoint returned an invalid response")
	}

	lifetime := time.Duration(reply.ExpiresIn) * time.Second
	refreshWindow := lifetime / 10
	if refreshWindow > 30*time.Second {
		refreshWindow = 30 * time.Second
	}
	s.accessToken = reply.AccessToken
	s.refreshAfter = s.config.Now().Add(lifetime - refreshWindow)
	return s.accessToken, nil
}

type OAuth2Config struct {
	TokenSource *TokenSource
	PayoutURL   string
	HTTPClient  *http.Client
	Metrics     *observability.Metrics
}

type OAuth2Adapter struct {
	config OAuth2Config
}

func NewOAuth2Adapter(config OAuth2Config) (*OAuth2Adapter, error) {
	if config.TokenSource == nil || !validHTTPURL(config.PayoutURL, false) {
		return nil, ErrInvalidOAuthConfig
	}
	config.HTTPClient = safeHTTPClient(config.HTTPClient)
	return &OAuth2Adapter{config: config}, nil
}

func (a *OAuth2Adapter) Name() string {
	return "oauth2"
}

func (a *OAuth2Adapter) Pay(ctx context.Context, payout Payout) (Result, error) {
	token, err := a.config.TokenSource.Token(ctx)
	if err != nil {
		return Result{}, err
	}
	return postPayout(
		ctx, a.config.HTTPClient, a.config.PayoutURL, a.Name(),
		"Bearer "+token, payout, a.config.Metrics,
	)
}

func validHTTPURL(value string, httpsOnly bool) bool {
	parsed, err := url.ParseRequestURI(value)
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.Fragment != "" {
		return false
	}
	if httpsOnly {
		return parsed.Scheme == "https"
	}
	if parsed.Scheme == "https" {
		return true
	}
	if parsed.Scheme != "http" {
		return false
	}
	host := parsed.Hostname()
	ip := net.ParseIP(host)
	return host == "localhost" || ip != nil && ip.IsLoopback()
}

func safeHTTPClient(client *http.Client) *http.Client {
	if client == nil {
		return newHTTPClient()
	}
	safeClient := *client
	if safeClient.Timeout <= 0 {
		safeClient.Timeout = defaultPartnerTimeout
	}
	safeClient.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return &safeClient
}

func validBearerToken(value string) bool {
	if value == "" {
		return false
	}
	for i := 0; i < len(value); i++ {
		char := value[i]
		if !(char >= 'a' && char <= 'z' ||
			char >= 'A' && char <= 'Z' ||
			char >= '0' && char <= '9' ||
			strings.ContainsRune("-._~+/", rune(char)) ||
			char == '=') {
			return false
		}
	}
	return true
}
