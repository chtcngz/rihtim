package docker

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/chtcngz/rihtim/internal/run"
)

// Builds: what was built on the engine (buildx keeps the history of every docker build and compose
// build), where a build's time went, and the builders. buildx alone knows these: it is the CLI that
// is asked.

// Build is a build of the history.
type Build struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Builder   string `json:"builder"`
	Status    string `json:"status"` // completed | running | error | canceled
	Started   string `json:"started"`
	Millis    int64  `json:"millis"` // how long it took; 0 while it runs
	Steps     int    `json:"steps"`
	Completed int    `json:"completed"`
	Cached    int    `json:"cached"`
}

var idPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.\-]*$`)

// buildArgs are the arguments of a buildx command on a builder; both names are checked: neither may
// pass for an option.
func buildArgs(builder, id string, args ...string) ([]string, error) {
	if builder != "" {
		if !idPattern.MatchString(builder) {
			return nil, fmt.Errorf("no such builder: %q", builder)
		}
		args = append(args, "--builder", builder)
	}
	if id != "" {
		if !idPattern.MatchString(id) {
			return nil, fmt.Errorf("no such build: %q", id)
		}
		args = append(args, id)
	}
	return append([]string{"buildx"}, args...), nil
}

// BuildHistory are the builds kept, the newest first; builder "": the one in use.
func BuildHistory(ctx context.Context, builder string) ([]Build, error) {
	args, err := buildArgs(builder, "", "history", "ls", "--format", "json")
	if err != nil {
		return nil, err
	}
	out, err := output(ctx, args...)
	if err != nil {
		return nil, buildxProblem(err)
	}
	return parseBuilds(out)
}

// How buildx, Docker's build tool, is brought up to date.
const (
	buildxDesktop = "to update docker buildx, update Docker Desktop, which brings it; without Docker Desktop, " +
		"download it from github.com/docker/buildx/releases and put it into the .docker/cli-plugins folder of your user folder as docker-buildx.exe (docker-buildx on macOS)"
	buildxLinux = "to update docker buildx, update the package docker-buildx-plugin (sudo apt install docker-buildx-plugin), " +
		"or download it from github.com/docker/buildx/releases to ~/.docker/cli-plugins/docker-buildx"
)

// BuildxHowTo says how to get a newer buildx on this computer.
func BuildxHowTo() string {
	if runtime.GOOS == "linux" {
		return buildxLinux
	}
	return buildxDesktop
}

// buildxProblem says what is missing where buildx is too old to have a history.
func buildxProblem(err error) error {
	if msg := err.Error(); strings.Contains(msg, "unknown command") || strings.Contains(msg, "is not a docker command") || strings.Contains(msg, "unknown flag") {
		return errors.Join(errors.New("the build history needs docker buildx 0.20 or newer"), errors.New(BuildxHowTo()))
	}
	return err
}

func parseBuilds(text string) ([]Build, error) {
	rows, err := jsonLines[struct {
		Ref       string `json:"ref"`
		Name      string `json:"name"`
		Status    string `json:"status"`
		Created   string `json:"created_at"`
		Completed string `json:"completed_at"`
		Steps     int    `json:"total_steps"`
		Done      int    `json:"completed_steps"`
		Cached    int    `json:"cached_steps"`
	}](text)
	if err != nil {
		return nil, err
	}
	list := make([]Build, 0, len(rows))
	for _, r := range rows {
		b := Build{ID: r.Ref, Name: r.Name, Status: strings.ToLower(r.Status), Started: r.Created, Steps: r.Steps, Completed: r.Done, Cached: r.Cached}
		// builder/node/id
		if parts := strings.Split(r.Ref, "/"); len(parts) == 3 {
			b.Builder, b.ID = parts[0], parts[2]
		}
		from, err1 := time.Parse(time.RFC3339Nano, r.Created)
		to, err2 := time.Parse(time.RFC3339Nano, r.Completed)
		if err1 == nil && err2 == nil && to.After(from) {
			b.Millis = to.Sub(from).Milliseconds()
		}
		list = append(list, b)
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].Started > list[j].Started })
	return list, nil
}

// BuildStep is a step of a build, with the time it took.
type BuildStep struct {
	Name   string `json:"name"`
	Millis int64  `json:"millis"`
	Cached bool   `json:"cached"`
	Error  string `json:"error"`
}

// BuildDetail is a build looked into: where it was built from, and its steps and log.
type BuildDetail struct {
	Context    string      `json:"context"`
	Dockerfile string      `json:"dockerfile"`
	Target     string      `json:"target"`
	Platforms  []string    `json:"platforms"`
	Error      string      `json:"error"`
	Steps      []BuildStep `json:"steps"`
	Log        string      `json:"log"`
	// The log's beginning is left out: it is longer than maxBuildLog.
	Cut bool `json:"cut"`
}

const maxBuildLog = 2 << 20

func InspectBuild(ctx context.Context, builder, id string) (BuildDetail, error) {
	if id == "" {
		return BuildDetail{}, errors.New("which build?")
	}
	args, err := buildArgs(builder, id, "history", "inspect", "--format", "json")
	if err != nil {
		return BuildDetail{}, err
	}
	out, err := output(ctx, args...)
	if err != nil {
		return BuildDetail{}, buildxProblem(err)
	}
	var raw struct {
		Context, Dockerfile, Target string
		Platform                    []string
		Error                       *struct{ Message string }
	}
	if err := json.Unmarshal([]byte(out), &raw); err != nil {
		return BuildDetail{}, fmt.Errorf("docker's output: %w", err)
	}
	d := BuildDetail{Context: raw.Context, Dockerfile: raw.Dockerfile, Target: raw.Target, Platforms: orEmpty(raw.Platform)}
	if raw.Error != nil {
		d.Error = raw.Error.Message
	}
	args, _ = buildArgs(builder, id, "history", "logs", "--progress", "plain")
	var log strings.Builder
	// The log comes on standard error. A build without one is still shown.
	if err := run.Stream(ctx, "", &log, "docker", args...); err != nil && log.Len() == 0 {
		log.WriteString(err.Error())
	}
	d.Log = log.String()
	d.Steps = parseSteps(d.Log)
	if n := len(d.Log); n > maxBuildLog {
		d.Log, d.Cut = strings.ToValidUTF8(d.Log[n-maxBuildLog:], ""), true
	}
	return d, nil
}

var (
	stepLine = regexp.MustCompile(`^#(\d+) (.*)$`)
	stepDone = regexp.MustCompile(`^DONE (\d+(?:\.\d+)?)s$`)
	// The time a line of a step's output came at: "12.31 Reading package lists...".
	stepOutput = regexp.MustCompile(`^\d+\.\d+ `)
)

// parseSteps reads a plain progress log: a step's first line is its name, and it ends with DONE and
// its time, CACHED or ERROR.
func parseSteps(log string) []BuildStep {
	steps := []BuildStep{}
	at := map[string]int{}
	sc := bufio.NewScanner(strings.NewReader(log))
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	for sc.Scan() {
		m := stepLine.FindStringSubmatch(strings.TrimRight(sc.Text(), "\r"))
		if m == nil {
			continue
		}
		i, known := at[m[1]]
		if !known {
			if stepOutput.MatchString(m[2]) || m[2] == "..." {
				continue
			}
			at[m[1]] = len(steps)
			steps = append(steps, BuildStep{Name: m[2]})
			continue
		}
		switch text := m[2]; {
		case text == "CACHED":
			steps[i].Cached = true
		case strings.HasPrefix(text, "ERROR: "):
			steps[i].Error = strings.TrimPrefix(text, "ERROR: ")
		default:
			if d := stepDone.FindStringSubmatch(text); d != nil {
				s, _ := strconv.ParseFloat(d[1], 64)
				steps[i].Millis = int64(s*1000 + 0.5)
			}
		}
	}
	return steps
}

// RemoveBuild takes a build out of the history; its image stays.
func RemoveBuild(ctx context.Context, builder, id string) error {
	if id == "" {
		return errors.New("which build?") // without one buildx would be asked for something else
	}
	args, err := buildArgs(builder, id, "history", "rm")
	if err != nil {
		return err
	}
	_, err = output(ctx, args...)
	return err
}

// Builder is one of buildx's.
type Builder struct {
	Name      string `json:"name"`
	Driver    string `json:"driver"`
	Current   bool   `json:"current"`
	Status    string `json:"status"` // its first node's: running, stopped, inactive…
	Version   string `json:"version"`
	Endpoint  string `json:"endpoint"`
	Platforms string `json:"platforms"`
	Error     string `json:"error"`
	// The engine's own, one for each docker context: not to be removed or stopped.
	Builtin bool `json:"builtin"`
}

func Builders(ctx context.Context) ([]Builder, error) {
	out, err := output(ctx, "buildx", "ls", "--format", "json")
	if err != nil {
		return nil, buildxProblem(err)
	}
	return parseBuilders(out)
}

func parseBuilders(text string) ([]Builder, error) {
	rows, err := jsonLines[struct {
		Name, Driver string
		Current      bool
		Err          json.RawMessage
		Nodes        []struct {
			Endpoint, Status, Version string
			Platforms                 []string
			Err                       json.RawMessage
		}
	}](text)
	if err != nil {
		return nil, err
	}
	said := func(raw json.RawMessage) string {
		var s string
		if json.Unmarshal(raw, &s) == nil {
			return s
		}
		var o struct{ Message string }
		_ = json.Unmarshal(raw, &o)
		return o.Message
	}
	list := []Builder{}
	for _, r := range rows {
		b := Builder{Name: r.Name, Driver: r.Driver, Current: r.Current, Builtin: r.Driver == "docker", Error: said(r.Err)}
		if len(r.Nodes) > 0 {
			n := r.Nodes[0]
			b.Status, b.Version, b.Endpoint, b.Platforms = n.Status, n.Version, n.Endpoint, strings.Join(n.Platforms, ", ")
			if b.Error == "" {
				b.Error = said(n.Err)
			}
		}
		list = append(list, b)
	}
	return list, nil
}

// BuilderAction does what is asked with a builder: use (docker build's from now on), start, stop, rm,
// prune (its cache).
func BuilderAction(ctx context.Context, out io.Writer, action, name string) error {
	if !idPattern.MatchString(name) {
		return fmt.Errorf("no such builder: %q", name)
	}
	var args []string
	switch action {
	case "use":
		// --default: for the docker context in use, as docker build looks for it.
		args = []string{"buildx", "use", "--default", name}
	case "start":
		args = []string{"buildx", "inspect", "--bootstrap", name}
	case "stop":
		args = []string{"buildx", "stop", name}
	case "rm":
		args = []string{"buildx", "rm", "--force", name}
	case "prune":
		args = []string{"buildx", "prune", "--force", "--builder", name}
	default:
		return fmt.Errorf("unknown action %q", action)
	}
	return run.Stream(ctx, "", out, "docker", args...)
}

// CreateBuilder makes a builder that runs BuildKit in a container of its own: it builds for several
// platforms at once and keeps a cache apart from the engine's.
func CreateBuilder(ctx context.Context, out io.Writer, name string, use bool) error {
	if err := checkName("name", name); err != nil {
		return err
	}
	list, err := Builders(ctx)
	if err != nil {
		return err
	}
	for _, b := range list {
		if b.Name == name {
			return fmt.Errorf("there is a builder named %s already", name)
		}
	}
	probes := buildxProbes(ctx)
	err = run.Stream(ctx, "", out, "docker", "buildx", "create", "--name", name, "--driver", "docker-container", "--bootstrap")
	if err != nil {
		// buildx notes it down before it starts it: cancelled or failed, it would stay in the list, unusable.
		undo, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		_, _ = output(undo, "buildx", "rm", "--force", name)
		removeProbes(undo, probes)
		return err
	}
	if use {
		return BuilderAction(ctx, out, "use", name)
	}
	return nil
}

// buildxProbes are the containers buildx made to try its image out in, never started and under a name
// docker made up (id -> true): it removes its own within a second, unless it is ended meanwhile.
func buildxProbes(ctx context.Context) map[string]bool {
	ids := map[string]bool{}
	out, _ := output(ctx, "ps", "-a", "--no-trunc", "--filter", "status=created", "--format", "{{.ID}} {{.Image}} {{.Names}}")
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) == 3 && strings.HasPrefix(f[1], "moby/buildkit:buildx-") && !strings.HasPrefix(f[2], "buildx_") {
			ids[f[0]] = true
		}
	}
	return ids
}

// removeProbes removes those that were not there before. One of another buildx at work just now is
// gone by itself after the wait.
func removeProbes(ctx context.Context, before map[string]bool) {
	left := buildxProbes(ctx)
	maps.DeleteFunc(left, func(id string, _ bool) bool { return before[id] })
	if len(left) == 0 {
		return
	}
	select {
	case <-ctx.Done():
	case <-time.After(3 * time.Second):
	}
	for id := range left {
		_, _ = output(ctx, "rm", "-v", id)
	}
}
