package browser

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"slices"
	"strings"
	"testing"
)

type site map[string]Answer

func (s site) get(_ context.Context, path string, h http.Header) (Answer, error) {
	a, ok := s[path+"|"+h.Get("Accept-Encoding")]
	if !ok {
		a, ok = s[path]
	}
	if !ok {
		a, ok = s["*"]
	}
	if !ok {
		return Answer{Status: 404, Header: http.Header{}}, nil
	}
	return a, nil
}

func answer(body string, header ...string) Answer {
	h := http.Header{}
	for i := 0; i < len(header); i += 2 {
		h.Set(header[i], header[i+1])
	}
	return Answer{200, h, []byte(body)}
}

const checkedPage = `<!doctype html><script type="module" crossorigin src="/shop/assets/index-BkOuriRG.js"></script><link rel="modulepreload" href="/shop/assets/vendor-Ab12Cd34.js"><script src="https://cdn.example/x.js"></script>`

func look(t *testing.T, c Checked) map[string]Check {
	t.Helper()
	got, err := Look(t.Context(), c)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]Check{}
	for _, x := range got.List {
		out[x.Kind] = x
	}
	return out
}

func TestWhatIsWrongWithABuild(t *testing.T) {
	s := site{
		"/shop/":                           answer(checkedPage, "Server", "nginx/1.27", "Cache-Control", "public, max-age=3600"),
		"/shop/assets/index-BkOuriRG.js":   answer(`fetch("http://localhost:3000/api/x");fetch("http://localhost:8080/api");history.pushState({},"");import("./Late-Zz11Yy22.js");"http://localhost"` + strings.Repeat("a b c ", 20000)),
		"/shop/assets/vendor-Ab12Cd34.js":  answer("1", "Cache-Control", "public, max-age=31536000, immutable"),
		"/shop/assets/Late-Zz11Yy22.js":    answer(`const u="https://api.example/v1"`),
		"/shop/assets/index-BkOuriRG.js.x": answer(""),
	}
	c := Checked{Page: "/shop/", Framework: "Vue", Own: "localhost:8080", Get: s.get,
		Env: map[string]string{"VITE_API": "https://api.example/v1/", "VITE_KEY": "another-value", "VITE_ON": "true", "PATH": "/usr/bin:/bin"}}
	got := look(t, c)
	if x := got["env"]; x.OK || fmt.Sprint(x.Names) != "[VITE_KEY]" {
		t.Errorf("%+v", x)
	}
	if x := got["address"]; x.OK || fmt.Sprint(x.Names) != "[http://localhost:3000/api/x]" {
		t.Errorf("%+v", x)
	}
	if x := got["deep"]; x.OK || !x.Nginx {
		t.Errorf("%+v", x)
	}
	if x := got["compress"]; x.OK || x.Size < 120000 || x.Small == 0 || x.Small > x.Size/10 {
		t.Errorf("%+v", x)
	}
	if x := got["cache"]; x.OK || len(x.Names) != 2 || slices.Contains(x.Names, "/shop/assets/vendor-Ab12Cd34.js") {
		t.Errorf("%+v", x)
	}
	if x := got["stale"]; x.OK {
		t.Errorf("%+v", x)
	}

	// Compressed by the gateway is compressed; a framework that answers addresses itself is not asked for one.
	c.Outside = func(context.Context, string, http.Header) (Answer, error) {
		return answer("", "Content-Encoding", "gzip"), nil
	}
	c.Framework = "Next.js"
	got = look(t, c)
	if _, asked := got["deep"]; asked || !got["compress"].OK {
		t.Errorf("%+v", got)
	}
}

func TestAWellServedPageHasNothing(t *testing.T) {
	const keep = "max-age=31536000"
	script := `history.pushState({},"");"https://api.example/v1"` + strings.Repeat("a b c ", 20000)
	s := site{
		"/":                                  answer(strings.ReplaceAll(checkedPage, "/shop/", ""), "Cache-Control", "no-cache"),
		"*":                                  answer("<html>", "Content-Type", "text/html"), // its page for every address, a missing script's too
		"/assets/index-BkOuriRG.js":          answer(script, "Cache-Control", keep),
		"/assets/index-BkOuriRG.js|gzip, br": answer("z", "Content-Encoding", "br", "Cache-Control", keep),
	}
	got, err := Look(t.Context(), Checked{Page: "/", Env: map[string]string{"VITE_API": "https://api.example/v1"}, Get: s.get})
	if err != nil || got.Scripts != 1 || len(got.List) != 6 {
		t.Fatalf("%+v %v", got, err)
	}
	for _, x := range got.List {
		if !x.OK || x.Names == nil || x.Places == nil {
			t.Errorf("%+v", x)
		}
	}
}

func TestAnAddressHasItsPlaceInTheSource(t *testing.T) {
	// The first column of the second generated line is line 2 of src/pay.js, that of the third is a library's.
	s := site{
		"/":           answer(`<script src="/app.js"></script>`),
		"/app.js":     answer("//\n\"http://localhost:9/pay\"\n\"http://localhost:7/lib\"\n//# sourceMappingURL=app.js.map"),
		"/app.js.map": answer(`{"version":3,"sources":["src/pay.js","node_modules/x/i.js"],"sourcesContent":["one\ntwo","three"],"mappings":";AACA;ACDA"}`),
	}
	got := look(t, Checked{Page: "/", Get: s.get})["address"]
	if got.OK || fmt.Sprint(got.Names) != "[http://localhost:9/pay]" || len(got.Places) != 1 || got.Places[0].File != "src/pay.js" || got.Places[0].Line != 2 {
		t.Errorf("%+v", got)
	}
}

func TestADevServerAndNoAnswer(t *testing.T) {
	s := site{"/": answer(`<script type="module" src="/@vite/client"></script>`)}
	if got, err := Look(t.Context(), Checked{Page: "/", Get: s.get}); err != nil || !got.Dev || len(got.List) != 0 {
		t.Errorf("%+v %v", got, err)
	}
	var status *StatusError
	if _, err := Look(t.Context(), Checked{Page: "/x/", Get: s.get}); !errors.As(err, &status) || status.Status != 404 {
		t.Error(err)
	}
	none := func(context.Context, string, http.Header) (Answer, error) { return Answer{}, ErrUnreachable }
	if _, err := Look(t.Context(), Checked{Page: "/", Get: none}); !errors.Is(err, ErrUnreachable) {
		t.Error(err)
	}
}

func TestAnEndlessChainOfScriptsEnds(t *testing.T) {
	asked := 0
	get := func(_ context.Context, path string, _ http.Header) (Answer, error) {
		if asked++; path == "/" {
			return answer(`<script src="/a-00000000.js"></script>`), nil
		}
		return answer(fmt.Sprintf(`import("./b-%08d.js");import("./b-%08d.js")`, rand.IntN(1e8), rand.IntN(1e8))), nil
	}
	if got, err := Look(t.Context(), Checked{Page: "/", Get: get}); err != nil || got.Scripts != maxCheckedScripts || asked > 200 { // each has its map asked for too
		t.Error(got.Scripts, asked, err)
	}
}
