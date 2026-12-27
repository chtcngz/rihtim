package ownengine

import (
	"bytes"
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
)

// The docker command on Windows names folders as Windows does. The engine sees the same folders under
// /mnt/c: they are translated on the way in, and back where the engine tells of them, so that whoever
// asks finds the folder it gave.

var (
	windowsPath = regexp.MustCompile(`^([A-Za-z]):(?:[\\/]|$)`)
	// As Git Bash writes it (//c/x), and as Docker Desktop names it inside.
	otherPath = regexp.MustCompile(`^(?:/run/desktop/mnt/host/|/host_mnt/|//)([A-Za-z])(/|$)`)
	// As Compose sends it where COMPOSE_CONVERT_WINDOWS_PATHS is set, which an engine in WSL needs.
	composePath = regexp.MustCompile(`^/([A-Za-z])/`)
	mounted     = regexp.MustCompile(`^/mnt/([a-z])(/|$)`)
)

func toLinux(p string) string {
	if m := windowsPath.FindStringSubmatch(p); m != nil {
		return strings.TrimSuffix("/mnt/"+strings.ToLower(m[1])+"/"+strings.TrimLeft(strings.ReplaceAll(p[2:], `\`, "/"), "/"), "/")
	}
	if m := otherPath.FindStringSubmatchIndex(p); m != nil {
		return "/mnt/" + strings.ToLower(p[m[2]:m[3]]) + p[m[3]:]
	}
	if m := composePath.FindStringSubmatch(p); m != nil {
		return "/mnt/" + strings.ToLower(m[1]) + p[2:]
	}
	return p
}

func toWindows(p string) string {
	if !mounted.MatchString(p) {
		return p
	}
	rest := strings.ReplaceAll(p[len("/mnt/c"):], "/", `\`)
	if rest == "" {
		rest = `\`
	}
	return strings.ToUpper(p[len("/mnt/"):len("/mnt/c")]) + ":" + rest
}

// bind translates the folder of a "folder:/in/the/container:ro".
func bind(b string, to func(string) string) string {
	from := 0
	if windowsPath.MatchString(b) {
		from = 2
	}
	i := strings.IndexByte(b[from:], ':')
	if i < 0 {
		return b
	}
	return to(b[:from+i]) + b[from+i:]
}

func binds(hc map[string]any, to func(string) string) {
	list, _ := hc["Binds"].([]any)
	for i := range list {
		if s, ok := list[i].(string); ok {
			list[i] = bind(s, to)
		}
	}
}

func mounts(of map[string]any, to func(string) string) {
	list, _ := of["Mounts"].([]any)
	for _, x := range list {
		if m, ok := x.(map[string]any); ok && m["Type"] == "bind" {
			if s, ok := m["Source"].(string); ok {
				m["Source"] = to(s)
			}
		}
	}
}

// change gives body with do made to it; one that is not a JSON of that form stays as it is.
func change[T any](body []byte, do func(T)) []byte {
	var v T
	d := json.NewDecoder(bytes.NewReader(body))
	d.UseNumber()
	if d.Decode(&v) != nil {
		return body
	}
	do(v)
	var out bytes.Buffer
	e := json.NewEncoder(&out)
	e.SetEscapeHTML(false)
	if e.Encode(v) != nil {
		return body
	}
	return out.Bytes()
}

const hostName = "host.docker.internal"

// forCreate is the body of a container's creation as the engine is to have it.
func forCreate(body []byte) []byte {
	return change(body, func(v map[string]any) {
		if v == nil { // null
			return
		}
		hc, _ := v["HostConfig"].(map[string]any)
		if hc == nil {
			hc = map[string]any{}
			v["HostConfig"] = hc
		}
		binds(hc, toLinux)
		mounts(hc, toLinux)
		// Known in every container without asking for it, as with Docker Desktop. A container in another
		// one's network has that one's names.
		if mode, _ := hc["NetworkMode"].(string); strings.HasPrefix(mode, "container:") {
			return
		}
		hosts, _ := hc["ExtraHosts"].([]any)
		for _, h := range hosts {
			if s, _ := h.(string); strings.HasPrefix(s, hostName+":") || strings.HasPrefix(s, hostName+"=") {
				return
			}
		}
		hc["ExtraHosts"] = append(hosts, hostName+":host-gateway")
	})
}

// forVolume is the same for a volume that is a folder of Windows (driver_opts: o: bind).
func forVolume(body []byte) []byte {
	return change(body, func(v map[string]any) {
		opts, _ := v["DriverOpts"].(map[string]any)
		if s, ok := opts["device"].(string); ok {
			opts["device"] = toLinux(s)
		}
	})
}

func back(v map[string]any) {
	if hc, ok := v["HostConfig"].(map[string]any); ok {
		binds(hc, toWindows)
		mounts(hc, toWindows)
	}
	mounts(v, toWindows)
}

var (
	createPath  = regexp.MustCompile(`^(?:/v[\d.]+)?/containers/create$`)
	volumePath  = regexp.MustCompile(`^(?:/v[\d.]+)?/volumes/create$`)
	startPath   = regexp.MustCompile(`^(/v[\d.]+)?/containers/([^/]+)/(?:re)?start$`)
	listPath    = regexp.MustCompile(`^(?:/v[\d.]+)?/containers/json$`)
	inspectPath = regexp.MustCompile(`^(?:/v[\d.]+)?/containers/[^/]+/json$`)
)

// rewrites gives how a request's body is translated; nil: it passes as it is.
func rewrites(r *http.Request) func([]byte) []byte {
	switch {
	case r.Method != http.MethodPost:
	case createPath.MatchString(r.URL.Path):
		return forCreate
	case volumePath.MatchString(r.URL.Path):
		return forVolume
	}
	return nil
}

// answers gives how an answer's body is translated back.
func answers(r *http.Request) func([]byte) []byte {
	if r.Method != http.MethodGet {
		return nil
	}
	var do func([]byte) []byte
	switch {
	case listPath.MatchString(r.URL.Path):
		do = func(b []byte) []byte {
			return change(b, func(l []map[string]any) {
				for _, v := range l {
					back(v)
				}
			})
		}
	case inspectPath.MatchString(r.URL.Path):
		do = func(b []byte) []byte { return change(b, back) }
	default:
		return nil
	}
	return func(b []byte) []byte {
		if !bytes.Contains(b, []byte(`/mnt/`)) { // most have none: they are not read
			return b
		}
		return do(b)
	}
}
