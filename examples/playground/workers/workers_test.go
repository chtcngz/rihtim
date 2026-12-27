package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestLogPlan(t *testing.T) {
	p := logPlan{start: 120_000, perSecond: 100, max: 200_000}
	for _, c := range []struct{ have, add, drop int }{
		{0, 50_000, 0},
		{100_000, 20_000, 0},
		{120_000, 500, 0},
		{199_800, 500, 300},
		{200_000, 500, 500},
		{900_000, 500, 100_000}, // LOG_ROWS_MAX was lowered: dropped in steps
	} {
		if add, drop := p.next(c.have, 5); add != c.add || drop != c.drop {
			t.Errorf("at %d: add %d, drop %d; want %d and %d", c.have, add, drop, c.add, c.drop)
		}
	}
	if r, a, u := p.shares(1005); r+a+u != 1005 || r <= a || a <= u {
		t.Errorf("shares: %d %d %d", r, a, u)
	}
}

func TestPay(t *testing.T) {
	if p := pay(order{ID: 5, Total: 12.5}, 7, 7); !p.Succeeded || p.Reason != nil || p.OrderID != 5 || p.Amount != 12.5 {
		t.Errorf("paid: %+v", p)
	}
	if p := pay(order{ID: 5}, 6, 7); p.Succeeded || p.Reason == nil {
		t.Errorf("failed: %+v", p)
	}
}

func TestCutPageViewIsAnError(t *testing.T) {
	b, _ := json.Marshal(pageView{Page: "/cart", Customer: 3})
	if v, err := parseView(b); err != nil || v.Customer != 3 {
		t.Errorf("%+v %v", v, err)
	}
	if _, err := parseView(b[:len(b)/2]); err == nil {
		t.Error("half a message is read")
	}
}

func TestEnvInt(t *testing.T) {
	t.Setenv("N", "12")
	t.Setenv("BAD", "-3")
	if envInt("N", 1) != 12 || envInt("BAD", 1) != 1 || envInt("NOT_SET", 1) != 1 {
		t.Error("a number, a negative one, none")
	}
	if clampRate(-5) != 0 || clampRate(99999) != 1200 || clampRate(30) != 30 {
		t.Error("the rate keeps its limits")
	}
}

func TestScenarioRunsOnceAtATime(t *testing.T) {
	l := &lab{running: map[string]time.Time{}}
	over := make(chan bool)
	s := scenario{"test", 5, func(*lab, context.Context) error { <-over; return nil }}
	if !l.start(t.Context(), s) || l.start(t.Context(), s) {
		t.Fatal("the first starts, the second does not")
	}
	if left, ok := l.active()["test"]; !ok || left > 5 {
		t.Errorf("active: %v", l.active())
	}
	close(over)
	for end := time.Now().Add(2 * time.Second); len(l.active()) > 0; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("it does not end")
		}
	}
}

func TestLabAnswers(t *testing.T) {
	h := (&lab{running: map[string]time.Time{}}).routes(t.Context())
	for path, want := range map[string]int{"GET /fail": 500, "GET /slow?ms=1": 200, "POST /scenarios/none": 404, "GET /health": 200} {
		method, url, _ := strings.Cut(path, " ")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(method, url, nil))
		if w.Code != want {
			t.Errorf("%s: %d, want %d", path, w.Code, want)
		}
	}
}

func TestVisitOrdersWhatItFound(t *testing.T) {
	ordered := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			var in struct {
				Items []struct{ ProductID, Quantity int }
			}
			if json.NewDecoder(r.Body).Decode(&in) != nil || len(in.Items) == 0 {
				t.Error("an order without items")
			}
			ordered++
		}
	}))
	defer srv.Close()
	shop := &shopClient{srv.URL, srv.Client()}
	shop.visit(t.Context(), 1)
	if ordered != 1 {
		t.Errorf("%d orders", ordered)
	}
}

func TestGrow(t *testing.T) {
	n := int64(0)
	up := func() (int64, error) { n++; return n, nil }
	still := func() (int64, error) { return 7, nil }
	broken := func() (int64, error) { return 0, errors.New("refused") }
	type m = map[string]func() (int64, error)
	if err := grow(t.Context(), m{"up": up}, time.Second, time.Millisecond); err != nil {
		t.Error(err)
	}
	err := grow(t.Context(), m{"up": up, "still": still, "broken": broken}, 20*time.Millisecond, time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "still:stays at 7") || !strings.Contains(err.Error(), "broken:refused") || strings.Contains(err.Error(), "up:") {
		t.Errorf("got %v", err)
	}
}
