package spring

import (
	"archive/zip"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

type fakeFiles struct {
	files map[string][]byte
	dirs  map[string][]string
}

func (f fakeFiles) Head(p string, max int64) ([]byte, error) {
	b, ok := f.files[p]
	if !ok {
		return nil, errors.New("no such file")
	}
	return b[:min(int64(len(b)), max)], nil
}

func (f fakeFiles) Names(dir string) []string { return f.dirs[dir] }

// jar is one as Maven writes it: folders first, each entry's sizes after it, a library inside.
func jar(t *testing.T, manifest string, method uint16) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, e := range []struct{ name, text string }{{"META-INF/", ""}, {"META-INF/MANIFEST.MF", manifest}, {"BOOT-INF/lib/a.jar", string(make([]byte, 4096))}} {
		f, err := w.CreateHeader(&zip.FileHeader{Name: e.name, Method: method})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(e.text)); err != nil && e.text != "" {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestDetect(t *testing.T) {
	boot := jar(t, "Manifest-Version: 1.0\r\nMain-Class: org.springframework.boot.loader.launch.JarLauncher\r\nStart-Class: com.example.shop.averylongpackagename.Sh\r\n opApplication\r\nSpring-Boot-Version: 3.5.8\r\n\r\nName: x\r\nStart-Class: no\r\n", zip.Deflate)
	thin := jar(t, "Main-Class: com.example.App\nClass-Path: lib/a-1.0.jar lib/spring-boot-4.0.1.jar\n", zip.Deflate)
	files := fakeFiles{
		files: map[string][]byte{
			"/app.jar": boot, "/srv/app.jar": boot, "/x/app.jar": thin, "/plain.jar": jar(t, "Main-Class: com.example.Plain\n", zip.Deflate),
			"/app/jib-classpath-file":         []byte("/app/classes:/app/libs/spring-boot-3.4.0.jar:/app/libs/b.jar"),
			"/workspace/META-INF/MANIFEST.MF": []byte("Start-Class: com.example.Built\n"),
		},
		dirs: map[string][]string{
			"/workspace/BOOT-INF/lib": {"spring-boot-autoconfigure-3.3.1.jar", "spring-boot-3.3.1.jar"},
			"/app/libs":               {"spring-boot-3.2.0-SNAPSHOT.jar"},
		},
	}
	cases := map[string]struct {
		command []string
		dir     string
		want    App
	}{
		"jar":             {[]string{"java", "-jar", "/app.jar"}, "", App{true, "3.5.8", "com.example.shop.averylongpackagename.ShopApplication"}},
		"relative":        {[]string{"/opt/java/bin/java", "-Xmx1g", "-jar", "app.jar"}, "/srv", App{true, "3.5.8", "com.example.shop.averylongpackagename.ShopApplication"}},
		"through sh":      {[]string{"sh", "-c", `exec java $JAVA_OPTS -jar /app.jar --a=b`}, "", App{true, "3.5.8", "com.example.shop.averylongpackagename.ShopApplication"}},
		"extracted":       {[]string{"java", "-jar", "/x/app.jar"}, "", App{true, "4.0.1", "com.example.App"}},
		"launcher":        {[]string{"java", "org.springframework.boot.loader.launch.JarLauncher"}, "/workspace", App{true, "3.3.1", "com.example.Built"}},
		"jib":             {[]string{"java", "-cp", "@/app/jib-classpath-file", "com.example.Jib"}, "", App{true, "3.4.0", "com.example.Jib"}},
		"folder of jars":  {[]string{"java", "-cp", "/app/classes:/app/libs/*", "com.example.Libs"}, "", App{true, "3.2.0-SNAPSHOT", "com.example.Libs"}},
		"with ours added": {[]string{"java", "-cp", "/x/app.jar:/rihtim-actuator/*", "com.example.App"}, "", App{true, "4.0.1", "com.example.App"}},
		"our launcher":    {[]string{"java", "-cp", "/app.jar", "org.springframework.boot.loader.launch.PropertiesLauncher"}, "", App{true, "3.5.8", "com.example.shop.averylongpackagename.ShopApplication"}},
		"another java":    {[]string{"java", "-jar", "/plain.jar"}, "", App{}},
		"gone":            {[]string{"java", "-jar", "/gone.jar"}, "", App{}},
		"no java":         {[]string{"node", "server.js"}, "", App{}},
		"nothing after":   {[]string{"java", "-jar"}, "", App{}},
	}
	for name, c := range cases {
		if got := Detect(c.command, c.dir, files); got != c.want {
			t.Errorf("%s: %+v, want %+v", name, got, c.want)
		}
	}
}

func TestManifest(t *testing.T) {
	// Not compressed, its size before it.
	const text = "Main-Class: a.B\n"
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	f, err := w.CreateRaw(&zip.FileHeader{Name: "META-INF/MANIFEST.MF", Method: zip.Store, CompressedSize64: uint64(len(text)), UncompressedSize64: uint64(len(text))})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write([]byte(text)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	stored := b.Bytes()
	if m := Manifest(stored); m["Main-Class"] != "a.B" {
		t.Error("stored:", m)
	}
	for name, b := range map[string][]byte{"empty": nil, "no jar": []byte("hello META-INF/MANIFEST.MF and more"), "cut off": stored[:40], "only its name": []byte("META-INF/MANIFEST.MF")} {
		if m := Manifest(b); len(m) != 0 {
			t.Errorf("%s: %v", name, m)
		}
	}
}

func TestSource(t *testing.T) {
	dir := t.TempDir()
	if Source(dir) {
		t.Fatal("an empty folder")
	}
	if err := os.WriteFile(filepath.Join(dir, "build.gradle.kts"), []byte(`plugins { id("org.springframework.boot") version "3.5.8" }`), 0o600); err != nil {
		t.Fatal(err)
	}
	if !Source(dir) {
		t.Fatal("a Gradle project")
	}
}
