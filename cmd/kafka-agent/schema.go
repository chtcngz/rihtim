package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	// The image holds nothing but the agent: the public CAs come with it.
	_ "golang.org/x/crypto/x509roots/fallback"
)

type schema struct {
	Schema     string
	SchemaType string
	References []struct {
		Name, Subject string
		Version       int
	}
	Files map[string]string
	Named map[string]any
}
type decoder func([]byte) (string, error)

func fetchSchema(ctx context.Context, base string, id uint32) (decoder, error) {
	root, err := registryGet(ctx, fmt.Sprintf("%s/schemas/ids/%d", base, id))
	if err != nil {
		return nil, err
	}
	root.Files = map[string]string{}
	root.Named = map[string]any{}
	seen := map[string]string{}
	var visit func(schema, int) error
	visit = func(s schema, depth int) error {
		if depth > 10 {
			return errors.New("schema reference depth exceeded")
		}
		for _, ref := range s.References {
			if ref.Name == "" || ref.Subject == "" || ref.Subject == "." || ref.Subject == ".." || ref.Version < 1 || strings.Contains(ref.Name, "..") || ref.Name == "record.proto" {
				return errors.New("invalid schema reference")
			}
			addr := fmt.Sprintf("%s/subjects/%s/versions/%d", base, url.PathEscape(ref.Subject), ref.Version)
			if prior, ok := seen[ref.Name]; ok {
				if prior != addr {
					return errors.New("ambiguous schema reference")
				}
				continue
			}
			if len(seen) >= 16 {
				return errors.New("too many schema references")
			}
			seen[ref.Name] = addr
			child, e := registryGet(ctx, addr)
			if e != nil {
				return e
			}
			if e = visit(*child, depth+1); e != nil {
				return e
			}
			root.Files[ref.Name] = child.Schema
			if root.SchemaType == "" || root.SchemaType == "AVRO" {
				var v any
				if json.Unmarshal([]byte(child.Schema), &v) != nil {
					return errors.New("invalid Avro reference")
				}
				root.Named[ref.Name] = v
			}
		}
		return nil
	}
	if err = visit(*root, 0); err != nil {
		return nil, err
	}
	return compileSchema(ctx, *root)
}

var registryClients sync.Map // a CA's PEM -> *http.Client, whose connections are used again

// registryClient trusts the public CAs and the one given for the registry ("": none). A redirect
// is not followed: it would take the login elsewhere.
func registryClient(ca string) (*http.Client, error) {
	if c, ok := registryClients.Load(ca); ok {
		return c.(*http.Client), nil
	}
	pool, err := x509.SystemCertPool()
	if err != nil {
		pool = x509.NewCertPool()
	}
	if ca != "" && !pool.AppendCertsFromPEM([]byte(ca)) {
		return nil, errors.New("invalid Schema Registry CA PEM")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	c := &http.Client{Transport: transport, Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	registryClients.Store(ca, c)
	return c, nil
}

func registryGet(ctx context.Context, addr string) (*schema, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", addr, nil)
	if err != nil {
		return nil, err
	}
	if user := os.Getenv("RIHTIM_REGISTRY_USER"); user != "" {
		req.SetBasicAuth(user, os.Getenv("RIHTIM_REGISTRY_PASSWORD"))
	}
	client, err := registryClient(os.Getenv("RIHTIM_REGISTRY_CA"))
	if err != nil {
		return nil, err
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, fmt.Errorf("registry returned %d", res.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, 1<<20+1))
	if err != nil {
		return nil, err
	}
	var s schema
	if len(b) > 1<<20 || json.Unmarshal(b, &s) != nil || s.Schema == "" {
		return nil, errors.New("invalid or oversized schema")
	}
	return &s, nil
}

// Decoding is opt-in and preserves the original bytes on every path.
func decodePage(ctx context.Context, p *page) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	base := os.Getenv("RIHTIM_REGISTRY")
	cache := map[uint32]decoder{}
	budget := 4 << 20
	decode := func(raw []byte) (string, error) {
		id := binary.BigEndian.Uint32(raw[1:5])
		if base == "" || budget <= 0 || ctx.Err() != nil {
			return "", errors.New("registry unavailable or page limit reached")
		}
		if len(raw) > 512<<10 {
			return "", errors.New("value exceeds schema decoding limit")
		}
		fn := cache[id]
		if fn == nil {
			var err error
			fn, err = fetchSchema(ctx, base, id)
			if err != nil {
				fn = func([]byte) (string, error) { return "", err }
			}
			cache[id] = fn
		}
		data, err := fn(raw[5:])
		if err != nil {
			return "", fmt.Errorf("schema %d: %w", id, err)
		}
		if len(data) > budget {
			return "", errors.New("decoded page limit reached")
		}
		budget -= len(data)
		return fmt.Sprintf("schema %d · %s", id, data), nil
	}
	framed := func(b []byte) bool { return len(b) >= 5 && b[0] == 0 }
	for i := range p.Records {
		r := &p.Records[i]
		// Keys are often plain text: only a framed key is looked up.
		if framed(r.Key) {
			var err error
			if r.KeyDecoded, err = decode(r.Key); err != nil {
				r.KeyError = err.Error()
			}
		}
		if r.Value == nil {
			continue
		}
		if !framed(r.Value) {
			r.DecodeError = "missing Confluent framing"
			continue
		}
		var err error
		if r.Decoded, err = decode(r.Value); err != nil {
			r.DecodeError = err.Error()
		}
	}
}
