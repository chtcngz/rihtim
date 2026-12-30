package spring

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
)

func (f fakeFiles) Under(dir, ext string) []string {
	var out []string
	for p := range f.files {
		if strings.HasPrefix(p, dir+"/") && strings.HasSuffix(p, ext) {
			out = append(out, p)
		}
	}
	return out
}

func (f fakeFiles) Read(p string, max int64) ([]byte, error) {
	if b := f.files[p]; b != nil && int64(len(b)) <= max {
		return b, nil
	}
	return nil, errors.New("no such file")
}

// Stream gives the file in pieces that cut names in two.
func (f fakeFiles) Stream(p string, w io.Writer) error {
	for piece := range slices.Chunk(f.files[p], 61) {
		if _, err := w.Write(piece); err != nil {
			return err
		}
	}
	return nil
}

func zipped(t *testing.T, manifest string, names ...string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, n := range append([]string{"META-INF/MANIFEST.MF"}, names...) {
		f, err := w.Create(n)
		if err != nil {
			t.Fatal(err)
		}
		text := "x"
		if n == "META-INF/MANIFEST.MF" {
			text = manifest
		}
		if _, err := f.Write([]byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestProgramOf(t *testing.T) {
	const classes, libs = "BOOT-INF/classes/", "BOOT-INF/lib/"
	fat := zipped(t, "Start-Class: com.example.App\n", "org/springframework/boot/loader/launch/JarLauncher.class",
		classes+"com/example/App.class", classes+"com/example/App$1.class", classes+"com/example/db/SiparişDeposu.class", classes+"com/example/package-info.class", classes+"application.yml",
		libs+"p6spy-3.9.1.jar", libs+"datasource-decorator-spring-boot-autoconfigure-1.12.1.jar", libs+"p6spy-spring-boot-starter-1.12.1.jar", libs+"spring-cloud-context-4.3.0.jar")
	thin := zipped(t, "Main-Class: com.example.App\nClass-Path: lib/p6spy-3.9.1.jar lib/b.jar\n", "com/example/App.class", "META-INF/versions/9/x/Y.class")
	files := fakeFiles{
		files: map[string][]byte{
			"/srv/app.jar": fat, "/x/app.jar": thin, "/libs/own.jar": thin,
			"/app/classes/com/example/Jib.class":            []byte("x"),
			"/laid/BOOT-INF/classes/com/example/Open.class": []byte("x"),
			"/app/jib-classpath-file":                       []byte("/app/classes:/app/libs/p6spy-3.8.7.jar:/app/libs/b.jar\n"),
		},
		dirs: map[string][]string{"/laid/BOOT-INF/lib": {"p6spy-3.9.1.jar"}, "/libs": {"b.jar"}},
	}
	cases := []struct {
		command, dir string
		want         string
	}{
		{"java -Xmx1g -jar app.jar", "/srv", "3.9.1 true com.example.App com.example.db.SiparişDeposu"},
		{"java -cp app.jar org.springframework.boot.loader.launch.PropertiesLauncher", "/srv", "3.9.1 true com.example.App com.example.db.SiparişDeposu"},
		{"java -jar /x/app.jar", "/", "3.9.1 false com.example.App"},
		{"java -cp /x/app.jar:/rihtim-actuator/* com.example.App", "/", ""},
		{"java -cp @/app/jib-classpath-file com.example.Jib", "/", "3.8.7 false com.example.Jib"},
		{"java -cp /app/classes:/libs/* com.example.Jib", "/", " false com.example.Jib"},
		{"java -cp /libs/own.jar:/libs/b.jar com.example.App", "/", " false com.example.App"},
		{"java org.springframework.boot.loader.launch.JarLauncher", "/laid", "3.9.1 false com.example.Open"},
	}
	cases[3].command = "java -cp /x/app.jar:" + addedTo + "/* com.example.App"
	cases[3].want = "3.9.1 false com.example.App"
	for _, c := range cases {
		p, err := programOf([]string{"sh", "-c", c.command}, c.dir, nil, files)
		if err != nil {
			t.Errorf("%s: %v", c.command, err)
			continue
		}
		starter := "false"
		if p.Starter {
			starter = "true"
		}
		if p.Cloud != p.Starter { // the same one has both
			t.Errorf("%s: %+v", c.command, p)
		}
		if got := strings.Join(append([]string{p.P6Spy, starter}, p.Classes...), " "); got != c.want {
			t.Errorf("%s: %q, want %q", c.command, got, c.want)
		}
	}
	for _, c := range []string{"/start.sh", "java -jar /none.jar"} {
		if _, err := programOf([]string{c}, "/", nil, files); err == nil {
			t.Errorf("%s: no error", c)
		}
	}
}

func TestProgramOtherSQLLogs(t *testing.T) {
	cases := map[string][2]string{
		"hibernate-core-6.6.36.Final.jar":         {"6.6.36.Final", "false"},
		"hibernate-core-jakarta-5.6.15.Final.jar": {"5.6.15.Final", "false"},
		"spring-jdbc-6.2.14.jar":                  {"", "true"},
		"hibernate-validator-8.0.1.Final.jar":     {"", "false"},
		"spring-data-jdbc-3.5.0.jar":              {"", "false"},
	}
	for lib, want := range cases {
		f := newFound()
		f.lib("BOOT-INF/lib/" + lib)
		if p := f.program(); p.Hibernate != want[0] || fmt.Sprint(p.JDBC) != want[1] {
			t.Errorf("%s: %q, JDBC %v", lib, p.Hibernate, p.JDBC)
		}
	}
}

func TestProgramOfAConfigServer(t *testing.T) {
	for lib, want := range map[string]bool{"spring-cloud-config-server-4.3.0.jar": true, "spring-cloud-config-client-4.3.0.jar": false} {
		f := newFound()
		f.lib("BOOT-INF/lib/" + lib)
		if got := f.program().Serves; got != want {
			t.Errorf("%s: %v", lib, got)
		}
	}
}
