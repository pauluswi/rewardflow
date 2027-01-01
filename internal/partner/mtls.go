package partner

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/pauluswi/rewardflow/internal/observability"
)

var ErrInvalidMTLSConfig = errors.New("mTLS partner configuration is invalid")

type MTLSConfig struct {
	PayoutURL            string
	ServerCAPEM          []byte
	ClientCertificatePEM []byte
	ClientPrivateKeyPEM  []byte
	Metrics              *observability.Metrics
}

type MTLSAdapter struct {
	payoutURL   string
	metrics     *observability.Metrics
	client      *http.Client
	transport   *http.Transport
	certificate atomic.Pointer[tls.Certificate]
}

func NewMTLSAdapter(config MTLSConfig) (*MTLSAdapter, error) {
	if !validHTTPURL(config.PayoutURL, true) {
		return nil, ErrInvalidMTLSConfig
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(config.ServerCAPEM) {
		return nil, ErrInvalidMTLSConfig
	}
	certificate, err := tls.X509KeyPair(config.ClientCertificatePEM, config.ClientPrivateKeyPEM)
	if err != nil || validateClientCertificate(certificate) != nil {
		return nil, ErrInvalidMTLSConfig
	}
	adapter := &MTLSAdapter{payoutURL: config.PayoutURL, metrics: config.Metrics}
	adapter.certificate.Store(&certificate)
	adapter.transport = &http.Transport{
		TLSClientConfig: &tls.Config{
			RootCAs:    roots,
			MinVersion: tls.VersionTLS12,
			GetClientCertificate: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
				current := adapter.certificate.Load()
				if current == nil {
					return nil, ErrInvalidMTLSConfig
				}
				return current, nil
			},
		},
	}
	adapter.client = &http.Client{
		Transport:     adapter.transport,
		Timeout:       defaultPartnerTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return adapter, nil
}

func (a *MTLSAdapter) Name() string {
	return "mtls"
}

func (a *MTLSAdapter) Pay(ctx context.Context, payout Payout) (Result, error) {
	return postPayout(ctx, a.client, a.payoutURL, a.Name(), "", payout, a.metrics)
}

func (a *MTLSAdapter) RotateClientCertificate(certificatePEM, privateKeyPEM []byte) error {
	certificate, err := tls.X509KeyPair(certificatePEM, privateKeyPEM)
	if err != nil || validateClientCertificate(certificate) != nil {
		return ErrInvalidMTLSConfig
	}
	a.certificate.Store(&certificate)
	a.transport.CloseIdleConnections()
	return nil
}

func validateClientCertificate(certificate tls.Certificate) error {
	leaf := certificate.Leaf
	if leaf == nil && len(certificate.Certificate) > 0 {
		var err error
		leaf, err = x509.ParseCertificate(certificate.Certificate[0])
		if err != nil {
			return err
		}
	}
	if leaf == nil {
		return ErrInvalidMTLSConfig
	}
	now := time.Now()
	if now.Before(leaf.NotBefore) || !now.Before(leaf.NotAfter) ||
		leaf.KeyUsage&x509.KeyUsageDigitalSignature == 0 {
		return ErrInvalidMTLSConfig
	}
	hasClientAuth := false
	for _, usage := range leaf.ExtKeyUsage {
		if usage == x509.ExtKeyUsageClientAuth {
			hasClientAuth = true
			break
		}
	}
	if !hasClientAuth {
		return ErrInvalidMTLSConfig
	}
	return nil
}

var _ Adapter = (*MTLSAdapter)(nil)
