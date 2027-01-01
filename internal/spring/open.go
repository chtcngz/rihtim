package spring

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"github.com/chtcngz/rihtim/internal/config"
)

// The variables that open the Actuator's endpoints.
const (
	ExposeKey = "MANAGEMENT_ENDPOINTS_WEB_EXPOSURE_INCLUDE"
	PortKey   = "MANAGEMENT_SERVER_PORT"
	HealthKey = "MANAGEMENT_ENDPOINT_HEALTH_SHOW_DETAILS"
)

// Closing takes back what Opening gives.
func Closing() map[string]*string {
	return map[string]*string{ExposeKey: nil, PortKey: nil, HealthKey: nil, ShowKey: nil, PostKey: nil, RegexKey: nil}
}

// Endpoints Rıhtım opens: what its screens read. The values in env and configprops stay hidden
// (Spring's default), and the heap dump, which holds passwords, is not among them.
var Endpoints = []string{"health", "info", "loggers", "metrics", "env", "configprops", "threaddump", "scheduledtasks", "caches", "mappings"}

const firstPort = 18900

// Opening is the environment that opens them in a service's container. They get a port of their own,
// which nothing publishes and no route leads to, unless something may ask the service's port for
// its health: that would no longer find it there.
func Opening(c *config.Config, name string, env map[string]string, healthcheck []string) map[string]*string {
	list := slices.Clone(Endpoints)
	for _, e := range strings.Split(env[ExposeKey], ",") {
		if e = strings.TrimSpace(e); e != "" && !slices.Contains(list, e) {
			list = append(list, e)
		}
	}
	value := strings.Join(list, ",")
	if slices.Contains(list, "*") {
		value = "*"
	}
	out := map[string]*string{ExposeKey: &value}
	if env[PortKey] == "" && !asked(c, env, healthcheck) {
		// Each service's own: run in the IDE, they share the developer's machine.
		i := slices.IndexFunc(c.Services, func(s *config.Service) bool { return s.Name == name })
		port := strconv.Itoa(firstPort + max(i, 0))
		out[PortKey] = &port
		if env[HealthKey] == "" {
			// What its health is made of, told on that port alone.
			always := "always"
			out[HealthKey] = &always
		}
	}
	return out
}

// asked: the workspace's configuration, or the container's own check, names an Actuator.
func asked(c *config.Config, env map[string]string, healthcheck []string) bool {
	const sign = "actuator"
	if strings.Contains(strings.Join(healthcheck, " "), sign) || env["MANAGEMENT_ENDPOINTS_WEB_BASE_PATH"] != "" {
		return true
	}
	for _, s := range c.Services {
		raw, _ := json.Marshal(s.Compose)
		if strings.Contains(string(raw), sign) {
			return true
		}
		for _, p := range s.Env {
			if strings.Contains(p.Value, sign) {
				return true
			}
		}
	}
	return false
}
