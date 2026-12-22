package main

import (
	"fmt"
	"github.com/twmb/franz-go/pkg/kadm"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWriteGate(t *testing.T) {
	for _, tc := range []struct {
		enabled, header string
		want            int
	}{
		{"", "confirm", 403}, {"1", "", 403}, {"1", "confirm", 400},
	} {
		t.Setenv("RIHTIM_MANAGE", tc.enabled)
		r := httptest.NewRequest("POST", "/manage", strings.NewReader(`{"Action":"delete","Cluster":"lab","Topic":"sample","Confirm":"delete sample"}`))
		r.Header.Set("X-Rihtim-Agent", "token")
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Rihtim-Change", tc.header)
		w := httptest.NewRecorder()
		handler("token", nil, nil).ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Errorf("%+v: %d", tc, w.Code)
		}
	}
}

func TestExactResource(t *testing.T) {
	c := change{Cluster: "lab", Topic: "t", ID: "id", Action: "reset", Group: "example", Partition: 2, Confirm: "reset example/t/2"}
	if err := c.validate(); err != nil {
		t.Fatal(err)
	}
	c.Partition = 3
	if c.validate() == nil {
		t.Fatal("missed different partition")
	}
	for _, name := range []string{"*", "__consumer_offsets", ""} {
		c.Action = "delete"
		c.Topic = name
		c.Confirm = "delete " + name
		if c.validate() == nil {
			t.Fatal("unprotected topic", name)
		}
	}
}

func TestReferencedSchema(t *testing.T) {
	for _, tc := range []struct {
		kind, root, child string
		wire              []byte
	}{
		{"AVRO", `{"type":"record","name":"Outer","fields":[{"name":"obj","type":"Inner"}]}`, `{"type":"record","name":"Inner","fields":[{"name":"id","type":"int"}]}`, []byte{84}},
		{"PROTOBUF", `syntax="proto3"; import "Inner"; message Outer {Inner obj=1;}`, `syntax="proto3"; message Inner{int32 id=1;}`, []byte{0, 10, 2, 8, 42}},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/schemas/ids/7":
				fmt.Fprintf(w, `{"schemaType":%q,"schema":%q,"references":[{"name":"Inner","subject":"inner","version":2}]}`, tc.kind, tc.root)
			case "/subjects/inner/versions/2":
				fmt.Fprintf(w, `{"schemaType":%q,"schema":%q}`, tc.kind, tc.child)
			default:
				http.NotFound(w, r)
			}
		}))
		fn, e := fetchSchema(t.Context(), srv.URL, 7)
		srv.Close()
		if e != nil {
			t.Fatal(e)
		}
		value, e := fn(tc.wire)
		if e != nil || !strings.Contains(value, "42") {
			t.Fatalf("%s %s %v", tc.kind, value, e)
		}
	}
}

func TestAChangeIsDoneOnceItShows(t *testing.T) {
	id := kadm.TopicID{1}
	topic := func(leaders ...int32) kadm.TopicDetail {
		d := kadm.TopicDetail{ID: id, Partitions: kadm.PartitionDetails{}}
		for i, l := range leaders {
			d.Partitions[int32(i)] = kadm.PartitionDetail{Leader: l}
		}
		return d
	}
	for _, tc := range []struct {
		name   string
		c      change
		t      kadm.TopicDetail
		listed bool
		want   bool
	}{
		{"created, not listed", change{Action: "create", Partitions: 1}, kadm.TopicDetail{}, false, false},
		{"created, no leader", change{Action: "create", Partitions: 2}, topic(1, -1), true, false},
		{"created", change{Action: "create", Partitions: 2}, topic(1, 2), true, true},
		{"expanded, old count", change{Action: "expand", Partitions: 3}, topic(1, 2), true, false},
		{"expanded", change{Action: "expand", Partitions: 3}, topic(1, 2, 3), true, true},
		{"deleted, still listed", change{Action: "delete", ID: id.String()}, topic(1), true, false},
		{"deleted", change{Action: "delete", ID: id.String()}, kadm.TopicDetail{}, false, true},
		{"deleted and made again", change{Action: "delete", ID: kadm.TopicID{2}.String()}, topic(1), true, true},
	} {
		if got := tc.c.shows(tc.t, tc.listed); got != tc.want {
			t.Errorf("%s: %v", tc.name, got)
		}
	}
}
