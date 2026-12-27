package browser

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/pageprobe"
)

const origin = "http://localhost:8080"

// problems reads the scripts from testdata, as the service at /assets would give them.
func problems(t *testing.T) (*Problems, *[]string) {
	asked := &[]string{}
	p := NewProblems(func(_ context.Context, path string) ([]byte, error) {
		*asked = append(*asked, path)
		if name, ok := strings.CutPrefix(path, "/assets/vite.js"); ok {
			return testdata(t, "vite.js"+name), nil
		}
		return nil, errors.New("404")
	})
	return p, asked
}

func batch(r ...pageprobe.Report) pageprobe.Batch {
	return pageprobe.Batch{Origin: origin, Page: "/shop", Reports: r}
}

func stack(columns ...int) string {
	s := "TypeError: x"
	for _, c := range columns {
		s += fmt.Sprintf("\n    at c (%s/assets/vite.js:1:%d)", origin, c)
	}
	return s
}

func texts(p *Problems) (out []string) {
	for _, x := range p.Seen().Problems {
		out = append(out, fmt.Sprintf("%s %s %s %d x%d", x.Kind, x.Text, x.URL, x.Status, x.Count))
	}
	return out
}

func TestAnErrorIsListedOnce(t *testing.T) {
	p, asked := problems(t)
	p.Add(t.Context(), batch(pageprobe.Report{Kind: "page"}, pageprobe.Report{Kind: "console", Text: "order 7 has no lines", Stack: stack(740, 844), Count: 3}))
	p.Add(t.Context(), batch(pageprobe.Report{Kind: "error", Text: "order 12 has no lines", Stack: stack(740, 844)}))
	p.Add(t.Context(), batch(pageprobe.Report{Kind: "error", Text: "order 12 has no lines", Stack: stack(844)}))
	seen := p.Seen()
	if len(seen.Problems) != 2 || seen.Pages != 1 || seen.NoMap {
		t.Fatalf("%+v", seen)
	}
	i := slices.IndexFunc(seen.Problems, func(x Problem) bool { return x.Count == 4 })
	if i < 0 {
		t.Fatalf("%+v", seen.Problems)
	}
	x := seen.Problems[i]
	if len(x.Places) != 2 || x.Places[0].File != "src/cart.js" || x.Places[0].Line != 3 || x.Places[1].File != "src/main.js" || x.Stack != "" || x.Page != "/shop" {
		t.Errorf("%+v", x)
	}
	if len(*asked) != 2 {
		t.Error("the script and its map are read once:", *asked)
	}
	p.Forget() // another build: read again
	p.Add(t.Context(), batch(pageprobe.Report{Kind: "error", Text: "order 1 has no lines", Stack: stack(740)}))
	if len(*asked) != 4 || len(p.Seen().Problems) != 2 {
		t.Error(*asked, texts(p))
	}
	p.Clear()
	if s := p.Seen(); s.Problems == nil || len(s.Problems) != 0 || s.Pages != 1 {
		t.Errorf("%+v", s)
	}
}

// With no map the script's own places are shown, and the page is told so. A list is never null: the
// screen goes through it.
func TestWithoutAMap(t *testing.T) {
	p, _ := problems(t)
	p.Add(t.Context(), batch(pageprobe.Report{Kind: "error", Text: "x", Stack: "at " + origin + "/assets/other.js:1:5"}, pageprobe.Report{Kind: "load", Text: "img", URL: origin + "/logo.png"}))
	s := p.Seen()
	if !s.NoMap || len(s.Problems) != 2 {
		t.Fatalf("%+v", s)
	}
	for _, x := range s.Problems {
		if x.Places == nil || x.Kind == "code" && x.Stack == "" {
			t.Errorf("%+v", x)
		}
	}
	// A script of another server is not asked for.
	p, asked := problems(t)
	p.Add(t.Context(), batch(pageprobe.Report{Kind: "error", Text: "x", Stack: "at https://cdn.example/assets/vite.js:1:740"}))
	if len(*asked) != 0 || p.Seen().NoMap {
		t.Error(*asked)
	}
}

func TestAServiceThatDidNotAnswerIsAskedAgain(t *testing.T) {
	down := true
	p := NewProblems(func(_ context.Context, path string) ([]byte, error) {
		if down {
			return nil, ErrUnreachable
		}
		return testdata(t, strings.TrimPrefix(path, "/assets/")), nil
	})
	r := pageprobe.Report{Kind: "error", Text: "x", Stack: stack(740)}
	p.Add(t.Context(), batch(r))
	down = false
	p.Add(t.Context(), batch(r))
	if s := p.Seen(); s.NoMap || s.Problems[0].Places == nil || !slices.ContainsFunc(s.Problems, func(x Problem) bool { return len(x.Places) == 1 }) {
		t.Errorf("%+v", s)
	}
}

func TestRequests(t *testing.T) {
	p, _ := problems(t)
	now := time.Now()
	p.now = func() time.Time { return now }
	get := func(url string, status, ms int) pageprobe.Report {
		return pageprobe.Report{Kind: "http", Method: "GET", URL: url, Status: status, MS: ms}
	}
	p.Add(t.Context(), batch(get(origin+"/api/orders/1", 404, 10), get(origin+"/api/orders/2", 404, 30), get(origin+"/api/orders/1", 500, 5),
		get(origin+"/api/users/3f2504e0-4f89-11d3-9a0c-0305e82c3301", 404, 1), get(origin+"/api/users/9f2504e0-4f89-11d3-9a0c-0305e82c33ff", 404, 1),
		get("http://localhost:9/pay", 0, 3)))
	// What the page's code says of the same requests is no news; an error of its own is.
	p.Add(t.Context(), batch(pageprobe.Report{Kind: "promise", Text: "TypeError: Failed to fetch"}, pageprobe.Report{Kind: "promise", Text: "AxiosError: Request failed with status code 404"},
		pageprobe.Report{Kind: "promise", Text: "AxiosError: Request failed with status code 403"}, pageprobe.Report{Kind: "?", Text: "unknown"}))
	got := texts(p)
	slices.Sort(got)
	want := []string{"code AxiosError: Request failed with status code 403  0 x1", "http  /api/orders/1 404 x2", "http  /api/orders/1 500 x1",
		"http  /api/users/3f2504e0-4f89-11d3-9a0c-0305e82c3301 404 x2", "http  http://localhost:9/pay 0 x1"}
	if !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
	if i := slices.IndexFunc(p.Seen().Problems, func(x Problem) bool { return x.Count == 2 && x.MS == 30 }); i < 0 {
		t.Error("the longest wait is kept")
	}
	now = now.Add(time.Minute)
	p.Add(t.Context(), batch(pageprobe.Report{Kind: "promise", Text: "TypeError: Failed to fetch"}))
	if len(p.Seen().Problems) != 6 {
		t.Error("long after a request it is an error by itself:", texts(p))
	}
}

func TestTheListHasAnEnd(t *testing.T) {
	p, _ := problems(t)
	now := time.Now()
	p.now = func() time.Time { now = now.Add(time.Second); return now }
	name := func(i int) string { return "error " + string(rune('a'+i%26)) + string(rune('a'+i/26)) }
	for i := range maxProblems + 5 {
		p.Add(t.Context(), batch(pageprobe.Report{Kind: "console", Text: name(i)}))
		p.Add(t.Context(), batch(pageprobe.Report{Kind: "console", Text: name(0)})) // still comes
	}
	got := texts(p)
	if len(got) != maxProblems || !strings.Contains(got[0], name(0)+" ") || strings.Contains(strings.Join(got, "\n"), name(1)+" ") {
		t.Error(len(got), got[0])
	}
}

func TestSpeedIsListedOnceWithItsWorst(t *testing.T) {
	p, _ := problems(t)
	slow := func(id, ms, wait int, text string) pageprobe.Report {
		return pageprobe.Report{Kind: "slow", Method: "GET", URL: fmt.Sprintf("%s/api/report/%d", origin, id), MS: ms, Wait: wait, Text: text}
	}
	p.Add(t.Context(), batch(slow(1, 700, 600, "db 500 ms"), slow(2, 1500, 1400, "db 1300 ms"), slow(3, 800, 100, "")))
	p.Add(t.Context(), batch(pageprobe.Report{Kind: "repeat", Method: "GET", URL: origin + "/stock/1.json", Times: 8, Distinct: 8, Stack: stack(740)}))
	p.Add(t.Context(), batch(pageprobe.Report{Kind: "repeat", Method: "GET", URL: origin + "/stock/9.json", Times: 5, Distinct: 5, Stack: stack(740)}))
	p.Add(t.Context(), batch(pageprobe.Report{Kind: "image", URL: origin + "/a1.jpg", Size: 9, Natural: "2400×1600", Shown: "120×80"}, pageprobe.Report{Kind: "image", URL: origin + "/a2.jpg"}))
	p.Add(t.Context(), batch(pageprobe.Report{Kind: "freeze", MS: 300, Stack: stack(740)}, pageprobe.Report{Kind: "freeze", MS: 900, Stack: stack(740)}, pageprobe.Report{Kind: "freeze", MS: 250, Stack: stack(844)}))
	got := map[string]Problem{}
	for _, x := range p.Seen().Problems {
		got[fmt.Sprintf("%s %s %d", x.Kind, x.URL, x.MS)] = x
	}
	if len(got) != 6 {
		t.Fatalf("%+v", got)
	}
	if x := got["slow /api/report/1 1500"]; x.Count != 3 || x.Wait != 1400 || x.Text != "db 1300 ms" {
		t.Errorf("%+v", x)
	}
	if x := got["repeat /stock/1.json 0"]; x.Count != 2 || x.Times != 8 || x.Distinct != 8 || len(x.Places) != 1 {
		t.Errorf("%+v", x)
	}
	if x := got["image /a1.jpg 0"]; x.Size != 9 || x.Natural != "2400×1600" || x.Shown != "120×80" {
		t.Errorf("%+v", x)
	}
	if x := got["freeze  900"]; x.Count != 2 || x.Places[0].File != "src/cart.js" {
		t.Errorf("%+v", x)
	}
}
