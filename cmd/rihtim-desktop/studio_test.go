package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/chtcngz/rihtim/internal/docker"
)

const studioLine = `2026-01-01T10:00:00Z {"StartUTC":"2026-01-01T13:00:00+03:00","RequestMethod":"GET","RequestPath":"/users?token=SECRET","request_Authorization":"SECRET","ServiceURL":"SECRET","Duration":1500000,"DownstreamStatus":401,"OriginStatus":200}`

func TestStudioSample(t *testing.T) {
	s := studioSample(strings.Repeat(studioLine+"\n", 2) + "broken\n{}\n" + strings.Replace(studioLine, "1500000", "null", 1) + "\n" + strings.Replace(studioLine, "401", "0", 1))
	if s.Skipped != 4 || len(s.Requests) != 2 {
		t.Fatal(s)
	}
	r := s.Requests[0]
	if r.DurationMS != 1.5 || r.DownstreamStatus != 401 || r.OriginStatus != 200 || r.StartUTC.Hour() != 10 || r.RequestPath != "/users" {
		t.Fatal(r)
	}
	b, err := json.Marshal(s)
	if err != nil || strings.Contains(string(b), "SECRET") {
		t.Fatal("unexpected sensitive data or marshal error")
	}
}

func TestStudioGateway(t *testing.T) {
	c := docker.Container{Project: "a", Service: "gw", ID: "1", State: "running"}
	other := c
	other.Project = "b"
	oneoff := c
	oneoff.Labels = map[string]string{"com.docker.compose.oneoff": "True"}
	if id, err := studioGateway([]docker.Container{other, c, oneoff}, "a", "gw"); err != nil || id != "1" {
		t.Fatal(id, err)
	}
	for _, cs := range [][]docker.Container{{c, c}, {other}, {oneoff}} {
		if _, err := studioGateway(cs, "a", "gw"); err == nil {
			t.Fatal(cs)
		}
	}
}

func BenchmarkStudioSample(b *testing.B) {
	logs := strings.Repeat(studioLine+"\n", 200)
	b.ReportAllocs()
	for b.Loop() {
		studioSample(logs)
	}
}
