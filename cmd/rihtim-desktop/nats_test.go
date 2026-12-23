package main

import (
	"bytes"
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
		{Project: "dev", Name: "broker", State: "running", Ports: ports},
	})
	if len(got) != 1 || got[0].Port != 5244 || got[0].Name != "dev / broker" {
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
	a, _ := engineApp(t, nil)
	if got := a.NATSCandidates(); got != nil {
		t.Fatal("offered ports of a remote engine", got)
	}
}
