package browser

import (
	"context"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/pageprobe"
)

func TestASlowRequestHasTheQueryBehindIt(t *testing.T) {
	p, _ := problems(t)
	p.leads = func(path string) string {
		if path == "/api/report/7" || path == "/api/report/8" {
			return "api"
		}
		return ""
	}
	asked := make(chan time.Duration, 9)
	ms := int64(300)
	p.behind = func(_ context.Context, service string, since time.Time) *Behind {
		if service != "api" {
			t.Error(service)
		}
		defer func() { asked <- time.Since(since) }()
		return &Behind{DB: "db", Query: "select 1", MS: ms}
	}
	wait := func() {
		t.Helper()
		select {
		case d := <-asked:
			if d < 350*time.Millisecond || d > 2*time.Second {
				t.Error("since", d)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("the databases were not asked")
		}
		p.looks.Lock() // until it is kept
		p.looks.Unlock()
	}
	const url = origin + "/api/report/7?…"
	p.Add(t.Context(), batch(pageprobe.Report{Kind: "wait", Method: "GET", URL: origin + "/other", MS: 350}, pageprobe.Report{Kind: "wait", Method: "GET", URL: url, MS: 350}))
	wait()
	if len(p.Seen().Problems) != 0 {
		t.Fatal("a request that is waited for is no problem yet")
	}
	p.Add(t.Context(), batch(pageprobe.Report{Kind: "slow", Method: "GET", URL: url, MS: 900}))
	x := p.Seen().Problems[0]
	if x.Service != "api" || x.Behind == nil || x.Behind.MS != 300 {
		t.Fatalf("%+v", x)
	}
	// Told after the answer, and of another number: the longer one stays.
	ms = 700
	p.Add(t.Context(), batch(pageprobe.Report{Kind: "wait", Method: "GET", URL: origin + "/api/report/8?…", MS: 350}))
	wait()
	if l := p.Seen().Problems; len(l) != 1 || l[0].Behind.MS != 700 {
		t.Errorf("%+v", l)
	}
	p.Add(t.Context(), batch(pageprobe.Report{Kind: "http", Method: "GET", URL: url, Status: 500}))
	for _, x := range p.Seen().Problems {
		if x.Service != "api" {
			t.Errorf("%+v", x)
		}
	}
}

func TestTwoBuildsSideBySide(t *testing.T) {
	p, _ := problems(t)
	id, now := "a", time.Now()
	p.built = func(context.Context) string { return id }
	p.now = func() time.Time { now = now.Add(time.Second); return now }
	open := func(shown ...int) {
		for _, n := range shown {
			p.Add(t.Context(), batch(pageprobe.Report{Kind: "page"}, pageprobe.Report{Kind: "visit", Visit: &pageprobe.Visit{Shown: n, Load: n, Requests: 3}}))
		}
	}
	open(900, 100, 1000)
	p.Add(t.Context(), batch(pageprobe.Report{Kind: "error", Text: "x"}))
	p.Add(t.Context(), batch(pageprobe.Report{Kind: "visit"}, pageprobe.Report{Kind: "visit", Visit: &pageprobe.Visit{Shown: -1}}))
	s := p.Seen()
	if len(s.Visits) != 1 || s.Visits[0].Count != 3 || s.Visits[0].Now.Shown != 900 || s.Visits[0].Before != nil || s.Problems[0].Old {
		t.Fatalf("%+v", s)
	}
	id = "" // not known for a moment: nothing changes
	open(900)
	id = "b"
	open(400)
	s = p.Seen()
	if v := s.Visits[0]; v.Now.Shown != 400 || v.Before == nil || v.Before.Shown != 900 || !s.Problems[0].Old {
		t.Fatalf("%+v", s)
	}
	p.Add(t.Context(), batch(pageprobe.Report{Kind: "error", Text: "x"}))
	if p.Seen().Problems[0].Old {
		t.Error("it came again")
	}
}
