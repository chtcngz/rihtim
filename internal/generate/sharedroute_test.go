package generate

import (
	"strings"
	"testing"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/state"
)

func TestSharedRouteGoesToOneService(t *testing.T) {
	label := []string{"traefik.http.routers.x.rule"}
	services := func() config.Services {
		return config.Services{
			{Name: "a", Route: "/api/user", Port: 8080, LocalPort: 8080, RouteLabels: label},
			{Name: "b", Route: "/api/user", Port: 8080, RouteLabels: label},
			{Name: "c", Route: "/api/user", Port: 8080, RouteLabels: label},
		}
	}
	off := func(names ...string) state.State {
		st := state.State{Enabled: map[string]bool{}}
		for _, n := range names {
			st.Enabled[n] = false
		}
		return st
	}
	cases := []struct {
		name     string
		explicit string
		st       state.State
		want     string
		upstream string
	}{
		{"the first that is on", "", off(), "a", "a:8080"},
		{"the first is off", "", off("a"), "b", "b:8080"},
		{"only the last is on", "", off("a", "b"), "c", "c:8080"},
		{"rihtim.yaml's route before the labels'", "c", off(), "c", "c:8080"},
		{"rihtim.yaml's route, but that service is off", "c", off("c"), "a", "a:8080"},
		{"all off: the one with a local port", "c", off("a", "b", "c"), "a", ""},
	}
	for _, tc := range cases {
		c := &config.Config{Services: services()}
		if s := c.Service(tc.explicit); s != nil {
			s.RouteLabels = nil
		}
		if got := RouteOwners(c, tc.st)["/api/user"]; got != tc.want {
			t.Errorf("%s: owner %q, want %q", tc.name, got, tc.want)
		}
		routes := routesOf(c, tc.st)
		if len(routes) != 1 || routes[0].name != tc.want || routes[0].container != tc.upstream {
			t.Errorf("%s: Traefik routes %+v", tc.name, routes)
		}
		caddy := Caddyfile(c, tc.st)
		if strings.Count(caddy, "handle_path /api/user/*") != 1 || (tc.upstream != "" && !strings.Contains(caddy, tc.upstream)) {
			t.Errorf("%s: Caddyfile\n%s", tc.name, caddy)
		}
	}
}

// Variants behind profiles: the route goes with the profile; only two on together are a problem.
func TestSharedRouteOfProfiles(t *testing.T) {
	label := []string{"traefik.http.routers.x.rule"}
	c := &config.Config{Services: config.Services{
		{Name: "user-service", Route: "/api/user", Port: 8080, RouteLabels: label, Profiles: []string{"user"}},
		{Name: "user-service-ter", Route: "/api/user", Port: 8080, RouteLabels: label, Profiles: []string{"ter"}},
		{Name: "user--central-service", Route: "/api/user", Port: 8080, RouteLabels: label, Profiles: []string{"central"}},
	}}
	cases := []struct {
		profiles []string
		upstream string
		warned   string
	}{
		{nil, "", ""},
		{[]string{"ter"}, "user-service-ter:8080", ""},
		{[]string{"central"}, "user--central-service:8080", ""},
		{[]string{"ter", "central"}, "user-service-ter:8080", "user-service-ter, user--central-service are on together"},
	}
	for _, tc := range cases {
		st := state.State{Profiles: tc.profiles}
		got := ""
		if routes := routesOf(c, st); len(routes) > 0 {
			got = routes[0].container
		}
		if got != tc.upstream {
			t.Errorf("profiles %v: goes to %q, want %q", tc.profiles, got, tc.upstream)
		}
		w := strings.Join(SharedRouteWarnings(c, st), "\n")
		if (w == "") != (tc.warned == "") || !strings.Contains(w, tc.warned) {
			t.Errorf("profiles %v: warnings %q, want %q", tc.profiles, w, tc.warned)
		}
	}
}
