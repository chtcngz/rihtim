package outside

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

// Seen is one thing a look at the network found.
type Seen struct {
	OK bool `json:"ok"`
	MS int  `json:"ms"`
	// Why not, word for word; empty where it works.
	Error string `json:"error,omitempty"`
	// Who signed the certificate that was shown.
	Issuer string `json:"issuer,omitempty"`
}

// Timed is what do came to, and how long it took.
func Timed(do func() error) Seen {
	began := time.Now()
	err := do()
	s := Seen{OK: err == nil, MS: int(time.Since(began).Milliseconds())}
	if err != nil {
		s.Error = err.Error()
	}
	return s
}

// Look asks https://host/v2/, a registry's front door, and trusts roots (nil: what the system does).
// Any answer of a web server will do.
func Look(ctx context.Context, host string, proxy func(*http.Request) (*url.URL, error), roots *x509.CertPool) Seen {
	issuer := ""
	last := func(list []*x509.Certificate) {
		if n := len(list); n > 0 {
			issuer = list[n-1].Issuer.String()
		}
	}
	t := &http.Transport{Proxy: proxy, DisableKeepAlives: true, TLSHandshakeTimeout: 15 * time.Second,
		TLSClientConfig: &tls.Config{RootCAs: roots, VerifyConnection: func(c tls.ConnectionState) error { last(c.PeerCertificates); return nil }}}
	seen := Timed(func() error {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+host+"/v2/", nil)
		if err != nil {
			return err
		}
		r, err := t.RoundTrip(req)
		if err != nil {
			if bad, ok := errors.AsType[*tls.CertificateVerificationError](err); ok {
				last(bad.UnverifiedCertificates)
			}
			return err
		}
		r.Body.Close()
		if r.StatusCode >= 500 {
			return fmt.Errorf("the server answered %s", r.Status)
		}
		return nil
	})
	seen.Issuer = issuer
	return seen
}
