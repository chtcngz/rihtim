package docker

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestInstruction(t *testing.T) {
	for in, want := range map[string]string{
		`/bin/sh -c #(nop)  CMD ["nginx"]`:       `CMD ["nginx"]`,
		`/bin/sh -c apk add curl`:                `RUN apk add curl`,
		`RUN /bin/sh -c apk add curl # buildkit`: `RUN apk add curl`,
		`COPY src /src # buildkit`:               `COPY src /src`,
		`ENV A=1`:                                `ENV A=1`,
	} {
		if got := instruction(in); got != want {
			t.Errorf("instruction(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestImageHistory(t *testing.T) {
	scripted(t, answers{"GET /images/app:1/history": {200, `[
		{"Id":"sha256:a","Created":5,"CreatedBy":"CMD [\"x\"]","Size":0,"Tags":["app:1"]},
		{"Id":"<missing>","Created":4,"CreatedBy":"/bin/sh -c apk add curl","Size":100}]`}})
	got, err := ImageHistory(context.Background(), "app:1")
	if err != nil || len(got) != 2 {
		t.Fatalf("%+v %v", got, err)
	}
	if !got[0].Empty || got[1].Empty || got[1].ID != "" || got[1].CreatedBy != "RUN apk add curl" || got[1].Tags == nil {
		t.Errorf("%+v", got)
	}
	if _, err := ImageHistory(context.Background(), "../containers"); err == nil {
		t.Error("a path passed for an image")
	}
}

func TestSaveImages(t *testing.T) {
	cut, archive := false, "archive"+strings.Repeat("\x00", 1024) // as a tar ends
	useEngine(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if want := []string{"a:1", "b:2"}; !reflect.DeepEqual(r.URL.Query()["names"], want) {
			t.Errorf("asked for %v", r.URL.Query())
		}
		if cut { // the connection ends before the archive does
			w.Header().Set("Content-Length", "5000")
		}
		io.WriteString(w, archive)
	}))
	dir := t.TempDir()
	to := filepath.Join(dir, "images.tar")
	if err := SaveImages(context.Background(), []string{"a:1", "b:2"}, to, nil); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(to); string(b) != archive {
		t.Errorf("saved %q", b)
	}
	cut = true
	if err := SaveImages(context.Background(), []string{"a:1", "b:2"}, to, nil); err == nil {
		t.Error("a cut archive passed for a whole one")
	}
	if b, _ := os.ReadFile(to); string(b) != archive {
		t.Errorf("a failed save changed the file there: %q", b)
	}
	if left, _ := os.ReadDir(dir); len(left) != 1 {
		t.Errorf("left behind: %v", left)
	}
}

func TestLoadImages(t *testing.T) {
	var got string
	useEngine(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = string(b)
		io.WriteString(w, `{"stream":"Loaded image: a:1\n"}`)
	}))
	file := filepath.Join(t.TempDir(), "a.tar")
	os.WriteFile(file, []byte("tar"), 0o644)
	var told int64
	names, err := LoadImages(context.Background(), file, func(n int64) { told = n })
	if err != nil || strings.Join(names, ",") != "a:1" || got != "tar" || told != 3 {
		t.Errorf("%v %v %q %d", names, err, got, told)
	}
}

func TestTagImage(t *testing.T) {
	got := scripted(t, answers{"POST /images/sha256:abc/tag": {201, ""}})
	if err := TagImage(context.Background(), "sha256:abc", "nexus.corp:8082/team/app:1.0"); err != nil {
		t.Fatal(err)
	}
	if p := (*got)[0].path; p != "/images/sha256:abc/tag?repo=nexus.corp%3A8082%2Fteam%2Fapp&tag=1.0" {
		t.Error(p)
	}
	for _, bad := range []string{"", "-x", "app@sha256:abc", "a b"} {
		if TagImage(context.Background(), "sha256:abc", bad) == nil {
			t.Errorf("%q was taken", bad)
		}
	}
	if err := PushImage(context.Background(), io.Discard, "--all-tags"); err == nil {
		t.Error("an option passed for an image")
	}
}

// The engine answers 200 before it reads the layers: an error after that is written at the end of the
// archive, as JSON, and the answer ends as a good one does.
func TestSaveImagesEngineFailsHalfway(t *testing.T) {
	useEngine(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, strings.Repeat("x", 2048)+`{"errorDetail":{"message":"no space left on device"},"error":"no space left on device"}`+"\r\n")
	}))
	to := filepath.Join(t.TempDir(), "images.tar")
	os.WriteFile(to, []byte("the one before"), 0o644)
	err := SaveImages(context.Background(), []string{"a:1"}, to, nil)
	if err == nil || !strings.Contains(err.Error(), "no space left on device") {
		t.Errorf("err = %v", err)
	}
	if b, _ := os.ReadFile(to); string(b) != "the one before" {
		t.Errorf("a failed save replaced the file there (%d bytes)", len(b))
	}
}
