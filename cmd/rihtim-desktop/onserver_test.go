package main

import (
	"errors"
	"testing"

	"github.com/chtcngz/rihtim/internal/i18n"
)

func TestServerTrouble(t *testing.T) {
	for said, want := range map[string]string{
		"ssh handshake dana@lab:22: ssh: handshake failed: knownhosts: key mismatch":                "Another server answers at lab's address than before. If it was set up anew, add it again with \"Add a server\" and the same address: the workspace then goes on there, and its files are sent anew.",
		"ssh handshake dana@lab:22: ssh: handshake failed: ssh: unable to authenticate, no methods": "lab does not let this computer in any more. Add it again with \"Add a server\" and the same address, with your password.",
		"ssh dial lab:22: connect: connection refused":                                              "lab does not answer. Rıhtım goes on trying, and carries on by itself once it is back.",
		"Get \"http://docker/containers/json\": ssh: rejected: connect failed (\"open failed\")":    "lab does not answer. Rıhtım goes on trying, and carries on by itself once it is back.",
		"no space left on device": i18n.Error("no space left on device"),
	} {
		if got := serverTrouble("lab", errors.New(said)); got != want {
			t.Errorf("%s: %s", said, got)
		}
	}
}
