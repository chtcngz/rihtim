// Package labenv publishes selected non-secret environment keys from a running
// development service to the Rıhtım Environment Inspector. No background work.
package labenv

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Publish runs inside the service, after changing its environment. Mount a
// private tmpfs at /run/rihtim, writable by the service's unprivileged UID.
func Publish(service string, keys ...string) error {
	return publish("/run/rihtim", service, keys)
}

func publish(dir, service string, keys []string) error {
	if service == "" || len(keys) == 0 {
		return errors.New("provide a service and an explicit list of keys")
	}
	report := struct {
		Service string
		At      time.Time
		Values  map[string]string
		Missing []string
	}{Service: service, At: time.Now().UTC(), Values: map[string]string{}}
	seen := map[string]bool{}
	for _, key := range keys {
		if key == "" || strings.ContainsAny(key, "=\r\n\x00") || seen[key] {
			return errors.New("invalid or duplicate report key")
		}
		seen[key] = true
		if v, ok := os.LookupEnv(key); ok {
			report.Values[key] = v
		} else {
			report.Missing = append(report.Missing, key)
		}
	}
	data, err := json.Marshal(report)
	if err != nil || len(data) > 1<<20 {
		return errors.New("cannot encode report within 1 MiB")
	}
	f, err := os.CreateTemp(dir, ".environment-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, e := f.Write(data)
	if err = errors.Join(e, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(dir, "environment.json"))
}
