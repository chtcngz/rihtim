package spring

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/chtcngz/rihtim/internal/docker"
)

// Program is what is in a service's program: whether it can log its queries with p6spy, and its own
// classes, not its libraries'.
type Program struct {
	P6Spy   string `json:"p6spy"`   // its version; "" when it is not there
	Starter bool   `json:"starter"` // the library that turns it on by DecoratorKey
	Cloud   bool   `json:"cloud"`   // Spring Cloud is in it
	Serves  bool   `json:"serves"`  // it is a config server
	// What else can log queries: Hibernate (its version; "" when it is not there) and Spring's JdbcTemplate.
	Hibernate string   `json:"hibernate"`
	JDBC      bool     `json:"jdbc"`
	Classes   []string `json:"classes"`
	Libs      []string `json:"-"` // the files of its libraries
	// What its own files and the container's variables set, for a service whose Actuator does not tell.
	Settings map[string]string `json:"-"`
}

// DecoratorKey is the setting of spring-boot-data-source-decorator that turns p6spy on and off.
const DecoratorKey = "decorator.datasource.enabled"

var (
	cloudJar     = regexp.MustCompile(`^spring-cloud-context-\d[\w.-]*\.jar$`)
	serverJar    = regexp.MustCompile(`^spring-cloud-config-server-\d[\w.-]*\.jar$`)
	p6spyJar     = regexp.MustCompile(`^p6spy-(\d[\w.-]*)\.jar$`)
	hibernateJar = regexp.MustCompile(`^hibernate-core(?:-jakarta)?-(\d[\w.-]*)\.jar$`)
	jdbcJar      = regexp.MustCompile(`^spring-jdbc-\d[\w.-]*\.jar$`)
	starterJar   = regexp.MustCompile(`^datasource-decorator-spring-boot-autoconfigure-\d[\w.-]*\.jar$`)
)

// programFiles is where a program's parts are read from.
type programFiles interface {
	Files
	Under(dir, ext string) []string           // the files with the ending, however deep
	Read(p string, max int64) ([]byte, error) // a whole file; an error when it is larger
	Stream(p string, w io.Writer) error       // a file of any size
}

// Program reads what is in the program of a container, once for each start of it.
func (m *Manager) Program(ctx context.Context, d docker.ContainerDetails) (Program, error) {
	key := d.ID + d.Started.String()
	m.mu.Lock()
	p, known := m.programs[key]
	m.mu.Unlock()
	if known {
		return p, nil
	}
	files := containerFiles{ctx, d.ID}
	p, err := programOf(append(slices.Clone(d.Entrypoint), d.Cmd...), d.WorkDir, d.Env, files)
	if err != nil && d.Running && ctx.Err() == nil {
		// Started by a script: the processes tell the command.
		if ps, topErr := docker.Top(ctx, d.ID); topErr == nil {
			for _, row := range ps.Rows {
				if len(row) == 0 {
					continue
				}
				if p, err = programOf(row[len(row)-1:], d.WorkDir, d.Env, files); err == nil {
					break
				}
			}
		}
	}
	if err != nil {
		return p, err
	}
	m.mu.Lock()
	if m.programs == nil {
		m.programs = map[string]Program{}
	}
	m.programs[key] = p
	m.mu.Unlock()
	return p, nil
}

var errNoProgram = errors.New("no Java program in the command")

func programOf(command []string, workDir string, env map[string]string, files programFiles) (Program, error) {
	found := newFound()
	p, err := found.read(command, workDir, files)
	if err == nil {
		p.Settings = projectSettings([][]readFile{found.settings, inFolder(files, path.Join("/", workDir))}, command, env)
	}
	return p, err
}

func (found *foundParts) read(command []string, workDir string, files programFiles) (Program, error) {
	abs := func(p string) string {
		if path.IsAbs(p) {
			return p
		}
		return path.Join("/", workDir, p)
	}
	args := words(command)
	for i, a := range args {
		if launcher.MatchString(a) { // the jar's folders laid open in the image
			found.folder(files, abs("BOOT-INF/classes"))
			found.lib(files.Names(abs("BOOT-INF/lib"))...)
			return found.program(), nil
		}
		if i+1 == len(args) {
			break
		}
		if a == "-jar" {
			return found.jar(files, abs(args[i+1]))
		}
		if a == "-cp" || a == "-classpath" || a == "--class-path" {
			if i+2 < len(args) && launcher.MatchString(args[i+2]) && !strings.HasSuffix(args[i+1], ".jar") {
				continue
			}
			return found.classpath(files, args[i+1], abs)
		}
	}
	return Program{}, errNoProgram
}

type foundParts struct {
	classes, libs map[string]bool
	settings      []readFile // of the program's application files
}

func newFound() *foundParts {
	return &foundParts{classes: map[string]bool{}, libs: map[string]bool{}}
}

func (f *foundParts) lib(names ...string) {
	for _, n := range names {
		f.libs[path.Base(n)] = true
	}
}

// class takes a file's path below the folder or jar its package starts at.
func (f *foundParts) class(file string) {
	name, ok := strings.CutSuffix(file, ".class")
	base := path.Base(name)
	if !ok || strings.HasPrefix(name, "META-INF/") || strings.Contains(name, "$") || strings.HasSuffix(base, "-info") {
		return
	}
	f.classes[strings.ReplaceAll(name, "/", ".")] = true
}

func (f *foundParts) folder(files programFiles, dir string) {
	f.settings = append(inFolder(files, dir), f.settings...) // the first folder outranks
	for _, p := range files.Under(dir, ".class") {
		if at := strings.Index(p, dir+"/"); at >= 0 {
			f.class(p[at+len(dir)+1:])
		}
	}
}

// inJar are the parts of an executable jar or war.
var inJar = regexp.MustCompile(`(?:BOOT|WEB)-INF/(?:classes/[^\x00-\x1f:*?"<>|\\]{1,240}?\.class|lib/[\w.+-]{1,200}?\.jar)`)

// thinJar is the most of a jar that has only the program's own classes, or little more.
const thinJar = 64 << 20

func (f *foundParts) jar(files programFiles, p string) (Program, error) {
	head, err := files.Head(p, jarHead)
	if err != nil {
		return Program{}, err
	}
	m := Manifest(head)
	if m["Start-Class"] != "" {
		names := &passing{re: inJar, each: func(name string) {
			_, name, _ = strings.Cut(name, "-INF/")
			if class, ok := strings.CutPrefix(name, "classes/"); ok {
				f.class(class)
			} else {
				f.lib(name)
			}
		}}
		own := &jarPicker{found: map[string][]byte{}}
		err := files.Stream(p, io.MultiWriter(names, own))
		own.pick(true)
		f.settings = inMap(own.found)
		return f.program(), err
	}
	// One taken apart (jarmode=tools) names its libraries.
	f.lib(strings.Fields(m["Class-Path"])...)
	if err := f.thin(files, p); err != nil {
		return Program{}, err
	}
	return f.program(), nil
}

func (f *foundParts) thin(files programFiles, p string) error {
	data, err := files.Read(p, thinJar)
	if err != nil {
		return err
	}
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return err
	}
	f.settings = append(inMap(zippedAppFiles(z)), f.settings...)
	for _, e := range z.File {
		f.class(e.Name)
	}
	return nil
}

// classpath reads folders of classes, folders of jars (/app/libs/*) and jars; the classes of a jar among
// others are a library's, unless it is the first of them and no folder of classes is there.
func (f *foundParts) classpath(files programFiles, cp string, abs func(string) string) (Program, error) {
	if name, ok := strings.CutPrefix(cp, "@"); ok {
		data, err := files.Head(abs(name), 1<<20)
		if err != nil {
			return Program{}, err
		}
		cp = strings.TrimSpace(string(data))
	}
	cp = strings.TrimSuffix(cp, ":"+addedTo+"/*") // Rıhtım's own addition
	if strings.HasSuffix(cp, ".jar") && !strings.Contains(cp, ":") {
		return f.jar(files, abs(cp))
	}
	first := ""
	for _, p := range strings.Split(cp, ":") {
		if dir, ok := strings.CutSuffix(p, "/*"); ok {
			f.lib(files.Names(abs(dir))...)
		} else if strings.HasSuffix(p, ".jar") {
			f.lib(p)
			if first == "" {
				first = p
			}
		} else if p != "" {
			f.folder(files, abs(p))
		}
	}
	if len(f.classes) == 0 && first != "" {
		if err := f.thin(files, abs(first)); err != nil {
			return Program{}, err
		}
	}
	return f.program(), nil
}

func (f *foundParts) program() Program {
	p := Program{Classes: make([]string, 0, len(f.classes))}
	for c := range f.classes {
		p.Classes = append(p.Classes, c)
	}
	slices.Sort(p.Classes)
	p.Libs = slices.Sorted(maps.Keys(f.libs))
	for _, n := range p.Libs {
		if m := p6spyJar.FindStringSubmatch(n); m != nil {
			p.P6Spy = m[1]
		}
		if m := hibernateJar.FindStringSubmatch(n); m != nil {
			p.Hibernate = m[1]
		}
		p.JDBC = p.JDBC || jdbcJar.MatchString(n)
		p.Cloud = p.Cloud || cloudJar.MatchString(n)
		p.Serves = p.Serves || serverJar.MatchString(n)
		p.Starter = p.Starter || starterJar.MatchString(n)
	}
	return p
}

// passing calls each with what matches in the data that goes by. A match is of 512 bytes at most, and may
// come more than once.
type passing struct {
	re   *regexp.Regexp
	each func(string)
	rest []byte
}

func (s *passing) Write(p []byte) (int, error) {
	const longest = 512
	data := append(s.rest, p...)
	for _, m := range s.re.FindAll(data, -1) {
		s.each(string(m))
	}
	s.rest = slices.Clone(data[max(0, len(data)-longest):])
	return len(p), nil
}

type tooLarge struct {
	bytes.Buffer
	max int64
}

func (b *tooLarge) Write(p []byte) (int, error) {
	if int64(b.Len()+len(p)) > b.max {
		return 0, errors.New("the file is too large")
	}
	return b.Buffer.Write(p)
}

func (f containerFiles) Under(dir, ext string) []string {
	return docker.FilesUnder(f.ctx, f.id, dir, ext)
}

func (f containerFiles) Read(p string, max int64) ([]byte, error) {
	b := &tooLarge{max: max}
	err := docker.CopyFile(f.ctx, f.id, p, b)
	return b.Bytes(), err
}

func (f containerFiles) Stream(p string, w io.Writer) error {
	return docker.CopyFile(f.ctx, f.id, p, w)
}
