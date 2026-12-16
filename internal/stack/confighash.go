package stack

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/run"
	"github.com/chtcngz/rihtim/internal/state"
)

// A container's compose configuration changed when what docker compose config --hash prints for
// its service now is not what it printed when the container was created. It is not compared with
// the container's com.docker.compose.config-hash label directly: before docker compose 5.5,
// config --hash hashed a service without its env_file merged into its environment, while up
// labels the container with the hash of the merged one, so every service with an env_file looked
// changed, recreated or not. The hash config --hash printed for each container (its label) is kept
// in .rihtim/config-hashes.json instead: written after each up, and the first time a container is
// seen.

const configHashesFile = "config-hashes.json"

// hashRecord: the container labelled Label was created while config --hash printed Config.
type hashRecord struct {
	Label  string `json:"label"`
	Config string `json:"config"`
}

var configHashesMu sync.Mutex

func configHashesPath(c *config.Config) string {
	return filepath.Join(c.HomeDir(), state.Dir, configHashesFile)
}

func readConfigHashes(c *config.Config) map[string]hashRecord {
	m := map[string]hashRecord{}
	if b, err := os.ReadFile(configHashesPath(c)); err == nil {
		_ = json.Unmarshal(b, &m)
	}
	return m
}

func writeConfigHashes(c *config.Config, m map[string]hashRecord) {
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return
	}
	p := configHashesPath(c)
	if os.MkdirAll(filepath.Dir(p), 0o755) == nil {
		_ = os.WriteFile(p, append(b, '\n'), 0o644)
	}
}

// configHashes is what docker compose config --hash prints for each service now.
func (s *Stack) configHashes(ctx context.Context, c *config.Config) map[string]string {
	hashes := map[string]string{}
	if h, ok := s.composeOutput(ctx, c, "config", "--hash", "*"); ok {
		for _, line := range strings.Split(h, "\n") {
			if name, sum, ok := strings.Cut(strings.TrimSpace(line), " "); ok {
				hashes[name] = sum
			}
		}
	}
	return hashes
}

// configDrift are the services whose container (labels: service -> its config-hash label) was
// created from another configuration than the one config --hash hashes now (hashes). A container
// seen for the first time is taken as created from the configuration of now.
func configDrift(c *config.Config, hashes, labels map[string]string) map[string]bool {
	configHashesMu.Lock()
	defer configHashesMu.Unlock()
	recs := readConfigHashes(c)
	drift := map[string]bool{}
	changed := false
	for name, label := range labels {
		want := hashes[name]
		if want == "" {
			continue
		}
		rec, ok := recs[name]
		switch {
		case label == want:
			// docker compose 5.5 and newer: config --hash is the label's hash.
			if !ok || rec != (hashRecord{label, want}) {
				recs[name] = hashRecord{label, want}
				changed = true
			}
		case ok && rec.Label == label:
			if rec.Config != want {
				drift[name] = true
			}
		default:
			recs[name] = hashRecord{label, want}
			changed = true
		}
	}
	if changed {
		writeConfigHashes(c, recs)
	}
	return drift
}

// recordConfigHashes notes, after docker compose up, that the containers of names were created
// from (or still match) the configuration of now: compose recreates a container whose
// configuration changed.
func (s *Stack) recordConfigHashes(ctx context.Context, c *config.Config, names []string) {
	if len(names) == 0 {
		return
	}
	hashes := s.configHashes(ctx, c)
	if len(hashes) == 0 {
		return
	}
	out, err := run.Output(ctx, "", "docker", "ps", "-a",
		"--filter", "label=com.docker.compose.project="+c.Project,
		"--format", `{{.Label "com.docker.compose.service"}}	{{.Label "com.docker.compose.config-hash"}}	{{.Label "com.docker.compose.oneoff"}}`)
	if err != nil {
		return
	}
	wanted := map[string]bool{}
	for _, n := range names {
		wanted[n] = true
	}
	configHashesMu.Lock()
	defer configHashesMu.Unlock()
	recs := readConfigHashes(c)
	changed := false
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		parts := strings.Split(line, "\t")
		if len(parts) < 3 || !wanted[parts[0]] || parts[1] == "" || parts[2] == "True" || hashes[parts[0]] == "" {
			continue
		}
		recs[parts[0]] = hashRecord{parts[1], hashes[parts[0]]}
		changed = true
	}
	if changed {
		writeConfigHashes(c, recs)
	}
}
