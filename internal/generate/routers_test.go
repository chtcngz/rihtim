package generate

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/state"
)

func hostRuleConfig(t *testing.T) *config.Config {
	own := func(host, scheme string) *config.Routers {
		return &config.Routers{Host: host, Route: host, TLS: true, EntryPoints: []string{"websecure"}, Port: 80, Drop: []string{"traefik.http.routers.r.rule"},
			Labels: map[string]string{"traefik.http.routers.rihtim-" + host + ".rule": "Host(`" + host + "`)", "traefik.http.middlewares.m.redirectscheme.scheme": scheme}}
	}
	labels := map[string]any{"labels": map[string]any{"traefik.http.routers.r.rule": "x", "team": "web"}}
	return &config.Config{Root: t.TempDir(), Project: "p", Compose: &config.ComposeProject{}, Switch: config.Switch{Image: "docker:27-cli"},
		Gateway: config.Gateway{Kind: config.Traefik, Port: 80, Image: "traefik:v3.6",
			Static:  map[string]any{"entryPoints": map[string]any{"websecure": map[string]any{"address": ":443"}}},
			Compose: map[string]any{"ports": []any{"8443:443"}}},
		Services: config.Services{
			{Name: "ui", Port: 80, LocalPort: 5001, Switch: true, Image: "x", Routers: own("a.com", "https"), Compose: labels},
			{Name: "clash", Port: 80, LocalPort: 5002, Image: "x", Routers: own("b.com", "http"), Compose: labels},
			{Name: "off", Port: 80, LocalPort: 5003, Image: "x", Routers: own("c.com", "https"), Profiles: []string{"z"}, Compose: labels},
		}}
}

// The switch's container has the routers of the services that are on, their containers have not; one
// Traefik would refuse beside another keeps its own.
func TestSwitchCarriesRouters(t *testing.T) {
	c := hostRuleConfig(t)
	text, warnings, err := Override(c, state.State{}, "g", "s")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Services map[string]struct {
			Labels      map[string]string
			Environment map[string]string
		}
	}
	if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
		t.Fatal(err)
	}
	sw := doc.Services["switch"]
	if sw.Labels["traefik.http.routers.rihtim-a.com.rule"] != "Host(`a.com`)" || sw.Labels["traefik.enable"] != "true" || sw.Labels["dev.config"] != "s" {
		t.Errorf("the switch: %v", sw.Labels)
	}
	for _, host := range []string{"b.com", "c.com"} {
		if _, has := sw.Labels["traefik.http.routers.rihtim-"+host+".rule"]; has {
			t.Errorf("%s is carried", host)
		}
	}
	if got := sw.Environment["GATEWAY_SERVICES"]; got != "ui,http://ui:80,5001" {
		t.Errorf("services %q", got)
	}
	if ui := doc.Services["ui"].Labels; len(ui) != 1 || ui["team"] != "web" {
		t.Errorf("ui's labels: %v", ui)
	}
	if l := doc.Services["clash"].Labels; l != nil {
		t.Errorf("clash's labels are changed: %v", l)
	}
	if !strings.Contains(strings.Join(warnings, "\n"), "clash: another service has the label traefik.http.middlewares.m.") {
		t.Errorf("warnings %v", warnings)
	}

	plan, err := PlanTraefik(c)
	if err != nil {
		t.Fatal(err)
	}
	if got := RoutersURL(c, plan, c.Service("ui").Routers); got != "https://a.com:8443/" {
		t.Errorf("url %s", got)
	}
	if got := RoutersURL(c, plan, &config.Routers{Host: "a.com", Path: "/x"}); got != "http://a.com/x/" {
		t.Errorf("url %s", got)
	}
}

func TestCarriedRoutersFollowTheSwitch(t *testing.T) {
	env := []string{"GATEWAY_SERVICES=ui,http://ui:80,5001"}
	for want, open := range map[string][]int{"http://ui:80": nil, "http://host.docker.internal:5001": {5001}} {
		if got := runSwitch(t, switchScript, "", env, open...).url("rihtim-ui"); got != want {
			t.Errorf("%v: %s, want %s", open, got, want)
		}
	}
}
