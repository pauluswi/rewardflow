package partner

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"time"

	"github.com/pauluswi/rewardflow/internal/observability"
)

type LocalDemo struct {
	OAuth2 *OAuth2Adapter
	MTLS   *MTLSAdapter

	oauthServer *httptest.Server
	mtlsServer  *httptest.Server
}

func NewLocalDemo(metrics *observability.Metrics) (*LocalDemo, error) {
	secret, err := randomHex(32)
	if err != nil {
		return nil, fmt.Errorf("generate local OAuth2 client secret: %w", err)
	}
	oauthMock := &localOAuthMock{
		clientID:     "rewardflow-local-demo",
		clientSecret: secret,
		tokens:       make(map[string]struct{}),
		payouts:      newLocalPayoutMock(),
	}
	oauthServer := httptest.NewServer(http.HandlerFunc(oauthMock.serve))
	closeOAuth := true
	defer func() {
		if closeOAuth {
			oauthServer.Close()
		}
	}()
	tokenSource, err := NewTokenSource(TokenSourceConfig{
		TokenURL: oauthServer.URL + "/oauth/token",
		ClientID: oauthMock.clientID, ClientSecret: secret,
		HTTPClient: localHTTPClient(),
	})
	if err != nil {
		return nil, err
	}
	oauthAdapter, err := NewOAuth2Adapter(OAuth2Config{
		TokenSource: tokenSource,
		PayoutURL:   oauthServer.URL + "/oauth/payouts",
		HTTPClient:  localHTTPClient(),
		Metrics:     metrics,
	})
	if err != nil {
		return nil, err
	}

	pki, err := newLocalPKI()
	if err != nil {
		return nil, fmt.Errorf("create local mTLS certificates: %w", err)
	}
	mtlsHandler := newLocalPayoutMock()
	serverCertificate, err := tls.X509KeyPair(pki.serverCertificatePEM, pki.serverKeyPEM)
	if err != nil {
		return nil, fmt.Errorf("load local mTLS server certificate: %w", err)
	}
	clientRoots := x509.NewCertPool()
	clientRoots.AddCert(pki.caCertificate)
	mtlsServer := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil || len(r.TLS.PeerCertificates) == 0 {
			http.Error(w, "client certificate required", http.StatusUnauthorized)
			return
		}
		mtlsHandler.serve(w, r)
	}))
	mtlsServer.TLS = &tls.Config{
		Certificates: []tls.Certificate{serverCertificate},
		ClientCAs:    clientRoots,
		ClientAuth:   tls.RequireAndVerifyClientCert,
		MinVersion:   tls.VersionTLS12,
	}
	mtlsServer.StartTLS()
	mtlsAdapter, err := NewMTLSAdapter(MTLSConfig{
		PayoutURL:            mtlsServer.URL + "/mtls/payouts",
		ServerCAPEM:          pki.caPEM,
		ClientCertificatePEM: pki.clientCertificatePEM,
		ClientPrivateKeyPEM:  pki.clientKeyPEM,
		Metrics:              metrics,
	})
	if err != nil {
		mtlsServer.Close()
		return nil, err
	}
	closeOAuth = false
	return &LocalDemo{
		OAuth2: oauthAdapter, MTLS: mtlsAdapter,
		oauthServer: oauthServer, mtlsServer: mtlsServer,
	}, nil
}

func (d *LocalDemo) Close() {
	d.OAuth2.config.HTTPClient.CloseIdleConnections()
	d.OAuth2.config.TokenSource.config.HTTPClient.CloseIdleConnections()
	d.MTLS.transport.CloseIdleConnections()
	d.oauthServer.Close()
	d.mtlsServer.Close()
}

type localOAuthMock struct {
	clientID     string
	clientSecret string
	mu           sync.Mutex
	tokens       map[string]struct{}
	payouts      *localPayoutMock
}

func (m *localOAuthMock) serve(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/oauth/token":
		m.serveToken(w, r)
	case "/oauth/payouts":
		m.servePayout(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (m *localOAuthMock) serveToken(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	clientID, clientSecret, ok := r.BasicAuth()
	if !ok || clientID != m.clientID || clientSecret != m.clientSecret {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if err := r.ParseForm(); err != nil || r.Form.Get("grant_type") != "client_credentials" {
		http.Error(w, "invalid grant", http.StatusBadRequest)
		return
	}
	token, err := randomHex(32)
	if err != nil {
		http.Error(w, "token service unavailable", http.StatusInternalServerError)
		return
	}
	m.mu.Lock()
	m.tokens[token] = struct{}{}
	m.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token": token, "token_type": "Bearer", "expires_in": 3600,
	})
}

func (m *localOAuthMock) servePayout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	m.mu.Lock()
	_, valid := m.tokens[token]
	m.mu.Unlock()
	if token == "" || !valid {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	m.payouts.serve(w, r)
}

type localPayoutMock struct {
	mu      sync.Mutex
	results map[string]payoutResponse
}

func newLocalPayoutMock() *localPayoutMock {
	return &localPayoutMock{results: make(map[string]payoutResponse)}
}

func (m *localPayoutMock) serve(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var payout Payout
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payout); err != nil || payout.Validate() != nil {
		http.Error(w, "invalid payout", http.StatusBadRequest)
		return
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		http.Error(w, "invalid payout", http.StatusBadRequest)
		return
	}
	idempotencyKey := r.Header.Get("Idempotency-Key")
	if idempotencyKey == "" || idempotencyKey != payout.RewardID {
		http.Error(w, "invalid idempotency key", http.StatusBadRequest)
		return
	}
	m.mu.Lock()
	result, exists := m.results[idempotencyKey]
	if !exists {
		result = payoutResponse{Reference: "local-" + idempotencyKey, Status: "accepted"}
		m.results[idempotencyKey] = result
	}
	m.mu.Unlock()
	writeJSON(w, http.StatusOK, result)
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

type localPKI struct {
	caCertificate        *x509.Certificate
	caKey                *ecdsa.PrivateKey
	caPEM                []byte
	serverCertificatePEM []byte
	serverKeyPEM         []byte
	clientCertificatePEM []byte
	clientKeyPEM         []byte
}

func newLocalPKI() (localPKI, error) {
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return localPKI{}, err
	}
	caSerial, err := randomSerial()
	if err != nil {
		return localPKI{}, err
	}
	now := time.Now()
	caTemplate := &x509.Certificate{
		SerialNumber:          caSerial,
		Subject:               pkix.Name{CommonName: "RewardFlow Local Demo CA"},
		NotBefore:             now.Add(-time.Minute),
		NotAfter:              now.Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &caKey.PublicKey, caKey)
	if err != nil {
		return localPKI{}, err
	}
	caCertificate, err := x509.ParseCertificate(caDER)
	if err != nil {
		return localPKI{}, err
	}
	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})
	serverCertificatePEM, serverKeyPEM, err := issueLocalCertificate(caCertificate, caKey, "RewardFlow Local mTLS Server", []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, true)
	if err != nil {
		return localPKI{}, err
	}
	clientCertificatePEM, clientKeyPEM, err := issueLocalCertificate(caCertificate, caKey, "RewardFlow Local mTLS Client", []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, false)
	if err != nil {
		return localPKI{}, err
	}
	return localPKI{
		caCertificate: caCertificate, caKey: caKey, caPEM: caPEM,
		serverCertificatePEM: serverCertificatePEM, serverKeyPEM: serverKeyPEM,
		clientCertificatePEM: clientCertificatePEM, clientKeyPEM: clientKeyPEM,
	}, nil
}

func issueLocalCertificate(
	caCertificate *x509.Certificate,
	caKey *ecdsa.PrivateKey,
	commonName string,
	usages []x509.ExtKeyUsage,
	server bool,
) ([]byte, []byte, error) {
	privateKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	serial, err := randomSerial()
	if err != nil {
		return nil, nil, err
	}
	template := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: commonName},
		NotBefore:             time.Now().Add(-time.Minute),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           usages,
		BasicConstraintsValid: true,
	}
	if server {
		template.DNSNames = []string{"localhost"}
		template.IPAddresses = []net.IP{net.ParseIP("127.0.0.1")}
	}
	certificateDER, err := x509.CreateCertificate(rand.Reader, template, caCertificate, &privateKey.PublicKey, caKey)
	if err != nil {
		return nil, nil, err
	}
	privateKeyDER, err := x509.MarshalPKCS8PrivateKey(privateKey)
	if err != nil {
		return nil, nil, err
	}
	certificatePEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certificateDER})
	privateKeyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privateKeyDER})
	return certificatePEM, privateKeyPEM, nil
}

func randomSerial() (*big.Int, error) {
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, err
	}
	return serial, nil
}

func randomHex(bytes int) (string, error) {
	random := make([]byte, bytes)
	if _, err := rand.Read(random); err != nil {
		return "", err
	}
	return hex.EncodeToString(random), nil
}

func localHTTPClient() *http.Client {
	return &http.Client{
		Transport:     &http.Transport{Proxy: nil},
		Timeout:       defaultPartnerTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}
