package lab

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/chtcngz/rihtim/internal/i18n"
)

type Request struct {
	Method, Path, Body, Token string
	HTTPS                     bool
	Headers                   map[string]string
}

type Response struct {
	Status int
	Body   string
}

type Parameter struct {
	Schema   json.RawMessage
	Name, In string
	Required bool
}

type Endpoint struct {
	BodySchema            string
	Responses             map[string]string // the schema by status
	Method, Path, Summary string
	Parameters            []Parameter
}

type Spec struct {
	Path       string // where the document was found
	Operations []Endpoint
	Skipped    int // operations the document writes wrongly
}

const (
	bodyLimit     = 1 << 20
	responseLimit = 2 << 20
	documentLimit = 16 << 20
	callTime      = 30 * time.Second
	discoverTime  = 5 * time.Second // for each place looked in
)

var methods = []string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"}

// documentPaths is where the usual libraries serve their OpenAPI document as JSON.
var documentPaths = []string{
	"/v3/api-docs",             // springdoc
	"/openapi.json",            // FastAPI and others
	"/swagger/v1/swagger.json", // Swashbuckle
	"/openapi/v1.json",         // ASP.NET Core 9
	"/swagger.json",
	"/api-json",         // NestJS
	"/swagger/doc.json", // swaggo
	"/v2/api-docs",      // springfox
}

// ownHeaders are set by the client itself: another Host would name another target.
var ownHeaders = []string{"Host", "Connection", "Content-Length", "Transfer-Encoding", "Upgrade", "Te", "Trailer", "Keep-Alive", "Proxy-Connection", "Proxy-Authorization"}

// Call sends one request to 127.0.0.1 at port. A redirect is given as it is, not followed.
func Call(ctx context.Context, port int, r Request) (Response, error) {
	return call(ctx, port, r, nil, responseLimit)
}

func call(ctx context.Context, port int, r Request, tlsConfig *tls.Config, limit int64) (Response, error) {
	if port < 1 || port > 65535 || !slices.Contains(methods, r.Method) {
		return Response{}, errors.New(i18n.T("Check the request's method and port"))
	}
	if !strings.HasPrefix(r.Path, "/") || strings.HasPrefix(r.Path, "//") || strings.ContainsAny(r.Path, "\\#\r\n{}") || len(r.Path) > 8192 {
		return Response{}, errors.New(i18n.T("Check the request's path"))
	}
	if _, err := url.ParseRequestURI(r.Path); err != nil {
		return Response{}, errors.New(i18n.T("Check the request's path"))
	}
	if len(r.Body) > bodyLimit {
		return Response{}, errors.New(i18n.T("The request's body is larger than 1 MiB"))
	}
	headers, err := headersOf(r)
	if err != nil {
		return Response{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, callTime)
	defer cancel()
	res, err := send(ctx, port, r, headers, tlsConfig)
	// A development certificate is often for localhost alone. The handshake failed: nothing of the
	// request was sent yet.
	var cert *tls.CertificateVerificationError
	if errors.As(err, &cert) {
		named := &tls.Config{}
		if tlsConfig != nil {
			named = tlsConfig.Clone()
		}
		named.ServerName = "localhost"
		if again, err2 := send(ctx, port, r, headers, named); err2 == nil {
			res, err = again, nil
		}
	}
	if err != nil {
		return Response{}, explain(err, port)
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	switch {
	case err != nil:
		return Response{}, explain(err, port)
	case int64(len(data)) > limit:
		return Response{}, errors.New(i18n.F("HTTP %d: the response is larger than %d MiB", res.StatusCode, limit>>20))
	case !utf8.Valid(data):
		return Response{}, errors.New(i18n.F("HTTP %d: the response is not text", res.StatusCode))
	}
	return Response{res.StatusCode, string(data)}, nil
}

func headersOf(r Request) (http.Header, error) {
	out := http.Header{}
	if r.Body != "" {
		out.Set("Content-Type", "application/json")
	}
	if len(r.Token) > 8192 || strings.ContainsAny(r.Token, "\r\n") {
		return nil, errors.New(i18n.T("Check the token"))
	}
	if r.Token != "" {
		out.Set("Authorization", "Bearer "+r.Token)
	}
	if len(r.Headers) > 32 {
		return nil, errors.New(i18n.T("Too many headers: 32 at most"))
	}
	seen := map[string]bool{}
	for name, value := range r.Headers {
		k := http.CanonicalHeaderKey(name)
		if k == "" || seen[k] || slices.Contains(ownHeaders, k) || len(k) > 128 || len(value) > 8192 || strings.ContainsAny(name+value, "\r\n") {
			return nil, errors.New(i18n.F("The header %s cannot be sent", name))
		}
		seen[k] = true
		out.Set(k, value)
	}
	return out, nil
}

func send(ctx context.Context, port int, r Request, headers http.Header, tlsConfig *tls.Config) (*http.Response, error) {
	scheme := "http"
	if r.HTTPS {
		scheme = "https"
	}
	req, err := http.NewRequestWithContext(ctx, r.Method, fmt.Sprintf("%s://127.0.0.1:%d%s", scheme, port, r.Path), strings.NewReader(r.Body))
	if err != nil {
		return nil, err
	}
	req.Header = headers.Clone()
	// No proxy: the target is this machine.
	client := http.Client{
		Transport:     &http.Transport{TLSClientConfig: tlsConfig, DisableKeepAlives: true, MaxResponseHeaderBytes: 64 << 10},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return client.Do(req)
}

// explain tells what went wrong without the URL, whose query may hold a secret.
func explain(err error, port int) error {
	var cert *tls.CertificateVerificationError
	var op *net.OpError
	var timeout interface{ Timeout() bool }
	switch {
	case errors.As(err, &cert):
		return errors.New(i18n.T("This computer does not trust the service's certificate for 127.0.0.1 or localhost"))
	case errors.As(err, &op) && op.Op == "dial":
		return errors.New(i18n.F("Nothing answers on 127.0.0.1:%d", port))
	case errors.As(err, &timeout) && timeout.Timeout():
		return errors.New(i18n.T("No answer in time. The service may still have done what was asked"))
	}
	var u *url.Error
	if errors.As(err, &u) {
		err = u.Err
	}
	return errors.New(i18n.F("The request failed: %s", err.Error()))
}

// Discover looks for the service's OpenAPI document and lists its operations.
func Discover(ctx context.Context, port int, https bool) (Spec, error) {
	for i, path := range documentPaths {
		one, cancel := context.WithTimeout(ctx, discoverTime)
		res, err := call(one, port, Request{Method: "GET", Path: path, HTTPS: https}, nil, documentLimit)
		cancel()
		if err != nil && i == 0 {
			return Spec{}, err // nothing there, or not HTTP: the other places are no better
		}
		if err != nil || res.Status != http.StatusOK {
			continue
		}
		if spec, ok := readSpec(res.Body); ok {
			spec.Path = path
			return spec, nil
		}
	}
	return Spec{}, errors.New(i18n.T("No OpenAPI document in JSON was found at the usual addresses. You can still write a path yourself"))
}
