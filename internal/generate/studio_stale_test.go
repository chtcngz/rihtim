package generate

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/state"
)

// Studio's rules are kept apart from rihtim.yaml: when a service one of them names is renamed or
// removed there, the workspace still starts, with that rule left out and said so.
func TestStaleStudioRuleDoesNotStopTheWorkspace(t *testing.T) {
	root := t.TempDir()
	c := &config.Config{Root: root, Project: "p", Gateway: config.Gateway{Kind: config.Traefik, Port: 80}, Services: config.Services{{Name: "api", Port: 8000, Image: "x"}}}
	b, _ := json.Marshal(StudioStore{Revision: 1, Current: StudioPolicy{Rules: []StudioRule{
		{Name: "gone", Path: "/a", Mode: "docker", Target: "renamed", Priority: 1},
		{Name: "kept", Path: "/b", Mode: "docker", Target: "api", Priority: 1},
	}}})
	if err := os.MkdirAll(filepath.Join(root, state.Dir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(StudioPath(c), b, 0o600); err != nil {
		t.Fatal(err)
	}
	warnings, err := Write(c, state.State{})
	if err != nil {
		t.Fatal("the workspace cannot start: ", err)
	}
	if text := strings.Join(warnings, "\n"); !strings.Contains(text, "gone") {
		t.Errorf("the left out rule is not named: %q", text)
	}
	data, err := os.ReadFile(filepath.Join(root, state.Dir, state.SwitchDir, studioRoutesFile))
	if err != nil || !strings.Contains(string(data), "studio-kept") || strings.Contains(string(data), "studio-gone") {
		t.Errorf("%v: %s", err, data)
	}
}

// Neither does a damaged file, or a setting of the gateway that Studio's collides with. Saving
// such a policy is still refused.
func TestStudioConflictsDoNotStopTheWorkspace(t *testing.T) {
	policy := StudioPolicy{Access: true, Trace: true, Rules: []StudioRule{{Name: "a", Path: "/a", Mode: "docker", Target: "api", Priority: 1}}}
	saved, _ := json.Marshal(StudioStore{Revision: 1, Current: policy})
	twice, _ := json.Marshal(StudioStore{Revision: 1, Current: StudioPolicy{Rules: append(policy.Rules, policy.Rules[0])}})
	cases := map[string]struct {
		file    string
		static  map[string]any
		warning string
		refused bool
		routes  int
	}{
		"fits":     {string(saved), nil, "", false, 1},
		"damaged":  {"{", nil, "studio.json", false, 0},
		"log file": {string(saved), map[string]any{"accessLog": map[string]any{"filePath": "/x"}}, "filePath", true, 1},
		"tracing":  {string(saved), map[string]any{"tracing": map[string]any{}}, "tracing", true, 1},
		"twice":    {string(twice), nil, "every route", false, 0},
	}
	for name, tc := range cases {
		c := &config.Config{Root: t.TempDir(), Project: "p", Gateway: config.Gateway{Kind: config.Traefik, Port: 80, Static: tc.static}, Services: config.Services{{Name: "api", Port: 8000, Image: "x"}}}
		os.MkdirAll(filepath.Dir(StudioPath(c)), 0o755)
		if err := os.WriteFile(StudioPath(c), []byte(tc.file), 0o600); err != nil {
			t.Fatal(err)
		}
		plan, err := PlanTraefik(c)
		text := strings.Join(plan.Warnings, "\n")
		if err != nil || (tc.warning == "") != (text == "") || !strings.Contains(text, tc.warning) {
			t.Errorf("%s: %v, warnings %q", name, err, text)
		}
		if n := strings.Count(plan.Studio.Dynamic, "rule:"); n != tc.routes {
			t.Errorf("%s: %d routes, want %d", name, n, tc.routes)
		}
		if err := CheckStudio(c, policy); (err != nil) != tc.refused {
			t.Errorf("%s: saving: %v", name, err)
		}
	}
}
