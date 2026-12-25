package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/explorer"
	"github.com/chtcngz/rihtim/internal/natsstudio"
)

func TestNATSCandidates(t *testing.T) {
	ports := []docker.Port{
		{Host: "127.0.0.1", Protocol: "tcp", Private: 4222, Public: 5244},
		{Host: "0.0.0.0", Protocol: "tcp", Private: 4222, Public: 5244},
		{Host: "192.0.2.4", Protocol: "tcp", Private: 4222, Public: 4222},
		{Host: "127.0.0.1", Protocol: "udp", Private: 4222, Public: 5111},
		{Protocol: "tcp", Private: 8222, Public: 8222},
		{Protocol: "tcp", Private: 4222},
	}
	got := natsCandidates([]docker.Container{
		{Name: "old", State: "exited", Ports: ports},
		{ID: "c1", Project: "dev", Name: "broker", State: "running", Ports: ports},
		{ID: "c2", Name: "inner", Image: "nats:2", State: "running"},
		{ID: "c3", Name: "web", Image: "nginx", State: "running"},
	}, "dev")
	if len(got) != 2 || got[1] != (NATSCandidate{Name: "inner", ID: "c2"}) || got[0].Port != 5244 || got[0].Name != "dev / broker" || got[0].ID != "c1" || !got[0].Workspace {
		t.Fatal(got)
	}
}

// The file holds exactly the message's bytes and never replaces another file.
func TestNATSSaveNew(t *testing.T) {
	path := filepath.Join(t.TempDir(), "payload.bin")
	var all []byte
	for i := 0; i < 256; i++ {
		all = append(all, byte(i))
	}
	all = append(all, "\r\n\n\x00 18446744073709551615"...)
	if err := saveNew(path, all); err != nil {
		t.Fatal(err)
	}
	if err := saveNew(path, []byte("other")); err == nil {
		t.Fatal("existing file replaced")
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, all) {
		t.Fatal("bytes changed", err)
	}
}

// A port on a remote engine is not on this computer. Offering it as 127.0.0.1
// could lead to another server that happens to listen there.
func TestNATSCandidatesOnlyOfThisComputer(t *testing.T) {
	a, asked := engineApp(t, map[string]reply{"GET /containers/json": {200, `[{"Id":"c1","Names":["/bus"],"Image":"nats:2","State":"running"}]`}})
	if got := a.NATSCandidates(); len(got) != 1 || got[0].ID != "c1" {
		t.Fatal("this computer's engine over TCP", got, asked())
	}
	c, err := a.contexts.Upsert(docker.DockerContext{Name: "far", Host: "tcp://192.0.2.1:2375", Type: docker.ContextTCP})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.contexts.Switch(c.ID); err != nil {
		t.Fatal(err)
	}
	if got := a.NATSCandidates(); got != nil {
		t.Fatal("offered ports of a remote engine", got)
	}
	if _, err := a.NATSOpenIn("c1", true, natsstudio.Profile{}); err == nil || err.Error() != "changed" {
		t.Fatal("opened on a remote engine", err)
	}
}

// Nothing is sent where the container is not the one that was shown, or has stopped.
func TestNATSOpenInChanged(t *testing.T) {
	for name, body := range map[string]string{
		"gone":    `[]`,
		"stopped": `[{"Id":"c1","Names":["/bus"],"Image":"nats:2","State":"exited"}]`,
		"another": `[{"Id":"c12","Names":["/bus"],"Image":"nats:2","State":"running"}]`,
	} {
		a, _ := engineApp(t, map[string]reply{"GET /containers/json": {200, body}})
		if _, err := a.NATSOpenIn("c1", true, natsstudio.Profile{}); err == nil || err.Error() != "changed" {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Each login found is tried until one is let in, an anonymous connection last; nothing else than a
// refused login goes on, nothing typed is mixed in, and one refused is not tried on the next opening.
func TestNATSOpenFound(t *testing.T) {
	logins := []explorer.Credential{{User: "a", Password: "1"}, {Token: "t"}, {Creds: "c"}}
	cases := []struct {
		answers []string // one for each try, "" lets in
		want    string
		again   int // tries of the next opening
	}{
		{[]string{"auth", ""}, "", 3},
		{[]string{"auth", "auth", "auth", ""}, "", 1},
		{[]string{"auth", "auth", "auth", "auth"}, "auth", 1},
		{[]string{"connection"}, "connection", 4},
	}
	for _, c := range cases {
		var refusals explorer.Refusals
		var tried []string
		open := func(p natsstudio.Profile) (natsstudio.Connection, error) {
			if p.Creds != "" {
				t.Errorf("%v: a typed login was sent", c.answers)
			}
			tried = append(tried, p.User+p.Password+p.Token+p.CredsText)
			if n := len(tried) - 1; n >= len(c.answers) {
				return natsstudio.Connection{}, errors.New("auth")
			} else if e := c.answers[n]; e != "" {
				return natsstudio.Connection{}, errors.New(e)
			}
			return natsstudio.Connection{ID: "x"}, nil
		}
		profile := natsstudio.Profile{Host: "127.0.0.1", Port: 4222, User: "typed", Creds: "x"}
		conn, err := natsOpenFound(profile, "c1", logins, &refusals, open)
		if (err == nil) != (c.want == "") || err != nil && err.Error() != c.want || (err == nil) != (conn.ID == "x") {
			t.Errorf("%v: %v", c.answers, err)
		}
		if want := []string{"a1", "t", "c", ""}[:len(c.answers)]; !slices.Equal(tried, want) {
			t.Errorf("%v: tried %q", c.answers, tried)
		}
		tried, c.answers = nil, nil
		if _, err = natsOpenFound(profile, "c1", logins, &refusals, open); err == nil || len(tried) != c.again {
			t.Errorf("again: %q", tried)
		}
	}
}
