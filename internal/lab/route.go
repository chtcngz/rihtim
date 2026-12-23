package lab

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/stack"
	"github.com/chtcngz/rihtim/internal/state"
)

// chaosDir holds, in the workspace's .rihtim, the environment files of the chaos tests.
const chaosDir = "chaos"

// CleanChaos removes the environment files a chaos test left there: one of a Rıhtım that crashed
// would send a client to an address nobody answers at.
func CleanChaos(stateDir string) { _ = os.RemoveAll(filepath.Join(stateDir, chaosDir)) }

// clientEnvironment is the environment of client on this machine with its references to the port
// of target (as this machine reaches it) leading to the relay's port instead.
func clientEnvironment(c *config.Config, st state.State, client, target string, port, relay int) (config.Pairs, error) {
	svc := c.Service(client)
	if !c.IsCompose() || svc == nil || client == target {
		return nil, errors.New(i18n.F("%s is not a service of this workspace", client))
	}
	docker := svc.Env.With(st.Env[svc.Name])
	refs := c.HostEnvRefs(svc, docker)
	uses := map[string]int{}
	for _, r := range refs {
		uses[r.Key]++
		if r.PortKey != "" {
			uses[r.PortKey]++
		}
	}
	changes := map[string]string{}
	for _, r := range refs {
		if r.Service != target || c.HostAddress(target, r.Port) != port {
			continue
		}
		own := func(key string) bool { _, ok := svc.HostEnv.Get(key); return key != "" && ok }
		if own(r.Key) || own(r.PortKey) {
			return nil, errors.New(i18n.F("%s is set in host_env, so the test cannot lead it elsewhere", r.Key))
		}
		if uses[r.Key] != 1 || r.SamePort || r.PortKey != "" && uses[r.PortKey] != 1 {
			return nil, errors.New(i18n.F("%s cannot be led to the test alone: it names several addresses, or no port", r.Key))
		}
		value, _ := docker.Get(r.Key)
		addr := "127.0.0.1"
		if r.PortKey != "" {
			changes[r.PortKey] = strconv.Itoa(relay)
		} else {
			addr += ":" + strconv.Itoa(relay)
		}
		changes[r.Key] = value[:r.Start] + addr + value[r.End:]
	}
	if len(changes) == 0 {
		return nil, errors.New(i18n.F("No variable of %s names this port of %s", client, target))
	}
	return stack.IDEValues(c, st, svc).With(changes), nil
}

// writeClientEnv writes env for the IDE to start the client with. It holds what the service's
// own .rihtim/env file does.
func writeClientEnv(stateDir, client string, env config.Pairs) (string, error) {
	text := stack.FormatEnv(env, "\n") + "\n"
	if read, err := config.ParseDotenvPairs(strings.NewReader(text)); err != nil || !slices.Equal(read, env) {
		return "", errors.New(i18n.F("The environment of %s cannot be written as an env file: a value has several lines or quotes", client))
	}
	path := filepath.Join(stateDir, chaosDir, client+".env")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	return path, os.WriteFile(path, []byte(text), 0o600)
}
