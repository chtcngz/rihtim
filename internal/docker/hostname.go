package docker

import (
	"context"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

// Containers reach the developer's machine as host.docker.internal. On most engines the extra host
// "host.docker.internal:host-gateway" makes that name lead there. In Rancher Desktop on Windows up to
// 1.25 host-gateway is an address inside its virtual machine, while its own DNS already gives every
// container the right one: the extra host would hide it.

const (
	hostGatewayEntry = "host.docker.internal:host-gateway"
	// How long an answer holds: Docker Desktop and Rancher Desktop take turns at the same address.
	namesHostFresh = 10 * time.Second
)

// Rancher Desktop is asked for on Windows only; replaced in tests.
var askNamesHost = runtime.GOOS == "windows"

// IsRancher tells whether an engine that calls its system os (Info.OS) is Rancher Desktop's on Windows.
func IsRancher(os string) bool { return strings.HasPrefix(os, "Rancher Desktop") }

var namesHost struct {
	sync.Mutex
	host  string
	at    time.Time
	names bool
}

// NamesHost tells whether the active engine's containers know host.docker.internal by themselves and
// must not be given it with host-gateway.
func NamesHost() bool { return DefaultManager().ActiveClient().namesHost(context.Background()) }

func (c *Client) namesHost(ctx context.Context) bool {
	if !askNamesHost || c == nil {
		return false
	}
	namesHost.Lock()
	defer namesHost.Unlock()
	h := c.EffectiveHost()
	if h != namesHost.host {
		namesHost.host, namesHost.at, namesHost.names = h, time.Time{}, false
	}
	if time.Since(namesHost.at) < namesHostFresh {
		return namesHost.names
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	// One that does not answer now is what it was: another answer would make every container anew.
	if info, err := c.InfoAPI(ctx); err == nil {
		namesHost.names = IsRancher(info.OS)
	}
	namesHost.at = time.Now()
	return namesHost.names
}

// extraHosts are the ones of a container on this engine.
func (c *Client) extraHosts(ctx context.Context, hosts []string) []string {
	if !slices.Contains(hosts, hostGatewayEntry) || !c.namesHost(ctx) {
		return hosts
	}
	return slices.DeleteFunc(slices.Clone(hosts), func(h string) bool { return h == hostGatewayEntry })
}
