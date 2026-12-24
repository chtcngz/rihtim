package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// program is the start of a Linux executable for the machine (its ELF header, no sections).
func program(machine uint16) []byte {
	b := make([]byte, 64)
	copy(b, "\x7fELF\x02\x01\x01")
	binary.LittleEndian.PutUint16(b[16:], 2)
	binary.LittleEndian.PutUint16(b[18:], machine)
	binary.LittleEndian.PutUint32(b[20:], 1)
	binary.LittleEndian.PutUint16(b[52:], 64)
	return b
}

// hub is a registry with datacc of the version, whose image for arch holds a program of the machine.
// It wants a token, as Docker Hub does; corrupt spoils the layers.
func hub(t *testing.T, version, arch string, machine uint16, corrupt bool) string {
	t.Helper()
	var layer bytes.Buffer
	gz := gzip.NewWriter(&layer)
	w := tar.NewWriter(gz)
	bin := program(machine)
	if err := w.WriteHeader(&tar.Header{Name: "datacc", Mode: 0o755, Size: int64(len(bin))}); err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write(bin)
	_ = w.Close()
	_ = gz.Close()
	config := fmt.Appendf(nil, `{"architecture":%q,"config":{"Labels":{"org.opencontainers.image.version":%q}}}`, arch, version)
	manifest := fmt.Appendf(nil, `{"config":{"digest":%q},"layers":[{"digest":%q}]}`, digestOf(config), digestOf(layer.Bytes()))
	index := fmt.Appendf(nil, `{"manifests":[{"digest":"sha256:other","platform":{"os":"linux","architecture":"s390x"}},{"digest":%q,"platform":{"os":"linux","architecture":%q}}]}`, digestOf(manifest), arch)
	blobs := map[string][]byte{digestOf(config): config, digestOf(manifest): manifest, digestOf(layer.Bytes()): layer.Bytes(), "latest": index}
	if corrupt {
		blobs[digestOf(layer.Bytes())] = []byte("something else")
	}
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			fmt.Fprintf(w, `{"token":%q}`, r.URL.Query().Get("scope"))
			return
		}
		if r.Header.Get("Authorization") != "Bearer repository:getccapps/datacc:pull" {
			w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer realm="%s/token",service="hub"`, srv.URL))
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		body, ok := blobs[filepath.Base(r.URL.Path)]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", indexType)
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// The archive holds what docker load needs, in both the forms engines read, and the registry's digest.
func TestArchive(t *testing.T) {
	img, err := fetch(hub(t, "0.14.0", "arm64", 183, false), "arm64")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := write(dir, img); err != nil {
		t.Fatal(err)
	}
	var meta struct{ Version, Digest string }
	b, _ := os.ReadFile(filepath.Join(dir, "datacc.json"))
	if err := json.Unmarshal(b, &meta); err != nil || meta.Version != "0.14.0" || meta.Digest != img.index.Digest {
		t.Fatalf("%s %v", b, err)
	}
	f, err := os.Open(filepath.Join(dir, "datacc.tar"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	files := map[string][]byte{}
	for tr := tar.NewReader(f); ; {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		files[h.Name], _ = io.ReadAll(tr)
		if d, ok := strings.CutPrefix(h.Name, "blobs/sha256/"); ok && digestOf(files[h.Name]) != "sha256:"+d {
			t.Errorf("%s holds something else", h.Name)
		}
	}
	var manifest []struct {
		Config           string
		RepoTags, Layers []string
	}
	if err := json.Unmarshal(files["manifest.json"], &manifest); err != nil || len(manifest) != 1 || manifest[0].RepoTags[0] != "getccapps/datacc:latest" {
		t.Fatalf("%s %v", files["manifest.json"], err)
	}
	for _, name := range append(manifest[0].Layers, manifest[0].Config, "oci-layout") {
		if files[name] == nil {
			t.Errorf("no %s", name)
		}
	}
	if !strings.Contains(string(files["index.json"]), meta.Digest) {
		t.Errorf("index.json %s", files["index.json"])
	}
}

func TestRefusedImages(t *testing.T) {
	for name, c := range map[string]struct {
		url, want string
	}{
		"another architecture's program": {hub(t, "0.13.1", "arm64", 62, false), "EM_X86_64"},
		"no such platform":               {hub(t, "0.14.0", "amd64", 62, false), "no image for linux/arm64"},
		"no version":                     {hub(t, "dev", "arm64", 183, false), "names no version"},
		"a spoiled layer":                {hub(t, "0.14.0", "arm64", 183, true), "came as"},
	} {
		if _, err := fetch(c.url, "arm64"); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
