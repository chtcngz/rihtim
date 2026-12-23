package explorer

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"

	"github.com/shirou/gopsutil/v4/process"

	"github.com/chtcngz/rihtim/internal/docker"
)

// ownerLabel names the process that runs a tool: host/pid/start time. The
// start time tells a process from a later one given the same pid.
const ownerLabel = "com.rihtim.explorer.owner"

var thisOwner = sync.OnceValue(func() string {
	host, _ := os.Hostname()
	return fmt.Sprintf("%s/%d/%d", host, os.Getpid(), startTime(int32(os.Getpid())))
})

func startTime(pid int32) int64 {
	p, err := process.NewProcess(pid)
	if err != nil {
		return 0
	}
	at, err := p.CreateTime()
	if err != nil {
		return 0
	}
	return at
}

// ownerAlive tells whether the tool's owner may still run. Another computer's
// process cannot be checked, so its tools are left to it.
func ownerAlive(owner string) bool {
	parts := strings.Split(owner, "/")
	if len(parts) != 3 {
		return false
	}
	if host, _ := os.Hostname(); parts[0] != host {
		return true
	}
	pid, err := strconv.ParseInt(parts[1], 10, 32)
	if err != nil {
		return false
	}
	exists, err := process.PidExists(int32(pid))
	if err != nil {
		return true
	}
	at := startTime(int32(pid))
	return exists && (at == 0 || strconv.FormatInt(at, 10) == parts[2])
}

// othersTools are the internal containers another running Rıhtım has open.
func othersTools(ctx context.Context, eng Engine) (map[string]bool, error) {
	list, err := eng.ContainersFilteredAPI(ctx, false, map[string][]string{"label": {docker.InternalLabel + "=true"}})
	if err != nil {
		return nil, err
	}
	keep := map[string]bool{}
	for _, c := range list {
		if owner := c.Labels[ownerLabel]; owner != "" && ownerAlive(owner) {
			keep[c.ID] = true
		}
	}
	return keep, nil
}
