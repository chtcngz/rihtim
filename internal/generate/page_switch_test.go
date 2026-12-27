package generate

import (
	"os"
	"strings"
	"testing"

	"github.com/chtcngz/rihtim/internal/state"
)

// While the Frontend tab collects from a service, its route leads through the relay of the file; not
// while the service runs on the developer's machine, and the others' go where they went.
func TestRouteThroughThePageRelay(t *testing.T) {
	c := studioSwitchConfig(t)
	env := []string{"GATEWAY_ROUTES=" + strings.Join(switchRoutes(c, state.State{Profiles: []string{"b"}}), " ")}
	read := func(running, file string, open ...int) (api, user string) {
		script := strings.ReplaceAll(switchScript, "/state/browser", "$BROWSER")
		if script == switchScript {
			t.Fatal("the switch reads another file")
		}
		path := t.TempDir() + "/browser"
		if err := os.WriteFile(path, []byte(file), 0o600); err != nil {
			t.Fatal(err)
		}
		// The stand-in for docker says "p" to every inspect: here it answers for the relay.
		script = strings.Replace(script, `"$(docker inspect -f '{{.State.Running}}' "$relay" 2> /dev/null)"`, running, 1)
		got := runSwitch(t, script, "", append(env, "BROWSER="+path), open...)
		return got.url("rihtim-api"), got.url("rihtim-user-b")
	}
	const relay, container, ide = "http://rihtim-page-x:8080", "http://api:8000", "http://host.docker.internal:5001"
	for name, tc := range map[string]struct {
		running, file string
		open          []int
		want          string
	}{
		"collecting":             {"true", "web rihtim-page-w 8080\napi rihtim-page-x 8080\n", nil, relay},
		"the relay is gone":      {"false", "api rihtim-page-x 8080\n", nil, container},
		"another service's":      {"true", "web rihtim-page-w 8080\n", nil, container},
		"nothing collected":      {"true", "", nil, container},
		"the service in the IDE": {"true", "api rihtim-page-x 8080\n", []int{5001}, ide},
	} {
		if api, user := read(tc.running, tc.file, tc.open...); api != tc.want || user != "http://user-b:8000" {
			t.Errorf("%s: %s, %s", name, api, user)
		}
	}
}
