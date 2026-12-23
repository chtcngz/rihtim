package natsstudio

import (
	"fmt"
	"testing"

	"github.com/nats-io/nats.go"
)

func TestCovers(t *testing.T) {
	for _, c := range []struct {
		filter, sub string
		want        bool
	}{
		{">", "a.b", true}, {"a.>", "a.>", true}, {"a.>", "a.b.*", true}, {"a.*", "a.b", true}, {"a.*", "a.*", true}, {"a.b", "a.b", true},
		{"a.b.>", "a.>", false}, {"a.b", "a.*", false}, {"a.*", "a.>", false}, {"a.>", "a", false}, {"*.b", "a.c", false}, {"a.*.c", "a.b", false},
	} {
		if got := covers(c.filter, c.sub); got != c.want {
			t.Errorf("covers(%q, %q) = %v", c.filter, c.sub, got)
		}
	}
}

// Only a listing of everything is turned down, and only on a crowded stream.
func TestCrowdedStreamIsSpared(t *testing.T) {
	old := maxSubjects
	maxSubjects = 10
	defer func() { maxSubjects = old }()
	port, _, j := local(t, "-js")
	for name, sub := range map[string]string{"S": "s.>", "KV_big": "$KV.big.>", "KV_small": "$KV.small.>"} {
		if _, e := j.AddStream(&nats.StreamConfig{Name: name, Subjects: []string{sub}, Storage: nats.MemoryStorage}); e != nil {
			t.Fatal(e)
		}
	}
	for i := 0; i < 11; i++ {
		for _, sub := range []string{"s.%d.a", "$KV.big.%d"} {
			if _, e := j.Publish(fmt.Sprintf(sub, i), nil); e != nil {
				t.Fatal(e)
			}
		}
	}
	if _, e := j.Publish("$KV.small.k", nil); e != nil {
		t.Fatal(e)
	}
	m, s := session1(t, Profile{Port: port})
	for _, c := range []struct {
		Command
		want error
	}{
		{Command{Op: "subjects", Stream: "S"}, crowded},
		{Command{Op: "subjects", Stream: "S", Subject: "s.>"}, crowded},
		{Command{Op: "subjects", Stream: "S", Subject: "s.3.>"}, nil},
		{Command{Op: "keys", Stream: "big"}, crowded},
		{Command{Op: "key", Stream: "big", Name: "3"}, nil},
		{Command{Op: "keys", Stream: "small"}, nil},
	} {
		if _, e := m.Run(s.ID, c.Command); e != c.want {
			t.Errorf("%+v: %v, want %v", c.Command, e, c.want)
		}
	}
}
