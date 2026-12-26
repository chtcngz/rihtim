package spring

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
)

func value(v float64) string {
	return fmt.Sprintf(`{"measurements":[{"statistic":"VALUE","value":%g}]}`, v)
}

func requests(count, total, longest float64, tags string) string {
	return fmt.Sprintf(`{"measurements":[{"statistic":"COUNT","value":%g},{"statistic":"TOTAL_TIME","value":%g},{"statistic":"MAX","value":%g}],"availableTags":[%s]}`, count, total, longest, tags)
}

func look(t *testing.T, b *boot) *Manager {
	t.Helper()
	m := &Manager{}
	t.Cleanup(m.Close)
	v, err := m.Look(t.Context(), Target{Key: "k"}, func() Way { return &fakeWay{ports: map[int]*httptest.Server{8080: serve(t, b)}} })
	if err != nil || v.State != Ready {
		t.Fatal(v.State, err)
	}
	return m
}

func TestOverview(t *testing.T) {
	b := newBoot()
	const uri = "/metrics/http.server.requests?tag=uri%3A"
	b.gives = map[string]string{
		"/health":  `{"status":"DOWN","components":{"db":{"components":{"b":{"status":"UP"},"a":{"status":"DOWN","details":{"error":"refused"}}}},"ping":{"status":"UP"}}}`,
		"/metrics": `{"names":["jvm.memory.used","jvm.memory.max","hikaricp.connections.active","hikaricp.connections.max","jvm.threads.live","application.started.time","jvm.info","http.server.requests"]}`,
		"/metrics/jvm.memory.used?tag=area%3Aheap":                          value(100),
		"/metrics/jvm.memory.max?tag=area%3Aheap":                           value(-1),
		"/metrics/hikaricp.connections.active":                              value(3),
		"/metrics/hikaricp.connections.max":                                 value(10),
		"/metrics/jvm.threads.live":                                         value(29),
		"/metrics/application.started.time":                                 value(12.3),
		"/metrics/jvm.info":                                                 `{"measurements":[],"availableTags":[{"tag":"version","values":["21.0.5+11"]}]}`,
		"/metrics/http.server.requests":                                     requests(12, 3, 1, `{"tag":"uri","values":["/a","/b/{id}","/actuator/health"]}`),
		uri + "%2Fa":                                                        requests(2, 1, .7, `{"tag":"method","values":["GET"]},{"tag":"outcome","values":["SUCCESS"]}`),
		uri + "%2Fb%2F%7Bid%7D":                                             requests(9, 9, 1, `{"tag":"method","values":["GET","POST"]},{"tag":"outcome","values":["SUCCESS","CLIENT_ERROR"]}`),
		uri + "%2Fb%2F%7Bid%7D&tag=method%3AGET":                            requests(8, 2, 1, `{"tag":"outcome","values":["SUCCESS","CLIENT_ERROR","SERVER_ERROR"]}`),
		uri + "%2Fb%2F%7Bid%7D&tag=method%3AGET&tag=outcome%3ACLIENT_ERROR": requests(3, 1, 1, ""),
		uri + "%2Fb%2F%7Bid%7D&tag=method%3AGET&tag=outcome%3ASERVER_ERROR": requests(1, 1, 1, ""),
		uri + "%2Fb%2F%7Bid%7D&tag=method%3APOST":                           requests(1, 7, 0, `{"tag":"outcome","values":["SUCCESS"]}`),
		"/scheduledtasks": `{"cron":[{"runnable":{"target":"x.Jobs.nightly"},"expression":"0 0 3 * * *","nextExecution":{"time":"2026-12-27T02:59:59.9Z"}}],
			"fixedDelay":[{"runnable":{"target":"x.Jobs.check"},"interval":60000,"lastExecution":{"status":"ERROR","time":"2026-12-26T17:05:14Z","exception":{"type":"E","message":"no"}}}]}`,
	}
	m := look(t, b)
	o, err := m.Overview(t.Context(), "k")
	if err != nil {
		t.Fatal(err)
	}
	if o.Health != "DOWN" || o.Slow || fmt.Sprint(o.Checks) != "[{db/a DOWN refused} {db/b UP } {ping UP }]" {
		t.Error(o.Health, o.Checks)
	}
	if *o.Heap != 100 || o.HeapMax != nil || *o.Connections != 3 || *o.Pool != 10 || o.Waiting != nil || *o.Threads != 29 || *o.Started != 12.3 || o.Java != "21.0.5+11" {
		t.Errorf("%+v", o)
	}
	if got := fmt.Sprint(o.Requests); got != "[{GET /b/{id} 8 0.25 1 4} {GET /a 2 0.5 0.7 0} {POST /b/{id} 1 7 0 0}]" || o.More != 0 {
		t.Error(got)
	}
	if len(o.Jobs) != 2 || o.Jobs[0].Every != 60000 || o.Jobs[0].Error != "E: no" || o.Jobs[0].Next != nil || o.Jobs[1].Cron != "0 0 3 * * *" || o.Jobs[1].Next == nil || o.Jobs[1].Last != nil {
		t.Errorf("%+v", o.Jobs)
	}
	for _, c := range b.calls {
		if strings.HasPrefix(c, "POST") {
			t.Error("reading changes nothing:", c)
		}
	}
	if _, err := m.Overview(t.Context(), "other"); err == nil {
		t.Error("a service that is not read yet")
	}
}

func TestOverviewOfLittle(t *testing.T) {
	b := newBoot()
	o, err := look(t, b).Overview(t.Context(), "k")
	if err != nil || o.Health != "UP" || o.Metrics || o.Checks == nil || o.Requests == nil || o.Jobs == nil {
		t.Errorf("%+v %v", o, err)
	}
}

// A check that hangs (its database is gone) keeps nothing else from being shown.
func TestOverviewHangingHealth(t *testing.T) {
	b := newBoot()
	b.gives = map[string]string{"/metrics": `{"names":["jvm.threads.live"]}`, "/metrics/jvm.threads.live": value(5)}
	m := look(t, b)
	b.mu.Lock()
	b.hangs = true
	b.mu.Unlock()
	o, err := m.Overview(t.Context(), "k")
	if err != nil || !o.Slow || o.Health != "" || o.Threads == nil {
		t.Errorf("%+v %v", o, err)
	}
}

func TestActuators(t *testing.T) {
	for _, c := range []struct {
		base, uri string
		want      bool
	}{
		{"/actuator", "/actuator", true}, {"/actuator", "/actuator/health", true}, {"/actuator", "/actuators", false},
		{"/shop/actuator", "/actuator/health", true}, {"/shop/actuator", "/shops", false}, {"", "/x", false},
	} {
		if got := actuators(c.base, c.uri); got != c.want {
			t.Errorf("actuators(%q, %q) = %v", c.base, c.uri, got)
		}
	}
}
