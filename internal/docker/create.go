package docker

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Making things by hand, whatever the workspace: a container from an image (docker run -d), an empty
// volume, a network, and a container put on a network or taken off it.

// RunSpec is a container to make, as the form gives it: ports, variables and mounts are written as
// docker run takes them, one each.
type RunSpec struct {
	Image      string   `json:"image"`
	Name       string   `json:"name"`
	Command    string   `json:"command"`    // as in a shell: words, quotes; empty: the image's
	Entrypoint string   `json:"entrypoint"` // the same; empty: the image's
	Env        []string `json:"env"`        // KEY=value
	Ports      []string `json:"ports"`      // [ip:]host:container[/udp], or container alone (Docker picks)
	Mounts     []string `json:"mounts"`     // volume or folder:/target[:ro], or /target alone (anonymous)
	Network    string   `json:"network"`
	Restart    string   `json:"restart"` // no | always | unless-stopped | on-failure
	User       string   `json:"user"`
	WorkDir    string   `json:"workDir"`
	MemoryMB   int64    `json:"memoryMB"`
	CPUs       float64  `json:"cpus"`
	AutoRemove bool     `json:"autoRemove"`
	TTY        bool     `json:"tty"` // -it: for an image whose command is a shell
	Privileged bool     `json:"privileged"`
	Debug      bool     `json:"debug"` // the image's program is not started: the container waits for a terminal
}

// Created is a container made: its id, and what the engine warned about.
type Created struct {
	ID       string   `json:"id"`
	Warnings []string `json:"warnings"`
}

var (
	refPattern  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.\-:/@]*$`)
	namePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.\-]*$`)
	envPattern  = regexp.MustCompile(`^[^=\s]+=`)
)

// CheckRef tells what is wrong with an image reference: it goes into the engine's paths and the CLI's
// arguments, so nothing else may pass for one.
func CheckRef(ref string) error {
	if !refPattern.MatchString(ref) || strings.Contains(ref, "..") || strings.Contains(ref, "//") {
		return fmt.Errorf("%q is not an image's name, such as nginx:1.27 or registry.example.com/team/app:1.0", ref)
	}
	return nil
}

func checkName(kind, name string) error {
	if !namePattern.MatchString(name) {
		return fmt.Errorf("%s: letters, digits, _ . - only, beginning with a letter or a digit: %q", kind, name)
	}
	return nil
}

// engineClient is a client of the engine in use, local or remote.
func engineClient(ctx context.Context) (*Client, error) {
	e, err := newEngine(ctx)
	if err != nil {
		return nil, err
	}
	return e.raw, nil
}

// SplitArgs splits a command line into its words as a shell does: quotes and backslashes, no
// expansion of anything. A backslash before another character than a quote, a space or itself stays
// (C:\app).
func SplitArgs(line string) ([]string, error) {
	var out []string
	var cur strings.Builder
	in, quote := false, rune(0)
	rs := []rune(line)
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		switch {
		case r == '\\' && quote != '\'' && i+1 < len(rs) && strings.ContainsRune(`"' \`, rs[i+1]):
			i++
			cur.WriteRune(rs[i])
			in = true
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '"' || r == '\'':
			quote, in = r, true
		case r == ' ' || r == '\t' || r == '\n' || r == '\r':
			if in {
				out = append(out, cur.String())
				cur.Reset()
				in = false
			}
		default:
			cur.WriteRune(r)
			in = true
		}
	}
	if quote != 0 {
		return nil, errors.New("a quote is not closed")
	}
	if in {
		out = append(out, cur.String())
	}
	return out, nil
}

type portBinding struct {
	HostIP   string `json:"HostIp"`
	HostPort string `json:"HostPort"`
}

// parsePort reads "8080:80", "127.0.0.1:8080:80/udp", "[::1]:8080:80" or "80".
func parsePort(s string) (string, portBinding, error) {
	bad := func() (string, portBinding, error) {
		return "", portBinding{}, fmt.Errorf("port %q: such as 8080:80, 127.0.0.1:8080:80 or 53:53/udp", s)
	}
	num := func(v string) bool { n, err := strconv.Atoi(v); return err == nil && n > 0 && n < 65536 }
	rest, proto, ok := strings.Cut(s, "/")
	if !ok {
		proto = "tcp"
	}
	if proto = strings.ToLower(proto); proto != "tcp" && proto != "udp" && proto != "sctp" {
		return bad()
	}
	i := strings.LastIndex(rest, ":")
	inside := rest[i+1:]
	if !num(inside) {
		return bad()
	}
	b := portBinding{}
	if i >= 0 {
		b.HostPort = rest[:i]
		if j := strings.LastIndex(b.HostPort, ":"); j >= 0 {
			b.HostIP, b.HostPort = strings.Trim(b.HostPort[:j], "[]"), b.HostPort[j+1:]
			if net.ParseIP(b.HostIP) == nil {
				return bad()
			}
		}
		// Empty (127.0.0.1::80): Docker picks one.
		if b.HostPort != "" && !num(b.HostPort) {
			return bad()
		}
	}
	return inside + "/" + proto, b, nil
}

type mountSpec struct {
	Type     string `json:"Type"`
	Source   string `json:"Source,omitempty"`
	Target   string `json:"Target"`
	ReadOnly bool   `json:"ReadOnly,omitempty"`
}

var drivePath = regexp.MustCompile(`^[A-Za-z]:[\\/]`)

// parseMount reads "data:/var/lib/data", "C:\site:/usr/share/nginx/html:ro" or "/data".
func parseMount(s string) (mountSpec, error) {
	bad := func(why string) (mountSpec, error) { return mountSpec{}, fmt.Errorf("mount %q: %s", s, why) }
	drive, rest := "", s
	if drivePath.MatchString(s) {
		drive, rest = s[:2], s[2:]
	}
	parts := strings.Split(rest, ":")
	m := mountSpec{Type: "volume"}
	if len(parts) > 1 {
		switch last := parts[len(parts)-1]; last {
		case "ro", "rw":
			m.ReadOnly = last == "ro"
			parts = parts[:len(parts)-1]
		}
	}
	switch {
	case len(parts) == 1 && drive == "":
		m.Target = parts[0]
	case len(parts) == 2:
		m.Source, m.Target = drive+parts[0], parts[1]
		if m.Source == "" {
			return bad("a volume's name or a folder before the :")
		}
	default:
		return bad("such as data:/var/lib/data or C:\\site:/site:ro")
	}
	if !path.IsAbs(m.Target) || path.Clean(m.Target) == "/" {
		return bad("the path in the container begins with /, and is not / itself")
	}
	switch {
	case drive != "" || strings.HasPrefix(m.Source, "/"):
		m.Type = "bind"
	case strings.HasPrefix(m.Source, ".") || strings.HasPrefix(m.Source, "~") || strings.ContainsAny(m.Source, `/\`):
		return bad("a folder is given by its full path")
	case m.Source != "":
		if err := checkName("volume", m.Source); err != nil {
			return mountSpec{}, err
		}
	}
	return m, nil
}

// body is the spec as the engine's create call takes it.
func (s RunSpec) body() (map[string]any, error) {
	if err := CheckRef(s.Image); err != nil {
		return nil, err
	}
	if s.Name != "" {
		if err := checkName("name", s.Name); err != nil {
			return nil, err
		}
	}
	cmd, err := SplitArgs(s.Command)
	if err != nil {
		return nil, fmt.Errorf("command: %w", err)
	}
	entry, err := SplitArgs(s.Entrypoint)
	if err != nil {
		return nil, fmt.Errorf("entrypoint: %w", err)
	}
	env := []string{}
	for _, kv := range s.Env {
		if strings.TrimSpace(kv) == "" {
			continue
		}
		if !envPattern.MatchString(kv) {
			return nil, fmt.Errorf("variable %q: NAME=value", kv)
		}
		env = append(env, kv)
	}
	exposed, bindings := map[string]any{}, map[string][]portBinding{}
	for _, p := range s.Ports {
		if p = strings.TrimSpace(p); p == "" {
			continue
		}
		inside, b, err := parsePort(p)
		if err != nil {
			return nil, err
		}
		exposed[inside] = map[string]any{}
		bindings[inside] = append(bindings[inside], b)
	}
	mounts := []mountSpec{}
	targets := map[string]bool{}
	for _, v := range s.Mounts {
		if v = strings.TrimSpace(v); v == "" {
			continue
		}
		m, err := parseMount(v)
		if err != nil {
			return nil, err
		}
		if t := path.Clean(m.Target); targets[t] {
			return nil, fmt.Errorf("two mounts at %s", t)
		} else {
			targets[t] = true
		}
		mounts = append(mounts, m)
	}
	restart := s.Restart
	switch restart {
	case "":
		restart = "no"
	case "no", "always", "unless-stopped", "on-failure":
	default:
		return nil, fmt.Errorf("restart policy %q: no, always, unless-stopped or on-failure", restart)
	}
	if s.AutoRemove && restart != "no" {
		return nil, errors.New("a container removed when it stops cannot have a restart policy")
	}
	if s.MemoryMB < 0 || (s.MemoryMB > 0 && s.MemoryMB < 6) {
		return nil, errors.New("memory: 6 MB at least, 0: no limit")
	}
	if s.CPUs < 0 || math.IsNaN(s.CPUs) || math.IsInf(s.CPUs, 0) {
		return nil, errors.New("CPUs: a number such as 1.5, 0: no limit")
	}
	host := map[string]any{
		"PortBindings":  bindings,
		"Mounts":        mounts,
		"RestartPolicy": map[string]any{"Name": restart},
		"AutoRemove":    s.AutoRemove,
		"Privileged":    s.Privileged,
		"Memory":        s.MemoryMB << 20,
		"NanoCpus":      int64(math.Round(s.CPUs * 1e9)),
	}
	if s.Network != "" {
		host["NetworkMode"] = s.Network
	}
	b := map[string]any{
		"Image": s.Image, "Env": env, "ExposedPorts": exposed, "HostConfig": host,
		"User": s.User, "WorkingDir": s.WorkDir, "Tty": s.TTY, "OpenStdin": s.TTY,
	}
	if len(cmd) > 0 {
		b["Cmd"] = cmd
	}
	if len(entry) > 0 {
		b["Entrypoint"] = entry
	}
	return b, nil
}

// Check tells what is wrong with the spec, before anything is pulled or made for it.
func (s RunSpec) Check() error {
	_, err := s.body()
	return err
}

// RunContainer makes the container and starts it. One that does not start (its port is taken) is
// removed again, so that the same name can be tried once more. The image is to be there already.
func RunContainer(ctx context.Context, s RunSpec) (Created, error) {
	body, err := s.body()
	if err != nil {
		return Created{}, err
	}
	c, err := engineClient(ctx)
	if err != nil {
		return Created{}, err
	}
	if s.Debug {
		return c.runWaiting(ctx, s)
	}
	return c.createStart(ctx, s.Name, body, nil)
}

// createStart makes a container and starts it; before, where given, prepares it in between. One that
// does not start is removed.
func (c *Client) createStart(ctx context.Context, name string, body map[string]any, before func(id string) error) (Created, error) {
	p := "/containers/create"
	if name != "" {
		p += "?name=" + url.QueryEscape(name)
	}
	var made struct {
		ID       string `json:"Id"`
		Warnings []string
	}
	// Not cancelled on its way: the engine would make the container all the same, and its id would not
	// be known here to remove it.
	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
	defer cancel()
	if err := c.DoJSON(cctx, http.MethodPost, p, body, &made); err != nil {
		return Created{}, err
	}
	err := ctx.Err()
	if err == nil && before != nil {
		err = before(made.ID)
	}
	if err == nil {
		err = c.DoJSON(ctx, http.MethodPost, "/containers/"+made.ID+"/start", nil, nil)
	}
	if err != nil {
		if rmErr := c.removeMade(ctx, made.ID); rmErr != nil {
			return Created{}, fmt.Errorf("%w (and the container made for it could not be removed: %v)", err, rmErr)
		}
		return Created{}, err
	}
	if made.Warnings == nil {
		made.Warnings = []string{}
	}
	return Created{ID: made.ID, Warnings: made.Warnings}, nil
}

// removeMade removes a container that was just made, with its unnamed volumes, and returns once it is
// gone: the engine may be removing it already (AutoRemove), and its name is taken until then.
func (c *Client) removeMade(ctx context.Context, id string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
	defer cancel()
	for {
		err := c.DoJSON(ctx, http.MethodDelete, "/containers/"+id+"?force=1&v=1", nil, nil)
		if gone(err) {
			return nil
		}
		var refused *APIError
		if !errors.As(err, &refused) || refused.Status != http.StatusConflict {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// gone tells that the engine does not have what was asked about.
func gone(err error) bool {
	var refused *APIError
	return errors.As(err, &refused) && refused.Status == http.StatusNotFound
}

// HasImage tells whether the engine has the image. An engine that does not answer is an error, not a
// missing image.
func HasImage(ctx context.Context, ref string) (bool, error) {
	if err := CheckRef(ref); err != nil {
		return false, err
	}
	c, err := engineClient(ctx)
	if err != nil {
		return false, err
	}
	err = c.DoJSON(ctx, http.MethodGet, "/images/"+ref+"/json", nil, nil)
	var refused *APIError
	if errors.As(err, &refused) && refused.Status == http.StatusNotFound {
		return false, nil
	}
	return err == nil, err
}

// ImageDefaults is what an image says about running it: what the form begins with.
type ImageDefaults struct {
	Ports      []string `json:"ports"` // 80/tcp
	Volumes    []string `json:"volumes"`
	Env        []string `json:"env"`
	Command    []string `json:"command"`
	Entrypoint []string `json:"entrypoint"`
	WorkDir    string   `json:"workDir"`
	User       string   `json:"user"`
}

func GetImageDefaults(ctx context.Context, ref string) (ImageDefaults, error) {
	if err := CheckRef(ref); err != nil {
		return ImageDefaults{}, err
	}
	c, err := engineClient(ctx)
	if err != nil {
		return ImageDefaults{}, err
	}
	var raw struct {
		Config struct {
			ExposedPorts map[string]any
			Volumes      map[string]any
			Env          []string
			Cmd          []string
			Entrypoint   []string
			WorkingDir   string
			User         string
		}
	}
	if err := c.DoJSON(ctx, http.MethodGet, "/images/"+ref+"/json", nil, &raw); err != nil {
		return ImageDefaults{}, err
	}
	return ImageDefaults{
		Ports: sortedKeys(raw.Config.ExposedPorts), Volumes: sortedKeys(raw.Config.Volumes),
		Env: orEmpty(raw.Config.Env), Command: orEmpty(raw.Config.Cmd), Entrypoint: orEmpty(raw.Config.Entrypoint),
		WorkDir: raw.Config.WorkingDir, User: raw.Config.User,
	}, nil
}

func sortedKeys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func orEmpty(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// CreateVolume makes an empty volume. The engine answers with the one that is there when the name is
// taken: that is said, rather than passed for a new one.
func CreateVolume(ctx context.Context, name string) error {
	if err := checkName("name", name); err != nil {
		return err
	}
	c, err := engineClient(ctx)
	if err != nil {
		return err
	}
	err = c.DoJSON(ctx, http.MethodGet, "/volumes/"+url.PathEscape(name), nil, nil)
	var refused *APIError
	switch {
	case err == nil:
		return fmt.Errorf("there is a volume named %s already", name)
	case !errors.As(err, &refused) || refused.Status != http.StatusNotFound:
		return err
	}
	return c.DoJSON(ctx, http.MethodPost, "/volumes/create", map[string]any{"Name": name}, nil)
}

// NetworkSpec is a network to make; an empty subnet and gateway are Docker's to pick.
type NetworkSpec struct {
	Name       string `json:"name"`
	Driver     string `json:"driver"`
	Subnet     string `json:"subnet"`
	Gateway    string `json:"gateway"`
	Internal   bool   `json:"internal"` // no way out to the internet
	Attachable bool   `json:"attachable"`
	IPv6       bool   `json:"ipv6"`
}

func (n NetworkSpec) check() error {
	if err := checkName("name", n.Name); err != nil {
		return err
	}
	if n.Subnet == "" {
		if n.Gateway != "" {
			return errors.New("a gateway is given together with its subnet")
		}
		return nil
	}
	ip, sub, err := net.ParseCIDR(n.Subnet)
	if err != nil || !ip.Equal(sub.IP) {
		return fmt.Errorf("subnet %q: such as 172.30.0.0/16", n.Subnet)
	}
	if n.Gateway != "" {
		if gw := net.ParseIP(n.Gateway); gw == nil || !sub.Contains(gw) {
			return fmt.Errorf("gateway %q is not an address of %s", n.Gateway, n.Subnet)
		}
	}
	return nil
}

func CreateNetwork(ctx context.Context, n NetworkSpec) error {
	if err := n.check(); err != nil {
		return err
	}
	c, err := engineClient(ctx)
	if err != nil {
		return err
	}
	if n.Driver == "" {
		n.Driver = "bridge"
	}
	body := map[string]any{
		"Name": n.Name, "Driver": n.Driver, "Internal": n.Internal, "Attachable": n.Attachable, "EnableIPv6": n.IPv6,
		"CheckDuplicate": true, // engines before 25 make a second one of the same name without it
	}
	if n.Subnet != "" {
		pool := map[string]string{"Subnet": n.Subnet}
		if n.Gateway != "" {
			pool["Gateway"] = n.Gateway
		}
		body["IPAM"] = map[string]any{"Config": []any{pool}}
	}
	return c.DoJSON(ctx, http.MethodPost, "/networks/create", body, nil)
}

// ConnectNetwork puts a container on a network, answering there to the aliases too.
func ConnectNetwork(ctx context.Context, network, container string, aliases []string) error {
	c, err := engineClient(ctx)
	if err != nil {
		return err
	}
	names := []string{}
	for _, a := range aliases {
		if a = strings.TrimSpace(a); a == "" {
			continue
		}
		if err := checkName("alias", a); err != nil {
			return err
		}
		names = append(names, a)
	}
	return c.DoJSON(ctx, http.MethodPost, "/networks/"+url.PathEscape(network)+"/connect",
		map[string]any{"Container": container, "EndpointConfig": map[string]any{"Aliases": names}}, nil)
}

func DisconnectNetwork(ctx context.Context, network, container string) error {
	c, err := engineClient(ctx)
	if err != nil {
		return err
	}
	return c.DoJSON(ctx, http.MethodPost, "/networks/"+url.PathEscape(network)+"/disconnect", map[string]any{"Container": container}, nil)
}
