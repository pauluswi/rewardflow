package partner

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestTokenSourceCachesAndRefreshesToken(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		username, password, ok := r.BasicAuth()
		if !ok || username != "client" || password != "secret" {
			http.Error(w, "bad credentials", http.StatusUnauthorized)
			return
		}
		requests.Add(1)
		_ = json.NewEncoder(w).Encode(tokenReply{
			AccessToken: "token-" + strconv.Itoa(int(requests.Load())),
			TokenType:   "Bearer",
			ExpiresIn:   10,
		})
	}))
	defer server.Close()
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	source, err := NewTokenSource(TokenSourceConfig{
		TokenURL: server.URL, ClientID: "client", ClientSecret: "secret",
		Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	first, err := source.Token(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	second, err := source.Token(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if first != second || requests.Load() != 1 {
		t.Fatalf("cached token = %q, %q; requests = %d, want one request", first, second, requests.Load())
	}
	now = now.Add(9 * time.Second)
	third, err := source.Token(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if third == first || requests.Load() != 2 {
		t.Fatalf("refreshed token = %q, want a new token; requests = %d", third, requests.Load())
	}
}

func TestOAuth2AdapterNormalizesPayoutResponse(t *testing.T) {
	tokenServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(tokenReply{
			AccessToken: "test-access-token", TokenType: "Bearer", ExpiresIn: 3600,
		})
	}))
	defer tokenServer.Close()
	var gotPayout Payout
	payoutServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-access-token" {
			http.Error(w, "missing bearer token", http.StatusUnauthorized)
			return
		}
		if r.Header.Get("Idempotency-Key") != "REWARD-1" {
			http.Error(w, "missing idempotency key", http.StatusBadRequest)
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&gotPayout); err != nil {
			http.Error(w, "invalid payout", http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"reference":"external-17","status":"accepted"}`))
	}))
	defer payoutServer.Close()
	source, err := NewTokenSource(TokenSourceConfig{
		TokenURL: tokenServer.URL, ClientID: "client", ClientSecret: "secret",
	})
	if err != nil {
		t.Fatal(err)
	}
	adapter, err := NewOAuth2Adapter(OAuth2Config{TokenSource: source, PayoutURL: payoutServer.URL})
	if err != nil {
		t.Fatal(err)
	}
	payout := validTestPayout()
	result, err := adapter.Pay(context.Background(), payout)
	if err != nil {
		t.Fatal(err)
	}
	if result != (Result{Reference: "external-17", Status: "accepted"}) {
		t.Fatalf("Pay() = %#v", result)
	}
	if gotPayout != payout {
		t.Fatalf("partner received %#v, want %#v", gotPayout, payout)
	}
}

func TestPartnerConfigurationRejectsRemotePlainHTTP(t *testing.T) {
	if _, err := NewTokenSource(TokenSourceConfig{
		TokenURL: "http://partner.example/oauth/token", ClientID: "id", ClientSecret: "secret",
	}); !errors.Is(err, ErrInvalidOAuthConfig) {
		t.Fatalf("NewTokenSource() error = %v, want invalid config", err)
	}
}

func TestTokenSourceDoesNotFollowRedirects(t *testing.T) {
	var redirected atomic.Int32
	destination := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		redirected.Add(1)
	}))
	defer destination.Close()
	tokenServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, destination.URL, http.StatusFound)
	}))
	defer tokenServer.Close()
	source, err := NewTokenSource(TokenSourceConfig{
		TokenURL: tokenServer.URL, ClientID: "client", ClientSecret: "secret",
		HTTPClient: &http.Client{},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := source.Token(context.Background()); err == nil {
		t.Fatal("Token() succeeded despite a redirect response")
	}
	if redirected.Load() != 0 {
		t.Fatalf("redirect destination received %d requests, want zero", redirected.Load())
	}
}

func TestMTLSAdapterVerifiesServerAndRotatesClientCertificate(t *testing.T) {
	pki, err := newLocalPKI()
	if err != nil {
		t.Fatal(err)
	}
	serverCertificate, err := tls.X509KeyPair(pki.serverCertificatePEM, pki.serverKeyPEM)
	if err != nil {
		t.Fatal(err)
	}
	clientRoots := x509.NewCertPool()
	clientRoots.AddCert(pki.caCertificate)
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil || len(r.TLS.PeerCertificates) == 0 {
			http.Error(w, "client certificate required", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"reference":"mtls-1","status":"accepted"}`))
	}))
	server.TLS = &tls.Config{
		Certificates: []tls.Certificate{serverCertificate},
		ClientCAs:    clientRoots,
		ClientAuth:   tls.RequireAndVerifyClientCert,
		MinVersion:   tls.VersionTLS12,
	}
	server.StartTLS()
	defer server.Close()

	adapter, err := NewMTLSAdapter(MTLSConfig{
		PayoutURL: server.URL, ServerCAPEM: pki.caPEM,
		ClientCertificatePEM: pki.clientCertificatePEM,
		ClientPrivateKeyPEM:  pki.clientKeyPEM,
	})
	if err != nil {
		t.Fatal(err)
	}
	payout := validTestPayout()
	result, err := adapter.Pay(context.Background(), payout)
	if err != nil {
		t.Fatal(err)
	}
	if result != (Result{Reference: "mtls-1", Status: "accepted"}) {
		t.Fatalf("Pay() = %#v", result)
	}

	nextCertificate, nextKey, err := issueLocalCertificate(
		pki.caCertificate, pki.caKey, "RewardFlow Rotated Client",
		[]x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, false,
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := adapter.RotateClientCertificate(nextCertificate, nextKey); err != nil {
		t.Fatalf("RotateClientCertificate() error = %v", err)
	}
	if _, err := adapter.Pay(context.Background(), payout); err != nil {
		t.Fatalf("Pay() after rotation: %v", err)
	}
}

func TestMTLSAdapterRejectsUntrustedServerAndInvalidRotation(t *testing.T) {
	pki, err := newLocalPKI()
	if err != nil {
		t.Fatal(err)
	}
	otherCA, err := newLocalPKI()
	if err != nil {
		t.Fatal(err)
	}
	serverCertificate, err := tls.X509KeyPair(pki.serverCertificatePEM, pki.serverKeyPEM)
	if err != nil {
		t.Fatal(err)
	}
	clientRoots := x509.NewCertPool()
	clientRoots.AddCert(pki.caCertificate)
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"reference":"mtls-1","status":"accepted"}`))
	}))
	server.TLS = &tls.Config{
		Certificates: []tls.Certificate{serverCertificate},
		ClientCAs:    clientRoots,
		ClientAuth:   tls.RequireAndVerifyClientCert,
		MinVersion:   tls.VersionTLS12,
	}
	server.StartTLS()
	defer server.Close()

	untrustedServerAdapter, err := NewMTLSAdapter(MTLSConfig{
		PayoutURL:            server.URL,
		ServerCAPEM:          otherCA.caPEM,
		ClientCertificatePEM: pki.clientCertificatePEM,
		ClientPrivateKeyPEM:  pki.clientKeyPEM,
	})
	if err != nil {
		t.Fatalf("NewMTLSAdapter() rejected a valid client certificate: %v", err)
	}
	if _, err := untrustedServerAdapter.Pay(context.Background(), validTestPayout()); err == nil ||
		!strings.Contains(err.Error(), "unknown authority") {
		t.Fatalf("Pay() with an untrusted server CA error = %v, want unknown-authority error", err)
	}

	adapter, err := NewMTLSAdapter(MTLSConfig{
		PayoutURL:            "https://127.0.0.1:1/payouts",
		ServerCAPEM:          pki.caPEM,
		ClientCertificatePEM: pki.clientCertificatePEM,
		ClientPrivateKeyPEM:  pki.clientKeyPEM,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := adapter.RotateClientCertificate([]byte("not a certificate"), []byte("not a key")); !errors.Is(err, ErrInvalidMTLSConfig) {
		t.Fatalf("RotateClientCertificate() error = %v, want invalid config", err)
	}
	if _, err := adapter.Pay(context.Background(), validTestPayout()); err == nil ||
		!strings.Contains(err.Error(), "connect") {
		t.Fatalf("Pay() to unavailable server error = %v, want connection error", err)
	}
}

func TestLocalDemoRoutesBothProtocolsWithIdempotency(t *testing.T) {
	demo, err := NewLocalDemo(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer demo.Close()
	payout := validTestPayout()
	for _, adapter := range []Adapter{demo.OAuth2, demo.MTLS} {
		first, err := adapter.Pay(context.Background(), payout)
		if err != nil {
			t.Fatalf("%s first payment: %v", adapter.Name(), err)
		}
		second, err := adapter.Pay(context.Background(), payout)
		if err != nil {
			t.Fatalf("%s repeated payment: %v", adapter.Name(), err)
		}
		if first != second || first.Status != "accepted" {
			t.Fatalf("%s results differ or were not accepted: %#v vs %#v", adapter.Name(), first, second)
		}
	}
}

func TestLocalPayoutMockSuppressesDuplicateEffects(t *testing.T) {
	mock := newLocalPayoutMock()
	payout := validTestPayout()
	for i := 0; i < 2; i++ {
		request := httptest.NewRequest(http.MethodPost, "/payouts", strings.NewReader(
			`{"reward_id":"REWARD-1","publisher_id":"PUB-1","user_id":"USER-1","amount":100,"unit":"points","correlation_id":"corr-1"}`,
		))
		request.Header.Set("Idempotency-Key", payout.RewardID)
		response := httptest.NewRecorder()
		mock.serve(response, request)
		if response.Code != http.StatusOK {
			t.Fatalf("duplicate request %d returned HTTP %d: %s", i+1, response.Code, response.Body)
		}
	}
	if len(mock.results) != 1 {
		t.Fatalf("stored payout effects = %d, want one", len(mock.results))
	}
}

func validTestPayout() Payout {
	return Payout{
		RewardID: "REWARD-1", PublisherID: "PUB-1", UserID: "USER-1",
		Amount: 100, Unit: "points", CorrelationID: "corr-1",
	}
}
