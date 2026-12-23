package lab

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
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
	Responses             map[string]string
	Method, Path, Summary string
	Parameters            []Parameter
}
type Spec struct {
	Path       string
	Operations []Endpoint
}

var methods = []string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"}

func Call(ctx context.Context, port int, r Request) (Response, error) {
	return call(ctx, port, r, nil)
}
func call(ctx context.Context, port int, r Request, tlsConfig *tls.Config) (Response, error) {
	if port < 1 || port > 65535 || !slices.Contains(methods, r.Method) || !strings.HasPrefix(r.Path, "/") || strings.HasPrefix(r.Path, "//") || strings.ContainsAny(r.Path, "\\#\r\n{}") || len(r.Path) > 8192 || len(r.Body) > 1<<20 || len(r.Token) > 8192 || strings.ContainsAny(r.Token, "\r\n") {
		return Response{}, errors.New("invalid method, path, token or request size")
	}
	if _, err := url.ParseRequestURI(r.Path); err != nil {
		return Response{}, errors.New("invalid request path")
	}
	scheme := "http"
	if r.HTTPS {
		scheme = "https"
	}
	target := fmt.Sprintf("%s://127.0.0.1:%d%s", scheme, port, r.Path)
	req, err := http.NewRequestWithContext(ctx, r.Method, target, strings.NewReader(r.Body))
	if err != nil {
		return Response{}, errors.New("invalid request")
	}
	if r.Body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if r.Token != "" {
		req.Header.Set("Authorization", "Bearer "+r.Token)
	}
	if len(r.Headers) > 32 {
		return Response{}, errors.New("too many headers")
	}
	seenHeaders := map[string]bool{}
	for name, value := range r.Headers {
		k := http.CanonicalHeaderKey(name)
		if seenHeaders[k] {
			return Response{}, errors.New("duplicate header name")
		}
		seenHeaders[k] = true
		if (!strings.HasPrefix(k, "X-") && k != "Accept" && k != "Content-Type" && k != "If-Match" && k != "If-None-Match" && k != "Idempotency-Key") || len(k) > 128 || len(value) > 4096 || strings.ContainsAny(value, "\r\n") {
			return Response{}, errors.New("unsupported request header")
		}
		req.Header.Set(k, value)
	}
	client := http.Client{Timeout: 8 * time.Second, Transport: &http.Transport{TLSClientConfig: tlsConfig, DisableKeepAlives: true, MaxResponseHeaderBytes: 65536}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return Response{}, errors.New("local HTTP request failed or timed out")
	}
	defer res.Body.Close()
	const limit = 2 << 20
	data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || len(data) > limit || !utf8.Valid(data) {
		return Response{}, errors.New("incomplete, binary or oversized response (2 MiB limit)")
	}
	return Response{res.StatusCode, string(data)}, nil
}

func Discover(ctx context.Context, port int) (Spec, error) {
	return DiscoverWith(ctx, port, false)
}

func DiscoverWith(ctx context.Context, port int, https bool) (Spec, error) {
	for _, path := range []string{"/v3/api-docs", "/openapi.json", "/swagger.json", "/v2/api-docs"} {
		res, err := Call(ctx, port, Request{Method: "GET", Path: path, HTTPS: https})
		if err != nil || res.Status != 200 {
			continue
		}
		var doc struct {
			OpenAPI, Swagger, BasePath string
			Paths                      map[string]map[string]json.RawMessage
		}
		if json.Unmarshal([]byte(res.Body), &doc) != nil || doc.Paths == nil {
			continue
		}
		base := ""
		if doc.Swagger == "2.0" {
			base = strings.TrimSuffix(doc.BasePath, "/")
		} else if !strings.HasPrefix(doc.OpenAPI, "3.") {
			continue
		}
		out := Spec{path, []Endpoint{}}
		expanded, e := expandPaths(res.Body)
		if e != nil {
			return Spec{}, e
		}
		doc.Paths = nil
		if json.Unmarshal(expanded, &doc.Paths) != nil {
			return Spec{}, errors.New("invalid resolved paths")
		}
		for p, ops := range doc.Paths {
			if !strings.HasPrefix(p, "/") {
				continue
			}
			for _, method := range methods {
				raw, ok := ops[strings.ToLower(method)]
				if !ok {
					continue
				}
				var op *struct {
					Summary     string
					Parameters  []Parameter
					RequestBody bodySchema
					Responses   map[string]struct {
						Schema  json.RawMessage
						Content map[string]mediaSchema
					}
				}
				if json.Unmarshal(raw, &op) != nil || op == nil {
					return Spec{}, errors.New("invalid OpenAPI operation")
				}
				var shared []Parameter
				if raw, ok := ops["parameters"]; ok && json.Unmarshal(raw, &shared) != nil {
					return Spec{}, errors.New("invalid OpenAPI parameters")
				}
				var params []Parameter
				body := schemaText(nil, op.RequestBody)
				responses := map[string]string{}
				for code, resp := range op.Responses {
					responses[code] = schemaText(resp.Schema, bodySchema{resp.Content})
				}
				seen := map[string]bool{}
				for _, v := range append(op.Parameters, shared...) {
					if v.In == "body" && body == "" {
						body = string(v.Schema)
					}
					key := v.In + "\x00" + v.Name
					if v.Name == "" || seen[key] || (v.In != "path" && v.In != "query" && v.In != "header") {
						continue
					}
					seen[key] = true
					params = append(params, v)
				}
				out.Operations = append(out.Operations, Endpoint{Method: method, Path: base + p, Summary: op.Summary, Parameters: params, BodySchema: body, Responses: responses})
			}
		}
		slices.SortFunc(out.Operations, func(a, b Endpoint) int {
			if a.Path == b.Path {
				return strings.Compare(a.Method, b.Method)
			}
			return strings.Compare(a.Path, b.Path)
		})
		return out, nil
	}
	return Spec{}, errors.New("no supported OpenAPI JSON found on this local HTTP port")
}
