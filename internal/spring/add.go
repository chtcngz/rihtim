package spring

import (
	"context"
	"errors"
	"io"
	"maps"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/state"
)

// An Actuator or springdoc added to a service from outside: its libraries are mounted in the container, and the
// command that starts the service is told to load them too. Neither the project nor its image change.

// addedTo is the folder of the libraries in the container.
const addedTo = state.ActuatorTarget

var (
	jarArg     = regexp.MustCompile(`(^|\s)-jar\s+("[^"]+"|'[^']+'|[^\s"';]+)`)
	launchArg  = regexp.MustCompile(`org\.springframework\.boot\.loader\.(launch\.)?JarLauncher\b`)
	classArg   = regexp.MustCompile(`(^|\s)(-cp|-classpath|--class-path)\s+([^\s"';@$]+)`)
	ownLoading = regexp.MustCompile(`loader\.path|LOADER_PATH|PropertiesLauncher|WarLauncher|spring\.aot\.enabled=true|SPRING_AOT_ENABLED`)
)

func errCannotAdd() error {
	return errors.New(i18n.T("Rıhtım cannot add a library to the way this service starts. Add it to the project instead"))
}

// propertiesLauncher is Spring Boot's launcher that takes more libraries (loader.path).
func propertiesLauncher(version string) string {
	major, minor := release(version)
	if major > 3 || major == 3 && minor >= 2 {
		return "org.springframework.boot.loader.launch.PropertiesLauncher"
	}
	return "org.springframework.boot.loader.PropertiesLauncher"
}

func release(version string) (major, minor int) {
	p := strings.SplitN(version, ".", 3)
	if len(p) > 1 {
		major, _ = strconv.Atoi(p[0])
		minor, _ = strconv.Atoi(p[1])
	}
	return major, minor
}

// Command is the command with the added libraries, and the variables it needs. fat: a jar it names
// holds its libraries inside. It refuses a command it does not read as a whole (a script).
func Command(command []string, env map[string]string, app App, fat bool) ([]string, map[string]string, error) {
	if major, _ := release(app.Version); major < 2 {
		return nil, nil, errCannotAdd()
	}
	for k, v := range env {
		if ownLoading.MatchString(k) || ownLoading.MatchString(v) {
			return nil, nil, errCannotAdd()
		}
	}
	if ownLoading.MatchString(strings.Join(command, " ")) {
		return nil, nil, errCannotAdd()
	}
	launcher, libs := propertiesLauncher(app.Version), addedTo+"/*"
	loader := map[string]string{"LOADER_PATH": addedTo}
	out := slices.Clone(command)
	java := slices.IndexFunc(out, func(a string) bool { return a == "java" || strings.HasSuffix(a, "/java") })
	if java < 0 {
		// sh -c "exec java … -jar app.jar"
		for i, line := range out {
			if !strings.Contains(line, "java") || !strings.Contains(line, " ") {
				continue
			}
			var next string
			used := map[string]string{}
			switch {
			case len(jarArg.FindAllString(line, -1)) == 1 && fat:
				next, used = jarArg.ReplaceAllString(line, "$1-cp $2 "+launcher), loader
			case len(jarArg.FindAllString(line, -1)) == 1 && app.Main != "" && !strings.ContainsAny(jarArg.FindString(line), `"'`):
				next = jarArg.ReplaceAllString(line, "$1-cp $2:"+libs+" "+strings.ReplaceAll(app.Main, "$", "$$"))
			case launchArg.MatchString(line):
				next, used = launchArg.ReplaceAllString(line, launcher), loader
			case len(classArg.FindAllString(line, -1)) == 1:
				next = classArg.ReplaceAllString(line, "$1$2 $3:"+libs)
			default:
				return nil, nil, errCannotAdd()
			}
			out[i] = next
			return out, used, nil
		}
		return nil, nil, errCannotAdd()
	}
	for i := java + 1; i < len(out); i++ {
		last := i+1 == len(out)
		switch a := out[i]; {
		case launchArg.MatchString(a):
			out[i] = launcher
			return out, loader, nil
		case a == "-jar" && !last && fat:
			return slices.Concat(out[:i], []string{"-cp", out[i+1], launcher}, out[i+2:]), loader, nil
		case a == "-jar" && !last && app.Main != "":
			return slices.Concat(out[:i], []string{"-cp", out[i+1] + ":" + libs, app.Main}, out[i+2:]), map[string]string{}, nil
		case (a == "-cp" || a == "-classpath" || a == "--class-path") && !last:
			// A launcher after it finds the libraries its own way.
			if i+2 < len(out) && launchArg.MatchString(out[i+2]) {
				continue
			}
			if strings.HasPrefix(out[i+1], "@") {
				return nil, nil, errCannotAdd()
			}
			out[i+1] += ":" + libs
			return out, map[string]string{}, nil
		}
	}
	return nil, nil, errCannotAdd()
}

// libraries are the names of the jars the program has, and whether they are inside its own.
func libraries(ctx context.Context, command []string, workDir string, files containerFiles) (names []string, fat bool, err error) {
	abs := func(p string) string {
		if path.IsAbs(p) {
			return p
		}
		return path.Join("/", workDir, p)
	}
	add := func(list ...string) {
		for _, n := range list {
			if n = path.Base(n); strings.HasSuffix(n, ".jar") {
				names = append(names, n)
			}
		}
	}
	args := words(command)
	for i, a := range args {
		if launchArg.MatchString(a) {
			add(files.Names(abs("BOOT-INF/lib"))...)
			break
		}
		if i+1 == len(args) {
			break
		}
		if a == "-jar" {
			jar := abs(args[i+1])
			head, err := files.Head(jar, jarHead)
			if err != nil {
				return nil, false, err
			}
			m := Manifest(head)
			if strings.HasSuffix(m["Main-Class"], "WarLauncher") {
				return nil, false, errCannotAdd()
			}
			// One taken apart (jarmode=tools) names its libraries, next to it.
			if m["Start-Class"] == "" {
				add(strings.Fields(m["Class-Path"])...)
				break
			}
			s := &insideJar{}
			if err := docker.CopyFile(ctx, files.id, jar, s); err != nil {
				return nil, false, err
			}
			add(s.found...)
			return names, true, nil
		}
		if a == "-cp" || a == "-classpath" || a == "--class-path" {
			for _, p := range strings.Split(args[i+1], ":") {
				if dir, ok := strings.CutSuffix(p, "/*"); ok {
					add(files.Names(abs(dir))...)
				}
				add(p)
			}
			break
		}
	}
	if len(names) == 0 {
		return nil, false, errCannotAdd()
	}
	return names, false, nil
}

// insideJar picks the names of the libraries out of a jar that goes by.
type insideJar struct {
	rest  []byte
	found []string
}

var innerLib = regexp.MustCompile(`BOOT-INF/lib/([\w.+-]+?\.jar)`)

func (s *insideJar) Write(p []byte) (int, error) {
	const longest = 256
	data := append(s.rest, p...)
	for _, m := range innerLib.FindAllSubmatch(data, -1) {
		if n := string(m[1]); !slices.Contains(s.found, n) {
			s.found = append(s.found, n)
		}
	}
	s.rest = slices.Clone(data[max(0, len(data)-longest):])
	return len(p), nil
}

// Add prepares an Actuator or springdoc (part) for the service of a container, in the folder dir of this
// computer. was is what was added to it before, nil for nothing: it stays.
func (m *Manager) Add(ctx context.Context, d docker.ContainerDetails, was *state.Actuator, part, dir string, out io.Writer) (*state.Actuator, error) {
	app := m.Of(ctx, d)
	if !app.Spring {
		return nil, errCannotAdd()
	}
	add := &state.Actuator{Image: d.ImageID, Parts: map[string][]string{}}
	var have []string
	if was != nil && was.Image == d.ImageID {
		p, err := m.Program(ctx, d)
		if err != nil {
			return nil, err
		}
		have = p.Libs
		add.Command, add.Env, add.Parts = was.Command, was.Env, maps.Clone(was.Parts)
		if len(was.Parts) == 0 {
			files, err := os.ReadDir(dir)
			if err != nil {
				return nil, err
			}
			add.Parts = map[string][]string{state.ActuatorPart: {}}
			for _, f := range files {
				add.Parts[state.ActuatorPart] = append(add.Parts[state.ActuatorPart], f.Name())
			}
		}
	} else {
		command := append(slices.Clone(d.Entrypoint), d.Cmd...)
		libs, fat, err := libraries(ctx, command, d.WorkDir, containerFiles{ctx, d.ID})
		if err != nil {
			return nil, err
		}
		have = libs
		if add.Command, add.Env, err = Command(command, d.Env, app, fat); err != nil {
			return nil, err
		}
		if err := os.RemoveAll(dir); err != nil {
			return nil, err
		}
	}
	parts, pinned := actuatorParts(app.Version), false
	if part == state.DocsPart {
		if parts, pinned = docsParts(app.Version, have), true; parts == nil {
			return nil, errCannotAddDocs()
		}
	}
	files, err := collect(ctx, parts, pinned, have, dir, out)
	if err != nil {
		return nil, err
	}
	add.Parts[part] = files
	return add, nil
}

// CanAdd tells whether the command that starts the service can be given an Actuator.
func CanAdd(d docker.ContainerDetails, app App) bool {
	_, _, err := Command(append(slices.Clone(d.Entrypoint), d.Cmd...), d.Env, app, true)
	return err == nil
}
