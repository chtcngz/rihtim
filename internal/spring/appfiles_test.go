package spring

import (
	"archive/zip"
	"bytes"
	"maps"
	"slices"
	"strings"
	"testing"
)

const listKey = "my-app.p6spy.excluded-class-prefixes"

func jarWith(t *testing.T, method uint16, files map[string]string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, n := range slices.Sorted(maps.Keys(files)) {
		f, err := w.CreateHeader(&zip.FileHeader{Name: n, Method: method})
		if err != nil {
			t.Fatal(err)
		}
		f.Write([]byte(files[n]))
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func excluded(s map[string]string) string { return strings.Join(listIn(s, listKey, nil), " ") }

func TestProjectSettings(t *testing.T) {
	const yml = "my-app:\n  p6spy:\n    excluded-class-prefixes:\n"
	base := yml + "      - com.acme.A\n      - com.acme.B\n"
	cases := []struct {
		name    string
		inside  map[string]string // the program's own files
		outside map[string]string // beside it
		command string
		env     map[string]string
		want    string
	}{
		{"a list", map[string]string{"application.yml": base}, nil, "", nil, "com.acme.A com.acme.B"},
		{"with commas", map[string]string{"application.properties": listKey + " = com.acme.A,\\\n   com.acme.B\n"}, nil, "", nil, "com.acme.A com.acme.B"},
		{"a profile's list takes the place of the whole one", map[string]string{"application.yml": base, "application-docker.yml": yml + "      - com.acme.C\n"}, nil, "", map[string]string{"SPRING_PROFILES_ACTIVE": "dev, docker"}, "com.acme.C"},
		{"of a profile that is not on", map[string]string{"application.yml": base, "application-docker.yml": yml + "      - com.acme.C\n"}, nil, "", nil, "com.acme.A com.acme.B"},
		{"an empty one", map[string]string{"application.yml": base, "application-x.yml": yml + "      []\n"}, nil, "-Dspring.profiles.active=x", nil, ""},
		{"documents of one file", map[string]string{"application.yml": "spring.profiles.active: a\n---\n" + base + "---\nspring.config.activate.on-profile: \"a & !b\"\n" + yml + "      - com.acme.D\n"}, nil, "", nil, "com.acme.D"},
		{"the command outranks", map[string]string{"application.yml": "spring.profiles.active: a\n---\n" + base + "---\nspring.config.activate.on-profile: a\n" + yml + "      - com.acme.D\n"}, nil, "--spring.profiles.active=b", nil, "com.acme.A com.acme.B"},
		{"a file beside the program", map[string]string{"application.yml": base}, map[string]string{"/srv/config/application.yaml": yml + "      - com.acme.E\n"}, "", nil, "com.acme.E"},
		{"a variable, given", map[string]string{"application.yml": "my-app.p6spy.excluded-class-prefixes: ${MY_P6SPY:com.acme.F}\n"}, nil, "", map[string]string{"MY_P6SPY": "com.acme.G,com.acme.H"}, "com.acme.G com.acme.H"},
		{"a variable, not given", map[string]string{"application.yml": "my-app.p6spy.excluded-class-prefixes: ${MY_P6SPY:com.acme.F}\n"}, nil, "", nil, "com.acme.F"},
		{"the setting's own variable", map[string]string{"application.yml": base}, nil, "", map[string]string{"MYAPP_P6SPY_EXCLUDEDCLASSPREFIXES_0": "com.acme.I"}, "com.acme.I"},
		{"a file that is not readable", map[string]string{"application.yml": base + "a: [\n"}, nil, "", nil, ""},
	}
	for _, c := range cases {
		jar := map[string]string{"META-INF/MANIFEST.MF": "Start-Class: a.App\n", "BOOT-INF/lib/a.jar": string(jarWith(t, zip.Store, map[string]string{"application.yml": "from: library"}))}
		laid := fakeFiles{files: map[string][]byte{}}
		for n, text := range c.inside {
			jar["BOOT-INF/classes/"+n] = text
			laid.files["/srv/BOOT-INF/classes/"+n] = []byte(text)
		}
		packed := func(method uint16) fakeFiles {
			return fakeFiles{files: map[string][]byte{"/srv/app.jar": jarWith(t, method, jar)}}
		}
		for how, files := range map[string]fakeFiles{"java -jar app.jar ": packed(zip.Deflate), "java  -jar app.jar ": packed(zip.Store), "java org.springframework.boot.loader.launch.JarLauncher ": laid} {
			for n, text := range c.outside {
				files.files[n] = []byte(text)
			}
			command := how + c.command
			if strings.HasPrefix(c.command, "-D") {
				command = strings.Replace(how, "java ", "java "+c.command+" ", 1)
			}
			p, err := programOf([]string{"sh", "-c", command}, "/srv", c.env, files)
			if err != nil {
				t.Errorf("%s, %s: %v", c.name, command, err)
			} else if got := excluded(p.Settings); got != c.want || p.Settings["from"] != "" {
				t.Errorf("%s, %s: %q, want %q (%v)", c.name, command, got, c.want, p.Settings)
			}
		}
	}
}

func TestProfileOn(t *testing.T) {
	for condition, want := range map[string]bool{"a": true, "c": false, "c, b": true, "a & c": false, "a & !c": true, "!a": false, "c | (a & b)": true} {
		if got := profileOn(condition, []string{"a", "b"}); got != want {
			t.Errorf("%s: %v", condition, got)
		}
	}
}
