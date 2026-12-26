package spring

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestCommand(t *testing.T) {
	const (
		now = "org.springframework.boot.loader.launch.PropertiesLauncher"
		old = "org.springframework.boot.loader.PropertiesLauncher"
		all = addedTo + "/*"
	)
	boot, thin := App{true, "3.5.8", "com.example.App"}, App{true, "4.0.1", "com.example.$App"}
	cases := map[string]struct {
		command []string
		app     App
		fat     bool
		want    []string
		loader  bool
	}{
		"jar":           {[]string{"java", "-Xmx1g", "-jar", "/app.jar", "--x=y"}, boot, true, []string{"java", "-Xmx1g", "-cp", "/app.jar", now, "--x=y"}, true},
		"before 3.2":    {[]string{"/run", "/bin/java", "-jar", "a.jar"}, App{true, "3.1.9", ""}, true, []string{"/run", "/bin/java", "-cp", "a.jar", old}, true},
		"taken apart":   {[]string{"java", "-jar", "app.jar"}, thin, false, []string{"java", "-cp", "app.jar:" + all, "com.example.$App"}, false},
		"laid open":     {[]string{"java", "org.springframework.boot.loader.launch.JarLauncher"}, boot, false, []string{"java", now}, true},
		"jar on a path": {[]string{"java", "-cp", "/app.jar", "org.springframework.boot.loader.JarLauncher"}, App{true, "2.7.18", ""}, true, []string{"java", "-cp", "/app.jar", old}, true},
		"class path":    {[]string{"java", "-cp", "/a:/libs/*", "com.example.App", "x"}, boot, false, []string{"java", "-cp", "/a:/libs/*:" + all, "com.example.App", "x"}, false},
		"shell":         {[]string{"sh", "-c", `exec java $JAVA_OPTS -jar "/my app.jar" --a`}, boot, true, []string{"sh", "-c", `exec java $JAVA_OPTS -cp "/my app.jar" ` + now + " --a"}, true},
		"shell, apart":  {[]string{"sh", "-c", "java -jar app.jar --a"}, thin, false, []string{"sh", "-c", "java -cp app.jar:" + all + " com.example.$App --a"}, false},
		"shell, open":   {[]string{"sh", "-c", "java org.springframework.boot.loader.launch.JarLauncher"}, boot, false, []string{"sh", "-c", "java " + now}, true},
		"shell, path":   {[]string{"sh", "-c", "java -cp /a:/b com.example.App"}, boot, false, []string{"sh", "-c", "java -cp /a:/b:" + all + " com.example.App"}, false},
	}
	for name, c := range cases {
		before := slices.Clone(c.command)
		got, env, err := Command(c.command, nil, c.app, c.fat)
		if err != nil || !slices.Equal(got, c.want) || (env["LOADER_PATH"] == addedTo) != c.loader {
			t.Errorf("%s: %q %v %v, want %q", name, got, env, err, c.want)
		}
		if !slices.Equal(before, c.command) {
			t.Errorf("%s: the command given was changed", name)
		}
	}
	refused := map[string]struct {
		command []string
		env     map[string]string
		app     App
	}{
		"a script":        {[]string{"/run.sh"}, nil, boot},
		"own loader.path": {[]string{"java", "-Dloader.path=/ext", "-jar", "/app.jar"}, nil, boot},
		"own LOADER_PATH": {[]string{"java", "-jar", "/app.jar"}, map[string]string{"LOADER_PATH": "/ext"}, boot},
		"ahead of time":   {[]string{"java", "-jar", "/app.jar"}, map[string]string{"JAVA_TOOL_OPTIONS": "-Dspring.aot.enabled=true"}, boot},
		"a file of paths": {[]string{"java", "-cp", "@/app/jib-classpath-file", "a.B"}, nil, boot},
		"war":             {[]string{"java", "org.springframework.boot.loader.launch.WarLauncher"}, nil, boot},
		"two jars":        {[]string{"sh", "-c", "java -jar a.jar && java -jar b.jar"}, nil, boot},
		"no version":      {[]string{"java", "-jar", "/app.jar"}, nil, App{Spring: true}},
		"Boot 1":          {[]string{"java", "-jar", "/app.jar"}, nil, App{true, "1.5.22", ""}},
	}
	for name, c := range refused {
		if got, _, err := Command(c.command, c.env, c.app, true); err == nil {
			t.Errorf("%s: %q", name, got)
		}
	}
}

func TestInsideJar(t *testing.T) {
	data := strings.Repeat("x", 1000) + "BOOT-INF/lib/slf4j-api-2.0.17.jar" + strings.Repeat("\x00", 700) + "BOOT-INF/lib/a+b_1.0.jar..BOOT-INF/lib/slf4j-api-2.0.17.jar"
	for _, size := range []int{1, 7, 100, 5000} {
		s := &insideJar{}
		for rest := []byte(data); len(rest) > 0; {
			n := min(size, len(rest))
			if _, err := s.Write(rest[:n]); err != nil {
				t.Fatal(err)
			}
			rest = rest[n:]
		}
		if !slices.Equal(s.found, []string{"slf4j-api-2.0.17.jar", "a+b_1.0.jar"}) {
			t.Errorf("%d bytes at a time: %q", size, s.found)
		}
	}
}

func TestFetch(t *testing.T) {
	pom := func(deps ...string) string {
		out := "<project><dependencyManagement><dependencies><dependency><artifactId>managed</artifactId></dependency></dependencies></dependencyManagement><dependencies>"
		for _, d := range deps {
			p := strings.Split(d, ":")
			out += fmt.Sprintf("<dependency><groupId>%s</groupId><artifactId>%s</artifactId><version>%s</version><scope>%s</scope><optional>%s</optional></dependency>", p[0], p[1], p[2], p[3], p[4])
		}
		return out + "</dependencies></project>"
	}
	files := map[string]string{
		"/org/springframework/boot/spring-boot-starter-actuator/3.5.8/spring-boot-starter-actuator-3.5.8.pom": pom("io.micrometer:micrometer-core:1.15.6:compile:", "org.slf4j:slf4j-api:2.0:compile:", "a:test-only:1:test:", "a:maybe:1:compile:true"),
		"/io/micrometer/micrometer-core/1.15.6/micrometer-core-1.15.6.pom":                                    pom("org.hdrhistogram:HdrHistogram:2.2.2:runtime:", "org.springframework.boot:spring-boot-starter-actuator:3.5.8::"),
		"/org/hdrhistogram/HdrHistogram/2.2.2/HdrHistogram-2.2.2.pom":                                         pom(),
	}
	busy := 1 // the server asks to wait once
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if busy > 0 {
			busy--
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		if body, ok := files[strings.TrimSuffix(r.URL.Path, ".jar")+".pom"]; ok || files[r.URL.Path] != "" {
			fmt.Fprint(w, files[r.URL.Path], map[bool]string{true: "jar"}[ok && body != ""])
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	oldCentral, oldLocal, oldWait := central, localRepository, retryAfter
	t.Cleanup(func() { central, localRepository, retryAfter = oldCentral, oldLocal, oldWait })
	store := t.TempDir()
	central, localRepository, retryAfter = srv.URL, func() string { return store }, time.Millisecond

	dir := filepath.Join(t.TempDir(), "libs")
	fetch := func(have ...string) string {
		t.Helper()
		var out bytes.Buffer
		if err := Fetch(t.Context(), "3.5.8", have, dir, &out); err != nil {
			t.Fatal(err)
		}
		list, _ := filepath.Glob(filepath.Join(dir, "*"))
		for i := range list {
			list[i] = filepath.Base(list[i])
		}
		return strings.Join(list, " ")
	}
	// What the app has stays its own, also in another version; a longer name is another library.
	if got := fetch("slf4j-api-2.0.99.jar", "micrometer-core-extras-1.0.jar"); got != "HdrHistogram-2.2.2.jar micrometer-core-1.15.6.jar spring-boot-starter-actuator-3.5.8.jar" {
		t.Error(got)
	}
	if got := fetch("slf4j-api-2.0.99.jar", "micrometer-core-1.15.0.jar"); got != "spring-boot-starter-actuator-3.5.8.jar" {
		t.Error("the last ones stay:", got)
	}
	// Maven's own store goes first.
	if err := os.CopyFS(filepath.Join(store, "org/springframework/boot/spring-boot-starter-actuator/3.5.8"), os.DirFS(dir)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(store, "org/springframework/boot/spring-boot-starter-actuator/3.5.8/spring-boot-starter-actuator-3.5.8.jar"), []byte("local"), 0o600); err != nil {
		t.Fatal(err)
	}
	fetch("slf4j-api-2.0.99.jar", "micrometer-core-1.15.0.jar")
	if b, _ := os.ReadFile(filepath.Join(dir, "spring-boot-starter-actuator-3.5.8.jar")); string(b) != "local" {
		t.Errorf("%q", b)
	}
	if err := Fetch(t.Context(), "9.9.9", nil, dir, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "404") {
		t.Error(err)
	}
	if err := Fetch(t.Context(), "../../etc", nil, dir, &bytes.Buffer{}); err == nil {
		t.Error("a version that is a path")
	}
}
