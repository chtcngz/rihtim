// Package spring is what Rıhtım does with a Spring Boot service through its Actuator: it tells one,
// reaches its endpoints without publishing them, and reads and changes its log levels.
package spring

import (
	"archive/zip"
	"bufio"
	"bytes"
	"compress/flate"
	"encoding/binary"
	"io"
	"path"
	"regexp"
	"slices"
	"strings"
)

// Files reads the container's files.
type Files interface {
	Head(p string, max int64) ([]byte, error)
	Names(dir string) []string
}

// App is what is known of a service's program.
type App struct {
	Spring  bool
	Version string // of Spring Boot; "" when it is not told
	Main    string // its main class, whose package is the developer's own code
}

// jarHead is enough for a jar's manifest: it is among a jar's first entries.
const jarHead = 256 << 10

var (
	bootJar  = regexp.MustCompile(`(?:^|[/:\s"])spring-boot-(\d+\.\d+\.\d+[\w.-]*?)\.jar`)
	launcher = regexp.MustCompile(`^org\.springframework\.boot\.loader\.(launch\.)?\w+Launcher$`)
)

// Detect tells a Spring Boot program by the command line that starts it.
func Detect(command []string, workDir string, files Files) App {
	args := words(command)
	at := slices.IndexFunc(args, func(a string) bool { return a == "java" || strings.HasSuffix(a, "/java") })
	if at < 0 {
		return App{}
	}
	abs := func(p string) string {
		if path.IsAbs(p) {
			return p
		}
		return path.Join("/", workDir, p)
	}
	args = args[at+1:]
	for i, a := range args {
		next := ""
		if i+1 < len(args) {
			next = args[i+1]
		}
		switch {
		case launcher.MatchString(a): // the jar's folders laid open in the image
			head, _ := files.Head(abs("META-INF/MANIFEST.MF"), jarHead)
			return App{true, versionIn(files.Names(abs("BOOT-INF/lib"))), attributes(bytes.NewReader(head))["Start-Class"]}
		case a == "-jar" && next != "":
			head, _ := files.Head(abs(next), jarHead)
			return fromManifest(Manifest(head))
		case (a == "-cp" || a == "-classpath" || a == "--class-path") && next != "":
			if app := fromClasspath(next, abs, files); app.Spring {
				if i+2 < len(args) && !launcher.MatchString(args[i+2]) {
					app.Main = args[i+2]
				}
				return app
			}
		}
	}
	return App{}
}

// words splits a command line as far as it is needed here: a shell's line is one argument.
func words(command []string) []string {
	var out []string
	for _, a := range command {
		for _, w := range strings.Fields(a) {
			out = append(out, strings.Trim(w, `"';`))
		}
	}
	return out
}

func fromManifest(m map[string]string) App {
	main := m["Start-Class"]
	if main == "" {
		main = m["Main-Class"]
	}
	if v := m["Spring-Boot-Version"]; v != "" {
		return App{true, v, main}
	}
	// A jar extracted with jarmode=tools names its libraries.
	if v := versionIn(strings.Fields(m["Class-Path"])); v != "" {
		return App{true, v, main}
	}
	return App{}
}

// fromClasspath reads a class path: jars, folders of jars (/app/libs/*), or Jib's file of them.
func fromClasspath(cp string, abs func(string) string, files Files) App {
	if name, ok := strings.CutPrefix(cp, "@"); ok {
		data, _ := files.Head(abs(name), 1<<20)
		cp = string(data)
	}
	cp = strings.TrimSuffix(cp, ":"+addedTo+"/*") // Rıhtım's own addition
	if strings.HasSuffix(cp, ".jar") && !strings.Contains(cp, ":") {
		head, _ := files.Head(abs(cp), jarHead)
		return fromManifest(Manifest(head))
	}
	v := versionIn([]string{cp})
	for _, p := range strings.Split(cp, ":") {
		if dir, ok := strings.CutSuffix(p, "/*"); ok && v == "" {
			v = versionIn(files.Names(abs(dir)))
		}
	}
	return App{Spring: v != "", Version: v}
}

func versionIn(names []string) string {
	for _, n := range names {
		if m := bootJar.FindStringSubmatch(n); m != nil {
			return m[1]
		}
	}
	return ""
}

// Manifest reads META-INF/MANIFEST.MF of a jar's first bytes: the zip's own list is at its end, which
// may be a hundred megabytes further. The jars inside the jar come after it.
func Manifest(head []byte) map[string]string {
	const local, name = 30, "META-INF/MANIFEST.MF"
	at := bytes.Index(head, []byte(name)) - local
	if at < 0 || binary.LittleEndian.Uint32(head[at:]) != 0x04034b50 {
		return nil
	}
	head = head[at:]
	method, size := binary.LittleEndian.Uint16(head[8:]), int64(binary.LittleEndian.Uint32(head[18:]))
	start := local + len(name) + int(binary.LittleEndian.Uint16(head[28:]))
	if start > len(head) {
		return nil
	}
	var r io.Reader = bytes.NewReader(head[start:])
	if method == zip.Deflate {
		r = flate.NewReader(r)
	} else {
		r = io.LimitReader(r, size)
	}
	return attributes(io.LimitReader(r, 1<<20))
}

// attributes are a manifest's main ones; a line that starts with a space goes on from the last.
func attributes(r io.Reader) map[string]string {
	out, last := map[string]string{}, ""
	for s := bufio.NewScanner(r); s.Scan(); {
		line := strings.TrimSuffix(s.Text(), "\r")
		if line == "" {
			break
		}
		if strings.HasPrefix(line, " ") {
			out[last] += line[1:]
			continue
		}
		if k, v, ok := strings.Cut(line, ": "); ok {
			out[k], last = v, k
		}
	}
	return out
}
