package docker

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"strings"
	"time"
)

// An image run only to look into it: a container whose first process waits instead of the image's
// own program, so that a terminal can be opened in it whatever that program does. The image's shell
// waits where it has one; one without a shell (distroless, scratch) is given busybox, put into this
// container alone.

const (
	// DebugLabel marks a container that waits: debugOwn or debugTools.
	DebugLabel = "com.rihtim.debug"
	debugOwn   = "image"
	debugTools = "busybox"

	// toolsImage has a busybox that needs no library of the image it is put in.
	toolsImage = "busybox:stable-musl"
	toolsDir   = "/.rihtim/bin"

	// waitSettle is how long a container is given to end, when what it waits with cannot run.
	waitSettle = 300 * time.Millisecond
)

// errEnded is a container that was to wait and did not.
var errEnded = errors.New("it does not stay up: neither its shell nor the tools for it can run on this engine")

// waitScript waits with what the image has: sleep, tail, or the shell itself, reading an input that
// never comes.
const waitScript = `sleep 2147483647 2>/dev/null; tail -f /dev/null 2>/dev/null; while :; do read -r _ || exit 1; done`

// waiting is the create request of the spec's container, waiting in the shell given.
func (s RunSpec) waiting(tools bool) (map[string]any, error) {
	// Whatever the form says about starting the program is not for this container.
	s.Command, s.Entrypoint, s.Restart, s.TTY = "", "", "no", false
	b, err := s.body()
	if err != nil {
		return nil, err
	}
	shell, label := "/bin/sh", debugOwn
	if tools {
		shell, label = toolsDir+"/sh", debugTools
		b["Entrypoint"], b["Cmd"] = []string{toolsDir + "/sleep"}, []string{"2147483647"}
	} else {
		b["Entrypoint"], b["Cmd"] = []string{shell}, []string{"-c", waitScript}
	}
	b["OpenStdin"] = true
	b["Labels"] = map[string]string{DebugLabel: label}
	b["Healthcheck"] = map[string]any{"Test": []string{"NONE"}} // nothing it checks runs
	b["StopSignal"] = "SIGKILL"                                 // a first process that waits ignores the others
	return b, nil
}

// noShell tells that the engine could not start the image's shell: it is not there, or not for this
// engine. The engine names what it could not start; an error about anything else is not about it.
func noShell(err error) bool {
	var refused *APIError
	return errors.As(err, &refused) && strings.Contains(refused.Error(), "/bin/sh")
}

// runWaiting makes and starts the spec's container without its program.
func (c *Client) runWaiting(ctx context.Context, s RunSpec) (Created, error) {
	made, err := c.startWaiting(ctx, s, false)
	if err != nil && (noShell(err) || errors.Is(err, errEnded)) {
		made, err = c.startWaiting(ctx, s, true)
	}
	return made, err
}

func (c *Client) startWaiting(ctx context.Context, s RunSpec, tools bool) (Created, error) {
	body, err := s.waiting(tools)
	if err != nil {
		return Created{}, err
	}
	var before func(id string) error
	if tools {
		before = func(id string) error { return c.putTools(ctx, id) }
	}
	made, err := c.createStart(ctx, s.Name, body, before)
	if err != nil {
		return made, err
	}
	// A shell of another architecture, or one whose libraries are not there, ends at once.
	select {
	case <-ctx.Done():
	case <-time.After(waitSettle):
	}
	d, err := c.ContainerDetailsAPI(ctx, made.ID)
	switch {
	case ctx.Err() != nil:
		err = ctx.Err()
	case gone(err) || err == nil && !d.Running:
		err = fmt.Errorf("%s: %w", s.Image, errEnded)
	default:
		return made, nil // it runs, or the engine did not say: the terminal will tell
	}
	if rmErr := c.removeMade(ctx, made.ID); rmErr != nil {
		return Created{}, fmt.Errorf("%w (and its container could not be removed: %v)", err, rmErr)
	}
	return Created{}, err
}

// putTools copies busybox into a container that has not started yet.
func (c *Client) putTools(ctx context.Context, id string) error {
	if err := c.ensureTool(ctx, toolsImage); err != nil {
		return fmt.Errorf("the image has no shell, and the tools for it could not be had: %w", err)
	}
	var from struct {
		ID string `json:"Id"`
	}
	body := map[string]any{"Image": toolsImage, "Labels": map[string]string{InternalLabel: "true"}}
	if err := c.DoJSON(ctx, http.MethodPost, "/containers/create", body, &from); err != nil {
		return err
	}
	defer c.RemoveHelper(context.WithoutCancel(ctx), from.ID)
	e := &engine{host: c.EffectiveHost(), client: c.httpClient, raw: c}
	src, err := e.archive(ctx, http.MethodGet, from.ID, "/bin", nil)
	if err != nil {
		return err
	}
	defer src.Body.Close()
	r, w := io.Pipe()
	go func() { w.CloseWithError(retarTools(w, src.Body)) }()
	resp, err := e.archive(ctx, http.MethodPut, id, "/", r)
	r.CloseWithError(errors.New("closed"))
	if err != nil {
		return err
	}
	return resp.Body.Close()
}

// retarTools rewrites the archive of busybox's /bin to one that unpacks into toolsDir from the root.
func retarTools(w io.Writer, r io.Reader) error {
	out := tar.NewWriter(w)
	at := strings.TrimPrefix(toolsDir, "/")
	for _, dir := range []string{path.Dir(at), at} {
		if err := out.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: dir + "/", Mode: 0o755}); err != nil {
			return err
		}
	}
	in := tar.NewReader(r)
	for {
		h, err := in.Next()
		if err == io.EOF {
			return out.Close()
		}
		if err != nil {
			return err
		}
		name := path.Base(path.Clean(h.Name))
		if h.Typeflag != tar.TypeReg && h.Typeflag != tar.TypeLink && h.Typeflag != tar.TypeSymlink || path.Dir(path.Clean(h.Name)) != "bin" {
			continue
		}
		n := &tar.Header{Typeflag: h.Typeflag, Name: at + "/" + name, Mode: 0o755, Size: h.Size}
		switch h.Typeflag {
		case tar.TypeLink:
			n.Linkname, n.Size = at+"/"+path.Base(h.Linkname), 0
		case tar.TypeSymlink:
			n.Linkname, n.Size = path.Base(h.Linkname), 0
		}
		if err := out.WriteHeader(n); err != nil {
			return err
		}
		if _, err := io.Copy(out, in); err != nil {
			return err
		}
	}
}

// shellIn is the shell of a container, and the PATH it needs ("": the image's own): that of the
// tools put into one whose image has none.
func (e *engine) shellIn(ctx context.Context, container string) (shell, paths string) {
	var raw struct {
		Config struct {
			Labels map[string]string
			Env    []string
		}
	}
	if err := e.get(ctx, "/containers/"+container+"/json", &raw); err != nil || raw.Config.Labels[DebugLabel] != debugTools {
		return "/bin/sh", ""
	}
	own := "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
	for _, kv := range raw.Config.Env {
		if v, ok := strings.CutPrefix(kv, "PATH="); ok && v != "" {
			own = v
		}
	}
	return toolsDir + "/sh", own + ":" + toolsDir
}
