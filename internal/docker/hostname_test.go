package docker

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"testing"
	"time"
)

// Rancher Desktop's host-gateway leads into its virtual machine: a helper goes without it there, and
// keeps its other names. An engine that stops answering is still the one it was.
func TestHostNameOnRancherDesktop(t *testing.T) {
	was := askNamesHost
	askNamesHost = true
	forget := func() { namesHost.Lock(); namesHost.at = time.Time{}; namesHost.Unlock() }
	t.Cleanup(func() { askNamesHost = was; namesHost.host = "" })
	system, down := "", false
	var created struct{ HostConfig struct{ ExtraHosts []string } }
	useEngine(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/info":
			if down {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"ID": "a", "OperatingSystem": system})
		case "/containers/create":
			created.HostConfig.ExtraHosts = nil
			_ = json.NewDecoder(r.Body).Decode(&created)
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"Id":"tool"}`)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	for _, c := range []struct {
		system string
		down   bool
		want   []string
	}{
		{"Docker Desktop", false, []string{hostGatewayEntry, "a:1.2.3.4"}},
		{"Rancher Desktop WSL Distribution", false, []string{"a:1.2.3.4"}},
		{"", true, []string{"a:1.2.3.4"}},
		{"Alpine Linux v3.25", false, []string{hostGatewayEntry, "a:1.2.3.4"}},
	} {
		system, down = c.system, c.down
		forget()
		spec := HelperSpec{Name: "tool", Image: "tool", Port: "8080", Network: "n", ExtraHosts: []string{hostGatewayEntry, "a:1.2.3.4"}}
		if _, err := DefaultManager().ActiveClient().RunHelper(context.Background(), spec); err != nil {
			t.Fatal(err)
		}
		if got := created.HostConfig.ExtraHosts; !slices.Equal(got, c.want) {
			t.Errorf("%q: %v, want %v", c.system, got, c.want)
		}
		if NamesHost() != (len(c.want) == 1) {
			t.Errorf("%q: NamesHost %v", c.system, NamesHost())
		}
	}
}
