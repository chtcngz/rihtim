package spring

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/state"
)

// The libraries a jar in a container has are not fetched again.
func TestE2EAdd(t *testing.T) {
	const image, name = "alpine:3.22", "rihtim-spring-add-e2e"
	cl := docker.DefaultManager().ActiveClient()
	if cl == nil {
		t.Skip("no Docker engine")
	}
	if exec.Command("docker", "image", "inspect", image).Run() != nil {
		if out, err := exec.Command("docker", "pull", image).CombinedOutput(); err != nil {
			t.Skipf("cannot pull %s: %s", image, out)
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// It needs a, which the app has, and b, which it does not.
		dep := func(n string) string {
			return "<dependency><groupId>g</groupId><artifactId>" + n + "</artifactId><version>1</version></dependency>"
		}
		if strings.HasSuffix(r.URL.Path, "actuator-3.5.8.pom") {
			fmt.Fprint(w, "<project><dependencies>"+dep("a")+dep("b")+"</dependencies></project>")
			return
		}
		fmt.Fprint(w, "<project/>")
	}))
	defer srv.Close()
	oldCentral, oldLocal := central, localRepository
	t.Cleanup(func() { central, localRepository = oldCentral, oldLocal })
	central, localRepository = srv.URL, func() string { return "" }

	sh := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("docker", args...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %v %s", args, err, out)
		}
	}
	file := filepath.Join(t.TempDir(), "app.jar")
	data := jar(t, "Main-Class: org.springframework.boot.loader.launch.JarLauncher\nStart-Class: com.example.App\nSpring-Boot-Version: 3.5.8\n", 8)
	data = bytes.ReplaceAll(data, []byte("lib/a.jar"), []byte("lib/a-2.jar"))
	// Names of other libraries beside it, as far as they are read: in what comes after the archive.
	data = append(data, "BOOT-INF/lib/spring-webmvc-6.2.14.jar BOOT-INF/lib/jackson-databind-2.19.4.jar"...)
	if err := os.WriteFile(file, data, 0o600); err != nil {
		t.Fatal(err)
	}
	_ = exec.Command("docker", "rm", "-f", name).Run()
	t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", name).Run() })
	sh("create", "--name", name, "--entrypoint", "java", "-w", "/srv", image, "-jar", "app.jar")
	sh("cp", file, name+":/srv/app.jar")
	d, err := cl.ContainerDetailsAPI(t.Context(), name)
	if err != nil {
		t.Fatal(err)
	}
	var m Manager
	var out bytes.Buffer
	dir := filepath.Join(t.TempDir(), "libs")
	if !CanAdd(d, m.Of(t.Context(), d)) {
		t.Fatal("cannot be added")
	}
	add, err := m.Add(t.Context(), d, nil, state.ActuatorPart, dir, &out)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"java", "-cp", "app.jar", propertiesLauncher("3.5.8")}; !slices.Equal(add.Command, want) || add.Image != d.ImageID || add.Image == "" {
		t.Fatalf("%+v", add)
	}
	list, _ := filepath.Glob(filepath.Join(dir, "*.jar"))
	if len(list) != 2 || filepath.Base(list[0]) != "b-1.jar" {
		t.Fatal(list)
	}

	// springdoc comes beside it, into the same folder, and the container that is made with both is the one to read.
	_ = exec.Command("docker", "rm", "-f", name).Run()
	sh(append([]string{"create", "--name", name, "--entrypoint", add.Command[0], "-w", "/srv", "-e", "LOADER_PATH=" + addedTo, image}, add.Command[1:]...)...)
	sh("cp", file, name+":/srv/app.jar")
	if d, err = cl.ContainerDetailsAPI(t.Context(), name); err != nil {
		t.Fatal(err)
	}
	p, err := m.Program(t.Context(), d)
	if err != nil || !CanAddDocs(d, m.Of(t.Context(), d), p.Libs, true) || CanAddDocs(d, m.Of(t.Context(), d), p.Libs, false) {
		t.Fatalf("%+v %v", p, err)
	}
	both, err := m.Add(t.Context(), d, add, state.DocsPart, dir, &out)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(both.Command, add.Command) || !both.Has(state.ActuatorPart) || !both.Uses("b-1.jar") || !both.Uses("springdoc-openapi-starter-webmvc-api-2.8.14.jar") || add.Has(state.DocsPart) {
		t.Fatalf("%+v", both)
	}
	if _, err := os.Stat(list[0]); err != nil {
		t.Error("the Actuator's went:", err)
	}
}
