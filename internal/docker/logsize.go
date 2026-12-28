package docker

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Log sizes the engine's computer has to tell. A container's LogPath is a path on the engine's
// computer: on Linux, where Rıhtım runs beside the engine, it is read directly. Docker Desktop
// (Windows, macOS) keeps it in its Linux VM, where this computer cannot see it, so a short-lived
// helper container on the engine reads the sizes there: it shares the engine's process list
// (--pid=host) and looks at the files through dockerd's own root, /proc/<dockerd>/root, which
// is where LogPath points whatever the VM's layout.

const (
	// HelperLabel marks Rıhtım's own short-lived containers; they are left out of the lists.
	HelperLabel    = "rihtim.helper"
	logHelperImage = "alpine"
	logHelperTag   = "latest"
	// logSizeTTL: each read starts a container, which is not free on the engine, and a log's size
	// shown a minute or two late tells the same.
	logSizeTTL      = 2 * time.Minute
	logHelperBudget = 45 * time.Second
)

// logSizeScript prints "<size> <path>" for each path given that exists, as dockerd sees it.
const logSizeScript = `p=1
for d in /proc/[0-9]*; do
  c=$(cat "$d/comm" 2>/dev/null) || continue
  if [ "$c" = dockerd ]; then p=${d#/proc/}; break; fi
done
r=/proc/$p/root
for f in "$@"; do
  s=$(stat -c %s "$r$f" 2>/dev/null) && echo "$s $f"
done
exit 0`

// isDesktopEngine tells whether the engine is Docker Desktop's, whose files are in its VM.
func isDesktopEngine(info *Info) bool {
	return info != nil && strings.Contains(strings.ToLower(info.OS), "docker desktop")
}

// LogSizesViaHelper reads the sizes of the given log files on the engine's computer with a
// helper container. A path that is not there is left out of the result.
func (c *Client) LogSizesViaHelper(ctx context.Context, paths []string) (map[string]int64, error) {
	if len(paths) == 0 {
		return map[string]int64{}, nil
	}
	if !c.helperSwept.Swap(true) {
		c.sweepHelpers(ctx)
	}
	if err := c.ensureImage(ctx, logHelperImage, logHelperTag); err != nil {
		return nil, err
	}
	cmd := append([]string{"sh", "-c", logSizeScript, "sh"}, paths...)
	body := map[string]any{
		"Image":           logHelperImage + ":" + logHelperTag,
		"Cmd":             cmd,
		"Labels":          map[string]string{HelperLabel: "log-size"},
		"NetworkDisabled": true,
		"HostConfig": map[string]any{
			"PidMode":     "host",
			"CapAdd":      []string{"SYS_PTRACE"},
			"SecurityOpt": []string{"apparmor=unconfined"},
			"NetworkMode": "none",
			"LogConfig":   map[string]any{"Type": "json-file"},
		},
	}
	var created struct {
		ID string `json:"Id"`
	}
	if err := c.DoJSON(ctx, "POST", "/containers/create", body, &created); err != nil {
		c.helperSwept.Store(false) // its answer can be lost as the engine stops
		return nil, fmt.Errorf("log size helper: %w", err)
	}
	defer func() {
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if c.DoJSON(rctx, "DELETE", "/containers/"+created.ID+"?force=1&v=1", nil, nil) != nil {
			c.helperSwept.Store(false) // the engine stopped meanwhile: the next read removes it
		}
	}()
	if err := c.DoJSON(ctx, "POST", "/containers/"+created.ID+"/start", nil, nil); err != nil {
		return nil, fmt.Errorf("log size helper: %w", err)
	}
	if err := c.DoJSON(ctx, "POST", "/containers/"+created.ID+"/wait", nil, nil); err != nil {
		return nil, fmt.Errorf("log size helper: %w", err)
	}
	resp, err := c.DoRaw(ctx, "GET", "/containers/"+created.ID+"/logs?stdout=1&stderr=1", nil)
	if err != nil {
		return nil, fmt.Errorf("log size helper: %w", err)
	}
	defer resp.Body.Close()
	var stdout, stderr bytes.Buffer
	if err := demuxTo(resp.Body, &stdout, &stderr, 4<<20); err != nil {
		return nil, fmt.Errorf("log size helper: %w", err)
	}
	return parseLogSizes(stdout.String()), nil
}

// sweepHelpers removes log-size helpers that a Rıhtım which quit while one ran left behind (its
// deferred removal never ran): only Rıhtım's helpers, by their label, and only ones not running.
func (c *Client) sweepHelpers(ctx context.Context) {
	// Not through ContainersAPI: it leaves the helpers out.
	filters, _ := json.Marshal(map[string][]string{
		"label":  {HelperLabel + "=log-size"},
		"status": {"created", "exited", "dead"},
	})
	var left []struct {
		ID     string            `json:"Id"`
		Labels map[string]string `json:"Labels"`
	}
	if c.DoJSON(ctx, "GET", "/containers/json?all=1&filters="+url.QueryEscape(string(filters)), nil, &left) != nil {
		return
	}
	for _, h := range left {
		if h.Labels[HelperLabel] != "log-size" {
			continue
		}
		_ = c.DoJSON(ctx, "DELETE", "/containers/"+url.PathEscape(h.ID)+"?force=1&v=1", nil, nil)
	}
}

// parseLogSizes reads the helper's "<size> <path>" lines.
func parseLogSizes(out string) map[string]int64 {
	sizes := map[string]int64{}
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), "\r")
		n, p, ok := strings.Cut(line, " ")
		if !ok || p == "" {
			continue
		}
		size, err := strconv.ParseInt(n, 10, 64)
		if err != nil {
			continue
		}
		sizes[p] = size
	}
	return sizes
}

// ensureImage pulls image:tag when the engine does not have it.
// imageEnsurer, where it is set (SetImageEnsurer), pulls the helpers' images through the
// registries Rıhtım pulls from.
var imageEnsurer func(ctx context.Context, c *Client, image, reason string) error

// SetImageEnsurer has Rıhtım's own helper images (the log sizes' alpine) pulled by f (internal/pull)
// rather than straight from Docker Hub.
func SetImageEnsurer(f func(ctx context.Context, c *Client, image, reason string) error) {
	imageEnsurer = f
}

// LogHelperImage is the helper image log sizes run (to prepare it ahead of time).
func LogHelperImage() string { return logHelperImage + ":" + logHelperTag }

func (c *Client) ensureImage(ctx context.Context, image, tag string) error {
	if err := c.DoJSON(ctx, "GET", "/images/"+image+":"+tag+"/json", nil, nil); err == nil {
		return nil
	}
	if e := imageEnsurer; e != nil {
		return e(ctx, c, image+":"+tag, "log sizes")
	}
	resp, err := c.DoRaw(ctx, "POST", "/images/create?fromImage="+url.QueryEscape(image)+"&tag="+url.QueryEscape(tag), nil)
	if err != nil {
		return fmt.Errorf("pull %s:%s: %w", image, tag, err)
	}
	defer resp.Body.Close()
	dec := json.NewDecoder(resp.Body)
	for {
		var msg struct {
			Error string `json:"error"`
		}
		if err := dec.Decode(&msg); err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return fmt.Errorf("pull %s:%s: %w", image, tag, err)
		}
		if msg.Error != "" {
			return fmt.Errorf("pull %s:%s: %s", image, tag, msg.Error)
		}
	}
}
