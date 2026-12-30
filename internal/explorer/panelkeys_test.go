package explorer

import (
	"compress/gzip"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// panelFor is the proxy handler of a session whose tool is h.
func panelFor(t *testing.T, h http.HandlerFunc) *httptest.Server {
	t.Helper()
	tool := httptest.NewServer(h)
	t.Cleanup(tool.Close)
	u, _ := url.Parse(tool.URL)
	jar, _ := cookiejar.New(nil)
	front := httptest.NewServer(newReverseProxy(&session{upstream: u, basePath: proxyPrefix + "x.mac", jar: jar}))
	t.Cleanup(front.Close)
	return front
}

func TestPanelKeysAreInTheToolsPage(t *testing.T) {
	const tag = `<script src="/api/explorer-proxy/x.mac/__rihtim/panelkeys.js"></script>`
	const html = "text/html; charset=utf-8"
	page := map[string]string{"Accept": "text/html,*/*", "Accept-Encoding": "gzip, br"}
	big := "<html><head></head>" + strings.Repeat("x", maxPanelPage) + "</html>"
	cases := []struct {
		name, ctype, body, want string
		hdr                     map[string]string
	}{
		{"page", html, "<html><head><script>1</script></head>ş</html>", "<html><head>" + tag + "<script>1</script></head>ş</html>", page},
		{"head with attributes", html, `<HEAD lang="en"><title>a</title>`, `<HEAD lang="en">` + tag + `<title>a</title>`, page},
		{"head tag left out", html, `<!doctype html><html lang="en"><meta charset="utf-8">`, `<!doctype html><html lang="en">` + tag + `<meta charset="utf-8">`, page},
		{"html tag left out", html, "<!DOCTYPE html>\n<title>a</title>", "<!DOCTYPE html>" + tag + "\n<title>a</title>", page},
		{"part of a page", html, "<header>a</header>", "<header>a</header>", page},
		{"too large", html, big, big, page},
		{"script", "text/javascript", "'<head>'", "'<head>'", page},
		{"data of the tool", html, "<head>", "<head>", map[string]string{"Accept": "*/*"}},
	}
	for _, c := range cases {
		front := panelFor(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", c.ctype)
			if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
				w.Header().Set("Content-Encoding", "gzip")
				z := gzip.NewWriter(w)
				fmt.Fprint(z, c.body)
				z.Close()
				return
			}
			fmt.Fprint(w, c.body)
		})
		// The test's client must not unpack by itself what the browser would be sent.
		resp := do(t, "GET", front.URL+proxyPrefix+"x.mac/", c.hdr)
		body, err := io.ReadAll(resp.Body)
		if err != nil || string(body) != c.want {
			t.Errorf("%s: %d bytes %.200q (%v), want %.200q", c.name, len(body), body, err, c.want)
		}
	}
}

func TestPanelKeysScriptIsServedToTheSessionOnly(t *testing.T) {
	m, _ := newTestManager(t)
	s := openReady(t, m)
	u, _ := url.Parse(s.URL)
	base := "http://" + u.Host + strings.TrimSuffix(u.Path, "/")
	resp := do(t, "GET", base+panelKeysPath, map[string]string{"Sec-Fetch-Site": "same-origin"})
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || string(body) != string(panelScript) || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/javascript") {
		t.Fatalf("script: %d %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	if resp = do(t, "GET", base+"0"+panelKeysPath, nil); resp.StatusCode != http.StatusForbidden {
		t.Errorf("a wrong path got %d", resp.StatusCode)
	}
	if resp = do(t, "GET", base+panelKeysPath, map[string]string{"Sec-Fetch-Site": "cross-site", "Sec-Fetch-Mode": "no-cors"}); resp.StatusCode != http.StatusForbidden {
		t.Errorf("another site got %d", resp.StatusCode)
	}
}

// The mascot's script comes in the same answer as the keys' one, after it, each its own whole: the page gets one tag.
func TestPanelScriptHasTheKeysAndTheMascot(t *testing.T) {
	body := string(panelScript)
	keys, pet := strings.Index(body, string(panelKeysJS)), strings.Index(body, string(panelPetJS))
	if keys != 0 || pet <= len(panelKeysJS) || !strings.Contains(body[:max(pet, 0)], "__rihtimStand = ") {
		t.Fatalf("keys at %d, mascot at %d, %d bytes", keys, pet, len(body))
	}
	for _, want := range []string{`"rihtim-pet-on"`, `"rihtim-pet-off"`, `"rihtim-pet-ask"`, "pointermove", "removeEventListener"} {
		if !strings.Contains(string(panelPetJS), want) {
			t.Errorf("panelpet.js has no %s", want)
		}
	}
}
