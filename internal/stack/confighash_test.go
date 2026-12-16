package stack

import (
	"testing"

	"github.com/chtcngz/rihtim/internal/config"
)

func TestConfigDrift(t *testing.T) {
	c := &config.Config{Root: t.TempDir()}

	// docker compose before 5.5: config --hash never prints the label's hash (env_file).
	if d := configDrift(c, map[string]string{"api": "cfg1"}, map[string]string{"api": "label1"}); d["api"] {
		t.Fatal("a container seen for the first time is taken as up to date")
	}
	if d := configDrift(c, map[string]string{"api": "cfg1"}, map[string]string{"api": "label1"}); d["api"] {
		t.Fatal("nothing changed")
	}
	if d := configDrift(c, map[string]string{"api": "cfg2"}, map[string]string{"api": "label1"}); !d["api"] {
		t.Fatal("the configuration changed under the container")
	}
	if d := configDrift(c, map[string]string{"api": "cfg2"}, map[string]string{"api": "label1"}); !d["api"] {
		t.Fatal("it stays changed until the container is recreated")
	}
	// Recreated: a new label.
	if d := configDrift(c, map[string]string{"api": "cfg2"}, map[string]string{"api": "label2"}); d["api"] {
		t.Fatal("recreated: up to date")
	}
	if d := configDrift(c, map[string]string{"api": "cfg2"}, map[string]string{"api": "label2"}); d["api"] {
		t.Fatal("recreated: stays up to date")
	}

	// docker compose 5.5 and newer: config --hash is the label's hash.
	if d := configDrift(c, map[string]string{"db": "h1"}, map[string]string{"db": "h1"}); d["db"] {
		t.Fatal("same hash")
	}
	if d := configDrift(c, map[string]string{"db": "h2"}, map[string]string{"db": "h1"}); !d["db"] {
		t.Fatal("the hash moved")
	}
}
