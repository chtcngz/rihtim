package report

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	goruntime "runtime"
	"runtime/pprof"
	"sort"
	"strings"
	"time"

	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/host"
	"github.com/shirou/gopsutil/v4/mem"

	"github.com/chtcngz/rihtim/internal/anon"
	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/generate"
	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/run"
)

// Variables that change how Docker, Compose and the network behave.
var watchedEnv = []string{"DOCKER_", "COMPOSE_", "BUILDKIT_", "HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "ALL_PROXY", "WSL_", "WSLENV", "RIHTIM_", "SSL_CERT"}

func computer(ctx context.Context, a *anon.Anon) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s/%s, %d processors, language %s\n", goruntime.GOOS, goruntime.GOARCH, goruntime.NumCPU(), i18n.Lang())
	if h, err := host.InfoWithContext(ctx); err == nil {
		fmt.Fprintf(&b, "%s version %s, kernel %s, up %s\n", h.Platform, h.PlatformVersion, h.KernelVersion, (time.Duration(h.Uptime) * time.Second).String())
	}
	if m, err := mem.VirtualMemoryWithContext(ctx); err == nil {
		fmt.Fprintf(&b, "memory: %d MB, %d MB free\n", m.Total>>20, m.Available>>20)
	}
	home, _ := os.UserHomeDir()
	places := []string{home, os.TempDir()}
	if goruntime.GOOS == "windows" {
		places = append(places, os.Getenv("SystemDrive")+`\`)
	}
	seen := map[string]bool{}
	for _, p := range places {
		if u, err := disk.UsageWithContext(ctx, p); err == nil {
			row := fmt.Sprintf("disk of %d GB, %d GB free", u.Total>>30, u.Free>>30)
			if !seen[row] {
				seen[row] = true
				b.WriteString(row + "\n")
			}
		}
	}
	for _, kv := range os.Environ() {
		k, v, _ := strings.Cut(kv, "=")
		for _, w := range watchedEnv {
			if strings.HasPrefix(strings.ToUpper(k), w) {
				fmt.Fprintf(&b, "%s=%s\n", k, a.Value(k, v))
				break
			}
		}
	}
	if goruntime.GOOS == "windows" {
		for _, args := range [][]string{{"--version"}, {"-l", "-v"}} {
			out, err := run.Output(ctx, "", "wsl.exe", args...)
			b.WriteString(said("wsl "+strings.Join(args, " "), distros(a, strings.ReplaceAll(out, "\x00", "")), err))
		}
	}
	return b.String()
}

// distros: a distribution's name may be somebody's own; Ubuntu-24.04 is not.
func distros(a *anon.Anon, list string) string {
	lines := strings.Split(list, "\n")
	for i, l := range lines {
		if f := strings.Fields(strings.Trim(l, "*\r ")); len(f) == 3 && (f[2] == "1" || f[2] == "2") {
			lines[i] = "  " + strings.Join([]string{a.Value("distro", f[0]), f[1], f[2]}, "  ")
			if strings.HasPrefix(l, "*") {
				lines[i] = "*" + lines[i][1:]
			}
		}
	}
	return strings.Join(lines, "\n")
}

func said(what, out string, err error) string {
	if err != nil {
		out = strings.TrimSpace(out + "\nfailed: " + err.Error())
	}
	return "--- " + what + "\n" + strings.TrimSpace(out) + "\n"
}

// Docker is the engine the docker commands go to, and its containers. logs: with the last lines of the
// ones that failed, which are the person's own programs' words.
func Docker(logs bool) Section {
	return Section{"Docker", func(ctx context.Context, a *anon.Anon) string {
		var b strings.Builder
		for _, args := range [][]string{{"version"}, {"compose", "version"}, {"info"}} {
			out, err := run.Output(ctx, "", "docker", args...)
			b.WriteString(said("docker "+strings.Join(args, " "), keyed(a, out), err))
			if err != nil && args[0] == "version" {
				return b.String() // the rest would wait and say the same
			}
		}
		const form = "{{.ID}}\t{{.Names}}\t{{.Image}}\t{{.State}}\t{{.Status}}\t{{.Ports}}"
		out, err := run.Output(ctx, "", "docker", "ps", "-a", "--no-trunc", "--format", form)
		rows := strings.Split(strings.TrimSpace(out), "\n")
		var list []string
		var bad []string
		for _, r := range rows {
			f := strings.Split(r, "\t")
			if len(f) < 6 {
				continue
			}
			a.LearnImage(f[2])
			a.Learn("container", f[1])
			list = append(list, strings.Join([]string{a.Value("container", f[1]), a.Value("image", f[2]), f[3], f[4], f[5]}, " | "))
			if !strings.HasPrefix(f[4], "Exited (0)") && f[3] != "running" && f[3] != "created" || strings.Contains(f[4], "unhealthy") {
				bad = append(bad, f[0])
			}
		}
		b.WriteString(said(fmt.Sprintf("containers (%d)", len(list)), strings.Join(list, "\n"), err))
		const why = "{{.Name}} exit={{.State.ExitCode}} oom={{.State.OOMKilled}} restarts={{.RestartCount}} policy={{.HostConfig.RestartPolicy.Name}} finished={{.State.FinishedAt}} error={{.State.Error}}"
		for _, id := range bad[:min(len(bad), 10)] {
			out, err := run.Output(ctx, "", "docker", "inspect", "-f", why, id)
			b.WriteString(said("a container that failed", strings.TrimPrefix(out, "/"), err))
			if logs {
				out, said2, err := both(ctx, "docker", "logs", "--tail", "40", id)
				b.WriteString(said("its last lines", said2+out, err))
			}
		}
		return b.String()
	}}
}

func both(ctx context.Context, name string, args ...string) (string, string, error) {
	cmd := run.Command(ctx, name, args...)
	var out, errs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errs
	err := cmd.Run()
	return out.String(), errs.String(), err
}

// keyed cleans "Name: value" rows by their names.
func keyed(a *anon.Anon, text string) string {
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		if k, v, ok := strings.Cut(l, ": "); ok {
			lines[i] = k + ": " + a.Value(strings.ToLower(strings.TrimSpace(k)), v)
		}
	}
	return strings.Join(lines, "\n")
}

// Workspace is the open workspace: its files, without what is in them that is its owner's.
func Workspace(root string, load func() (*config.Config, error)) Section {
	return Section{"The workspace", func(_ context.Context, a *anon.Anon) string {
		if root == "" {
			return "none is open"
		}
		c, err := load()
		var b strings.Builder
		b.WriteString("in " + a.Value("path", root) + "\n")
		files := []string{filepath.Join(root, config.FileName), filepath.Join(root, ".env")}
		if err != nil {
			fmt.Fprintf(&b, "it cannot be read: %v\n", err)
			a.LearnFiles(files...)
		} else {
			Learn(a, c)
			files = Files(c)
			fmt.Fprintf(&b, "%d services, gateway %s\n", len(c.Services), c.Gateway.Kind)
			for _, w := range append(append([]string{}, c.Warnings...), c.Notes...) {
				b.WriteString("warning: " + w + "\n")
			}
			files = append(files, generate.FilesOf(c.HomeDir()).Override)
		}
		for _, p := range files {
			data, err := os.ReadFile(p)
			if os.IsNotExist(err) {
				continue
			}
			b.WriteString(said(a.Value("path", p), a.Settings(p, string(data)), err))
		}
		return b.String()
	}}
}

// Files are the files that set a workspace up.
func Files(c *config.Config) []string {
	out := []string{}
	if c.File != "" {
		out = append(out, c.File)
	}
	dirs := []string{c.HomeDir(), c.Root}
	for _, f := range c.ComposeInputs {
		out = append(out, f)
		dirs = append(dirs, filepath.Dir(f))
	}
	for _, d := range dirs {
		out = append(out, filepath.Join(d, ".env"))
	}
	for _, s := range c.Services {
		for _, f := range s.EnvFiles {
			if !filepath.IsAbs(f) {
				f = filepath.Join(c.Root, f)
			}
			out = append(out, f)
		}
	}
	sort.Strings(out)
	n := 0
	for i, f := range out {
		if i == 0 || f != out[i-1] {
			out[n] = f
			n++
		}
	}
	return out[:n]
}

// Learn tells a of what a workspace names: from now on none of it is written as it is.
func Learn(a *anon.Anon, c *config.Config) {
	a.LearnPath(c.Root)
	a.LearnPath(c.HomeDir())
	a.Learn("project", c.Project)
	for _, s := range c.Services {
		a.Learn("service", s.Name, s.Short, s.Label())
		a.Learn("project", s.Group)
	}
	for v := range c.Volumes {
		a.Learn("volume", v)
	}
	for n := range c.Networks {
		a.Learn("network", n)
	}
	a.LearnFiles(Files(c)...)
}

// Doing is what every part of the program is at right now: where a window that hangs, hangs.
func Doing() Section {
	return Section{"What the program is doing", func(context.Context, *anon.Anon) string {
		var b bytes.Buffer
		_ = pprof.Lookup("goroutine").WriteTo(&b, 1)
		return tailStart(b.String(), 150<<10)
	}}
}

// Folder is a section made of the files make puts into a folder, each under its name.
func Folder(title string, fill func(ctx context.Context, dir string) error) Section {
	return Section{title, func(ctx context.Context, a *anon.Anon) string {
		dir, err := os.MkdirTemp("", "rihtim-report-")
		if err != nil {
			return err.Error()
		}
		defer os.RemoveAll(dir)
		var b strings.Builder
		if err := fill(ctx, dir); err != nil {
			fmt.Fprintf(&b, "failed: %v\n", err)
		}
		list, _ := os.ReadDir(dir)
		for _, e := range list {
			data, err := os.ReadFile(filepath.Join(dir, e.Name()))
			text := tail(string(data), otherLogs)
			if ext := filepath.Ext(e.Name()); ext == ".json" || ext == ".jsonl" {
				text = a.JSON([]byte(text))
			}
			b.WriteString(said(e.Name(), text, err))
		}
		return b.String()
	}}
}
