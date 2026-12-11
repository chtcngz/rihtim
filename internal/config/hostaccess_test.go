package config

import (
	"reflect"
	"testing"
)

func hostAccessConfig() *Config {
	c := &Config{Gateway: Gateway{Port: 80}, Services: []*Service{
		{Name: "api", Port: 8080, LocalPort: 8080, Route: "/api", Env: Pairs{
			{Key: "CONFIG_URL", Value: "http://configuration-service:8888/config"},
			{Key: "DB_URL", Value: "jdbc:postgresql://postgres/app"},
			{Key: "KAFKA", Value: "kafka:9092,postgres:5432"},
			{Key: "REDIS_HOST", Value: "redis"},
			{Key: "REDIS_PORT", Value: "6379"},
			{Key: "IMAGE", Value: "redis:7.2"},
			{Key: "SELF", Value: "http://api:8080"},
			{Key: "PROFILE", Value: "postgres"},
			{Key: "CONFIG_ALT", Value: "configuration-service:8080"},
		}},
		{Name: "configuration-service", Compose: map[string]any{"expose": []any{"8888"}}},
		{Name: "postgres", Compose: map[string]any{"ports": []any{map[string]any{"target": float64(5432), "published": "15432"}}}},
		{Name: "kafka", Compose: map[string]any{}},
		{Name: "redis", Compose: map[string]any{}},
		{Name: "worker", Compose: map[string]any{}, Env: Pairs{{Key: "X", Value: "http://mailer:8025"}}},
		{Name: "mailer", Compose: map[string]any{}},
	}}
	return c
}

// The ports the services' environments name others on are published, past the taken ones, on a
// port the environment names even if the compose file does not (configuration-service:8080).
func TestHostAccess(t *testing.T) {
	c := hostAccessConfig()
	c.Services = append(c.Services, &Service{Name: "taken", Compose: map[string]any{"ports": []any{"28888:1"}}})
	if err := c.hostAccessFor(); err != nil {
		t.Fatal(err)
	}
	want := []HostAccess{
		{Service: "configuration-service", Port: 8080, HostPort: 28080, Auto: true},
		{Service: "configuration-service", Port: 8888, HostPort: 28889, Auto: true},
		{Service: "kafka", Port: 9092, HostPort: 29092, Auto: true},
		{Service: "redis", Port: 6379, HostPort: 26379, Auto: true},
		{Service: "mailer", Port: 8025, HostPort: 28025, Auto: true},
	}
	if !reflect.DeepEqual(c.HostAccess, want) {
		t.Errorf("%+v", c.HostAccess)
	}

	vals := c.HostValues(c.Service("api"), c.Service("api").Env)
	for k, v := range map[string]string{
		"CONFIG_URL": "http://localhost:28889/config",
		"DB_URL":     "jdbc:postgresql://localhost:15432/app", // the scheme's port, published by the stack
		"KAFKA":      "localhost:29092,localhost:15432",
		"REDIS_HOST": "localhost",
		"REDIS_PORT": "26379",
		"CONFIG_ALT": "localhost:28080",
	} {
		if vals[k] != v {
			t.Errorf("%s: %q, want %q", k, vals[k], v)
		}
	}
	for _, k := range []string{"IMAGE", "SELF", "PROFILE"} {
		if v, ok := vals[k]; ok {
			t.Errorf("%s: %q, want unchanged", k, v)
		}
	}
}

// host_port: 0 keeps a service unreached; a number is the port.
func TestHostPortSetting(t *testing.T) {
	c := hostAccessConfig()
	zero, n := 0, 18888
	c.Service("kafka").HostPort = &zero
	c.Service("configuration-service").HostPort = &n
	if err := c.hostAccessFor(); err != nil {
		t.Fatal(err)
	}
	want := []HostAccess{
		{Service: "configuration-service", Port: 8888, HostPort: 18888},
		{Service: "configuration-service", Port: 8080, HostPort: 28080, Auto: true},
		{Service: "redis", Port: 6379, HostPort: 26379, Auto: true},
		{Service: "mailer", Port: 8025, HostPort: 28025, Auto: true},
	}
	if !reflect.DeepEqual(c.HostAccess, want) {
		t.Errorf("%+v", c.HostAccess)
	}
	taken := 15432
	c.Service("redis").HostPort = &taken
	if err := c.hostAccessFor(); err == nil {
		t.Error("a published port given as host_port")
	}
}

// DB_HOST=db with no port variable: the program's default port is the container's, so the same
// port is published when it is free.
func TestHostAccessSamePort(t *testing.T) {
	c := &Config{Gateway: Gateway{Port: 80}, Services: []*Service{
		{Name: "app", Switch: true, LocalPort: 9000, Env: Pairs{{Key: "DB_HOST", Value: "db"}}},
		{Name: "db", Compose: map[string]any{"expose": []any{"5432"}}},
	}}
	if err := c.hostAccessFor(); err != nil {
		t.Fatal(err)
	}
	if len(c.HostAccess) != 1 || c.HostAccess[0].HostPort != 5432 {
		t.Errorf("%+v", c.HostAccess)
	}
	if v := c.HostValues(c.Service("app"), c.Service("app").Env); v["DB_HOST"] != "localhost" {
		t.Errorf("%v", v)
	}
}
