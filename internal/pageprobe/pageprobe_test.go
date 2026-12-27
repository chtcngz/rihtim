package pageprobe

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

const tag = `<script src="/shop/__rihtim/browser.js" data-to="/shop/__rihtim/browser"></script>`

func relay(t *testing.T, service http.HandlerFunc, tell func(Batch)) *httptest.Server {
	t.Helper()
	behind := httptest.NewServer(service)
	t.Cleanup(behind.Close)
	at, _ := url.Parse(behind.URL)
	front := httptest.NewServer(Handler(at, "/shop", tell))
	t.Cleanup(front.Close)
	return front
}

func ask(t *testing.T, method, address, body string, header map[string]string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(method, address, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := (&http.Client{Transport: &http.Transport{DisableCompression: true}}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, string(out)
}

var page1 = map[string]string{"Accept": "text/html,*/*", "Sec-Fetch-Dest": "document", "If-None-Match": `"1"`, "Accept-Encoding": "gzip"}

func TestThePageGetsTheScript(t *testing.T) {
	for in, want := range map[string]string{
		"<!doctype html><html lang=tr><head><title>x</title></head></html>": "<!doctype html><html lang=tr><head>" + tag + "<title>x</title></head></html>",
		"<HTML><HEAD class='a'><title>x</title>":                            "<HTML><HEAD class='a'>" + tag + "<title>x</title>",
		"<!doctype html>\n<html><body>no head</body></html>":                "<!doctype html>\n<html>" + tag + "<body>no head</body></html>",
		"<p>only this":                     tag + "<p>only this",
		"":                                 tag,
		"<header>is no head</header>":      tag + "<header>is no head</header>",
		strings.Repeat("a", 200_000) + "z": tag + strings.Repeat("a", 200_000) + "z",
	} {
		front := relay(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("If-None-Match") != "" || r.Header.Get("Accept-Encoding") != "" {
				t.Error("asked for less than the page:", r.Header)
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Content-Length", fmt.Sprint(len(in)))
			w.Header().Set("ETag", `"1"`)
			io.WriteString(w, in)
		}, nil)
		resp, got := ask(t, "GET", front.URL+"/orders", "", page1)
		if got != want {
			t.Errorf("%.80q: got %.200q", in, got)
		}
		if resp.Header.Get("ETag") != "" || resp.Header.Get("Cache-Control") != "no-store" {
			t.Error("the browser would keep it:", resp.Header)
		}
	}
}

func TestWhatIsNoPageIsLeftAlone(t *testing.T) {
	const html = "<html><head></head></html>"
	kind := "text/html"
	front := relay(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", kind)
		w.Header().Set("ETag", `"1"`)
		w.Header().Set("X-Got", r.Method+" "+r.URL.String()+" "+r.Host+" "+r.Header.Get("X-Forwarded-Proto")+" "+r.Header.Get("If-None-Match"))
		w.WriteHeader(http.StatusTeapot)
		io.WriteString(w, html)
	}, nil)
	for name, h := range map[string]map[string]string{
		"a script's request":     {"Accept": "text/html", "Sec-Fetch-Dest": "empty"},
		"no browser":             {"Accept": "*/*"},
		"a frame has the script": nil,
	} {
		if h == nil {
			if _, got := ask(t, "GET", front.URL+"/x", "", map[string]string{"Sec-Fetch-Dest": "iframe"}); !strings.Contains(got, tag) {
				t.Error(name, got)
			}
			continue
		}
		h["X-Forwarded-Proto"], h["If-None-Match"] = "https", `"1"`
		resp, got := ask(t, "GET", front.URL+"/x?a=%2F", "", h)
		if got != html || resp.StatusCode != http.StatusTeapot || resp.Header.Get("ETag") == "" {
			t.Errorf("%s: %d %q %v", name, resp.StatusCode, got, resp.Header)
		}
		if want := "GET /x?a=%2F " + strings.TrimPrefix(front.URL, "http://") + ` https "1"`; resp.Header.Get("X-Got") != want {
			t.Errorf("the service was asked %q, want %q", resp.Header.Get("X-Got"), want)
		}
	}
	if _, got := ask(t, "POST", front.URL+"/x", "a=1", map[string]string{"Accept": "text/html"}); got != html {
		t.Error("a form's answer:", got)
	}
	kind = "application/json"
	if _, got := ask(t, "GET", front.URL+"/x", "", page1); got != html {
		t.Error("not a page:", got)
	}
}

func TestScriptAllowedByNonce(t *testing.T) {
	front := relay(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Header().Set("Content-Security-Policy", `script-src 'nonce-a"b' 'strict-dynamic'`)
		io.WriteString(w, "<head>")
	}, nil)
	if _, got := ask(t, "GET", front.URL, "", page1); !strings.Contains(got, ` nonce="a&#34;b"></script>`) {
		t.Error(got)
	}
}

// A page that is sent piece by piece is shown piece by piece.
func TestAPageInPieces(t *testing.T) {
	next := make(chan struct{})
	front := relay(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		io.WriteString(w, "<html><he")
		w.(http.Flusher).Flush()
		io.WriteString(w, "ad>first")
		w.(http.Flusher).Flush()
		<-next
		io.WriteString(w, "second")
	}, nil)
	req, _ := http.NewRequest("GET", front.URL, nil)
	req.Header.Set("Accept", "text/html")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	want := "<html><head>" + tag + "first"
	buf := make([]byte, len(want))
	if _, err := io.ReadFull(resp.Body, buf); err != nil || string(buf) != want {
		t.Fatalf("%q %v", buf, err)
	}
	close(next)
	if rest, _ := io.ReadAll(resp.Body); string(rest) != "second" {
		t.Errorf("%q", rest)
	}
}

func TestReports(t *testing.T) {
	var told []Batch
	front := relay(t, func(http.ResponseWriter, *http.Request) { t.Error("the service was asked") }, func(b Batch) { told = append(told, b) })
	to := front.URL + "/shop/__rihtim/browser"
	const one = `{"origin":"http://localhost","page":"/shop","reports":[{"kind":"error","text":"x","count":2}]}`
	if resp, got := ask(t, "GET", to+".js", "", nil); resp.StatusCode != 200 || !strings.Contains(got, "__rihtim") || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/javascript") {
		t.Error("the script:", resp.Status, resp.Header)
	}
	many, _ := json.Marshal(Batch{Reports: make([]Report, 65)})
	for _, tc := range []struct {
		method, body, site string
		want               int
	}{
		{"POST", one, "same-origin", 204}, {"POST", one, "", 204}, {"POST", one, "cross-site", 403}, {"POST", one, "same-site", 403}, {"GET", "", "same-origin", 403},
		{"POST", "{", "", 400}, {"POST", string(many), "", 400}, {"POST", `{"page":"` + strings.Repeat("a", maxReport) + `"}`, "", 400},
	} {
		if resp, _ := ask(t, tc.method, to, tc.body, map[string]string{"Sec-Fetch-Site": tc.site}); resp.StatusCode != tc.want {
			t.Errorf("%s %.40s from %q: %s", tc.method, tc.body, tc.site, resp.Status)
		}
	}
	if len(told) != 2 || told[0].Page != "/shop" || told[0].Reports[0].Count != 2 {
		t.Errorf("%+v", told)
	}
}

// The page's own service worker would show it from its store, without the script.
func TestServiceWorkerIsStoodInFor(t *testing.T) {
	front := relay(t, func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "its own") }, nil)
	if _, got := ask(t, "GET", front.URL+"/sw.js", "", map[string]string{"Service-Worker": "script"}); got != worker {
		t.Error(got)
	}
	if _, got := ask(t, "GET", front.URL+"/sw.js", "", nil); got != "its own" {
		t.Error(got)
	}
}

func TestAServiceThatIsGone(t *testing.T) {
	front := httptest.NewServer(Handler(&url.URL{Scheme: "http", Host: "127.0.0.1:1"}, "", nil))
	defer front.Close()
	if resp, _ := ask(t, "GET", front.URL, "", page1); resp.StatusCode != http.StatusBadGateway {
		t.Error(resp.Status)
	}
}

// It says where it listens, a line for each batch, and goes on for a moment after its input ends: the
// gateway still leads to it.
func TestRun(t *testing.T) {
	old := linger
	linger = 300 * time.Millisecond
	defer func() { linger = old }()
	behind := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "hello") }))
	defer behind.Close()
	in, end := io.Pipe()
	out, w := io.Pipe()
	ended := make(chan error, 1)
	go func() {
		ended <- run(in, w, strings.TrimPrefix(behind.URL, "http://"), "/shop", "127.0.0.1:0")
		w.Close()
	}()
	lines := bufio.NewReader(out)
	first, err := lines.ReadString('\n')
	at, ok := strings.CutPrefix(strings.TrimSpace(first), Hello+" ")
	if err != nil || !ok {
		t.Fatal(first, err)
	}
	got := make(chan string)
	go func() { l, _ := lines.ReadString('\n'); got <- l }()
	ask(t, "POST", "http://"+at+"/__rihtim/browser", `{"page":"/a","reports":[]}`, nil)
	var b Batch
	if l := <-got; json.Unmarshal([]byte(l), &b) != nil || b.Page != "/a" {
		t.Error(l)
	}
	end.Close()
	if _, body := ask(t, "GET", "http://"+at, "", nil); body != "hello" {
		t.Error("gone at once:", body)
	}
	select {
	case err := <-ended:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(5 * time.Second):
		t.Error("it goes on")
	}
	if err := run(strings.NewReader(""), io.Discard, "no port", "", "127.0.0.1:0"); err == nil {
		t.Error("a target without a port")
	}
}
