// Package explorer opens a service's own management UI inside Rıhtım, offline: datacc for a
// PostgreSQL or a Redis, Redpanda Console for a Kafka. The tool runs as a helper container next to
// the service, on the service's Docker network (its port needs not be published), with the
// connection already set from the service's own settings; Rıhtım shows it in a panel through a
// reverse proxy on the loopback that only Rıhtım's window can use (proxy.go).
//
// A service is supported by an ExplorerProvider: one more is a type, registered in Providers.
package explorer

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/chtcngz/rihtim/internal/docker"
)

// Target is the service's container, as inspected: image, environment, command line, ports and
// networks.
type Target = docker.ContainerDetails

// ContainerConfig is what the tool's container runs with: its image, environment and command.
// The network, the published port and the labels are the Manager's.
type ContainerConfig struct {
	Image string
	Env   []string
	Cmd   []string
}

// ExplorerProvider supports one kind of service.
type ExplorerProvider interface {
	// Type is the service's kind: "postgres", "redis", "kafka".
	Type() string
	// Detect tells whether the container runs this kind of service, from its image, ports and
	// environment. It is also asked of a listed container, with no environment.
	Detect(target Target) bool
	// ImageSpec is the tool's image and the archive it is loaded from where the engine has not got
	// it ("tools/datacc.tar.gz"), relative to Rıhtım's own folder (or absolute): Manager.archive.
	ImageSpec() (imageName string, archivePath string)
	// BuildContainerConfig is the tool's configuration for the target, which it reaches on the
	// network named (the tool's container joins it).
	BuildContainerConfig(target Target, networkName string) (*ContainerConfig, error)
	// InternalPort is the port the tool serves its UI on in its container.
	InternalPort() string
}

// BasePather is a provider whose tool can serve its UI under a path prefix: the proxy's
// /api/explorer-proxy/{session}/. A tool that is not one serves it at its root, with relative
// paths: the proxy takes the prefix off its requests.
type BasePather interface {
	BasePathEnv(basePath string) []string
}

// TokenAuther is a provider whose tool takes a secret of its own (env) and wants it on each request
// in a header: the Manager makes one per session, and the proxy adds it, so that the tool's port
// answers no one but the proxy.
type TokenAuther interface {
	AuthToken(token string) (env []string, header string)
}

// Companioner is a provider whose tool can open more than one service at a time (datacc: a
// PostgreSQL and a Redis): the Manager hands it the other running services of the target's
// workspace (its compose project, else its network) it detects, one of each kind, and the tool is
// given their connections too. ok is false for a kind it does not open.
type Companioner interface {
	CompanionEnv(kind string, companion Target, networkName string) (env []string, ok bool)
}

// Login is a login the developer typed, where the service's own settings hold none (or a wrong
// one).
type Login struct {
	Network          string `json:"network,omitempty"`
	Manage           bool   `json:"manage,omitempty"`
	Bootstrap        string `json:"bootstrap,omitempty"`
	TLSPort          string `json:"tlsPort,omitempty"`
	CA               string `json:"ca,omitempty"`
	Cert             string `json:"cert,omitempty"`
	Key              string `json:"key,omitempty"`
	Registry         string `json:"registry,omitempty"`
	RegistryUser     string `json:"registryUser,omitempty"`
	RegistryPassword string `json:"registryPassword,omitempty"`
	Mechanism        string `json:"mechanism,omitempty"` // Kafka: PLAIN, SCRAM-SHA-256, SCRAM-SHA-512
	Username         string `json:"username"`
	Password         string `json:"password"`
}

// LoginNeeded: the tool cannot connect without a login the developer gives (the panel asks for
// it). Reason says why: none found, or the one found was refused.
type LoginNeeded struct {
	Reason     string
	Mechanisms []string // the ones the service offers, where known
}

func (e *LoginNeeded) Error() string { return e.Reason }

// LoginTaker is a provider whose tool's login Rıhtım asks the developer for where it cannot find
// it (Redpanda Console has no login page of its own). datacc has one: its own Connect dialog asks.
type LoginTaker interface {
	WithLogin(login Login) ExplorerProvider
}

// Verifier is a provider whose tool answers before it knows whether it reaches the service: it
// says so once it is up (a LoginNeeded where the login was refused).
type Verifier interface {
	Verify(ctx context.Context, client *http.Client, base string) error
}

// Providers are the services supported, asked in order: the first that detects a container opens
// it.
func Providers() []ExplorerProvider {
	return []ExplorerProvider{kafkaProvider{}, postgresProvider{}, redisProvider{}}
}

// DetectType names the provider that opens a target ("": none).
func DetectType(providers []ExplorerProvider, t Target) string {
	if p := detect(providers, t); p != nil {
		return p.Type()
	}
	return ""
}

func detect(providers []ExplorerProvider, t Target) ExplorerProvider {
	for _, p := range providers {
		if p.Detect(t) {
			return p
		}
	}
	return nil
}

// TargetOfListed is what a listed container tells of itself (no environment nor command).
func TargetOfListed(c docker.Container) Target {
	t := Target{ID: c.ID, Name: c.Name, Image: c.Image, Running: c.State == "running", Labels: c.Labels, Env: map[string]string{}}
	seen := map[int]bool{}
	for _, p := range c.Ports {
		if p.Private > 0 && (p.Protocol == "" || p.Protocol == "tcp") && !seen[p.Private] {
			seen[p.Private] = true
			t.ExposedPort = append(t.ExposedPort, p.Private)
		}
	}
	return t
}

// --- helpers the providers share ------------------------------------------------------------------

// imageBase is an image's own name, lower case, without registry, owner, tag or digest:
// "docker.io/bitnami/postgresql:16@sha256:…" is "postgresql".
func imageBase(image string) string {
	image = strings.ToLower(image)
	if i := strings.Index(image, "@"); i >= 0 {
		image = image[:i]
	}
	if i := strings.LastIndex(image, "/"); i >= 0 {
		image = image[i+1:]
	}
	if i := strings.Index(image, ":"); i >= 0 {
		image = image[:i]
	}
	return image
}

func exposes(t Target, port int) bool {
	for _, p := range t.ExposedPort {
		if p == port {
			return true
		}
	}
	return false
}

// envOf is the first of the names set (not empty) in the target's environment.
func envOf(t Target, names ...string) string {
	for _, n := range names {
		if v := strings.TrimSpace(t.Env[n]); v != "" {
			return v
		}
	}
	return ""
}

// commandLine is the target's entrypoint and command, as one line.
func commandLine(t Target) string {
	return strings.Join(append(append([]string{}, t.Entrypoint...), t.Cmd...), " ")
}

// expand reads $NAME and ${NAME} from the target's environment (a password given to a command as
// "--requirepass $REDIS_PASSWORD"); anything else is kept as it is.
func expand(t Target, v string) string {
	if !strings.HasPrefix(v, "$") {
		return v
	}
	name := strings.TrimPrefix(v, "$")
	name = strings.TrimSuffix(strings.TrimPrefix(name, "{"), "}")
	if val, ok := t.Env[name]; ok {
		return val
	}
	return v
}

// displayName is what the connection is called in the tool: the compose service's name, else the
// container's.
func displayName(t Target) string {
	if s := t.Labels["com.docker.compose.service"]; s != "" {
		return s
	}
	return t.Name
}

// ErrNoNetwork: the target shares the host's network, or has none, so no container can join it.
var ErrNoNetwork = errors.New("the container is on no Docker network the tool can join (network mode host or none)")

// pickNetwork is the network the tool joins to reach the target: its compose (user-defined)
// network where it has one, the default bridge otherwise.
func pickNetwork(t Target) (string, error) {
	mode := t.NetworkMode
	if mode == "host" || mode == "none" || strings.HasPrefix(mode, "container:") {
		return "", ErrNoNetwork
	}
	if _, ok := t.Networks[mode]; ok && mode != "bridge" && mode != "default" {
		return mode, nil
	}
	var names []string
	for n := range t.Networks {
		if n != "bridge" && n != "host" && n != "none" {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	if len(names) > 0 {
		return names[0], nil
	}
	if _, ok := t.Networks["bridge"]; ok {
		return "bridge", nil
	}
	return "", ErrNoNetwork
}

// hostOn is the name (or address) the target answers to on a network: its container name on a
// user-defined one, its address on the default bridge, where Docker resolves no names.
func hostOn(t Target, network string) (string, error) {
	ep, ok := t.Networks[network]
	if !ok {
		return "", fmt.Errorf("%s is not on the network %s", t.Name, network)
	}
	if network == "bridge" {
		if ep.IP == "" {
			return "", fmt.Errorf("%s has no address on the default bridge", t.Name)
		}
		return ep.IP, nil
	}
	return t.Name, nil
}
