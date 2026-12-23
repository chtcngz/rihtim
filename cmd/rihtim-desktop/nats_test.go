package main

import (
	"bytes"
	"errors"
	"github.com/chtcngz/rihtim/internal/explorer"
	"github.com/chtcngz/rihtim/internal/natsstudio"
	"os"
	"path/filepath"
	"testing"

	"github.com/chtcngz/rihtim/internal/docker"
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
	}, "dev")
	if len(got) != 1 || got[0].Port != 5244 || got[0].Name != "dev / broker" || got[0].ID != "c1" || !got[0].Workspace {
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

// Each login found is tried until one is let in, an anonymous connection last; nothing else than a
// refused login goes on, and nothing typed is mixed in.
func TestNATSOpenFound(t *testing.T) {
	logins := []explorer.Credential{{User: "a", Password: "1"}, {Token: "t"}}
	cases := []struct {
		answers []string
		want    string
	}{
		{[]string{"auth", ""}, ""},
		{[]string{"auth", "auth", ""}, ""},
		{[]string{"auth", "auth", "auth"}, "auth"},
		{[]string{"connection"}, "connection"},
	}
	for _, c := range cases {
		var tried []natsstudio.Profile
		_, err := natsOpenFound(natsstudio.Profile{Host: "127.0.0.1", Port: 4222, User: "typed", Creds: "x"},
			func() []explorer.Credential { return logins },
			func(p natsstudio.Profile) (natsstudio.Connection, error) {
				tried = append(tried, p)
				if e := c.answers[len(tried)-1]; e != "" {
					return natsstudio.Connection{}, errors.New(e)
				}
				return natsstudio.Connection{}, nil
			})
		if (err == nil) != (c.want == "") || err != nil && err.Error() != c.want || len(tried) != len(c.answers) {
			t.Errorf("%v: %v after %d", c.answers, err, len(tried))
		}
		if tried[0].User != "a" || tried[0].Creds != "" || len(tried) > 1 && (tried[1].Token != "t" || tried[1].User != "") ||
			len(tried) > 2 && (tried[2].User != "" || tried[2].Token != "") {
			t.Errorf("%v: wrong logins tried", c.answers)
		}
	}
}
