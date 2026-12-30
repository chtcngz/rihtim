package explorer

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"strings"
	"testing"
	"testing/fstest"
)

// relayFS is an executable with an agent's archive of that version inside.
func relayFS(t *testing.T, first, tag string) fstest.MapFS {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	w := tar.NewWriter(gz)
	body := `[{"Config":"c.json","RepoTags":["` + tag + `"],"Layers":["layer.tar"]}]`
	if err := w.WriteHeader(&tar.Header{Name: first, Mode: 0o644, Size: int64(len(body))}); err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte(body))
	_ = w.Close()
	_ = gz.Close()
	return fstest.MapFS{relayArchive: {Data: buf.Bytes()}}
}

func relayTag(c string) string { return relayRepo + ":" + strings.Repeat(c, 64) }

func TestRelayVersion(t *testing.T) {
	if got, err := relayVersion(relayFS(t, "manifest.json", relayTag("a")), relayArchive); err != nil || got != relayTag("a") {
		t.Fatalf("%q %v", got, err)
	}
	if _, err := relayVersion(fstest.MapFS{}, relayArchive); err == nil || !strings.Contains(err.Error(), "tools/relayimage") {
		t.Fatalf("a build without the relay: %v", err)
	}
	for name, files := range map[string]fstest.MapFS{
		"manifest not first": relayFS(t, "layer.tar", relayTag("a")),
		"another image":      relayFS(t, "manifest.json", "evil/agent:latest"),
		"not gzip":           {relayArchive: {Data: []byte("not an archive")}},
	} {
		if _, err := relayVersion(files, relayArchive); err == nil || !strings.Contains(err.Error(), "damaged") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// The chaos tests ask for the image alone, with no session; it is loaded once.
func TestRelayImage(t *testing.T) {
	eng := &fakeEngine{loads: relayTag("b")}
	m, err := NewManager(func() (Engine, error) { return eng, nil })
	if err != nil {
		t.Fatal(err)
	}
	m.relay = relayFS(t, "manifest.json", relayTag("b"))
	for range 2 {
		if ref, err := m.RelayImage(t.Context()); err != nil || ref != relayTag("b") {
			t.Fatal(ref, err)
		}
	}
	m.Engine = func() (Engine, error) { return nil, errors.New("no engine") }
	if _, err := m.RelayImage(t.Context()); err == nil {
		t.Fatal("an image without an engine")
	}
}

type otherEngine struct{ *fakeEngine }

func (otherEngine) OtherProcessor(context.Context) bool { return true }

// A server with the other processor gets the image made for that one.
func TestRelayImageForTheOtherProcessor(t *testing.T) {
	m, err := NewManager(func() (Engine, error) { return otherEngine{&fakeEngine{loads: relayTag("c")}}, nil })
	if err != nil {
		t.Fatal(err)
	}
	fs := relayFS(t, "manifest.json", relayTag("b"))
	fs[relayOther] = relayFS(t, "manifest.json", relayTag("c"))[relayArchive]
	m.relay = fs
	if ref, err := m.RelayImage(t.Context()); err != nil || ref != relayTag("c") {
		t.Fatal(ref, err)
	}
}

// Rıhtım's Kafka screen of up to 0.43 leaves its images behind; nothing else is touched.
func TestCleanupDropsTheOldKafkaImages(t *testing.T) {
	old := kafkaRepo + ":" + strings.Repeat("a", 64)
	eng := &fakeEngine{images: []string{old, kafkaRepo + ":mine", relayTag("b"), "team/kafka-agent:" + strings.Repeat("a", 64)}}
	m, err := NewManager(func() (Engine, error) { return eng, nil })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.CleanupOrphans(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(eng.untagged) != 1 || eng.untagged[0] != old {
		t.Fatalf("removed %q", eng.untagged)
	}
}
