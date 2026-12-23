package backup

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// The helper image is pulled through EnsureImage where the app sets it (internal/pull), and its
// failure says how to get the image.
func TestArchiveImageGoesThroughEnsureImage(t *testing.T) {
	t.Setenv("PATH", t.TempDir()) // no docker: the engine is taken not to have the image
	old := EnsureImage
	t.Cleanup(func() { EnsureImage = old })
	var asked []string
	EnsureImage = func(_ context.Context, image, reason string) error {
		asked = append(asked, image+" for "+reason)
		return nil
	}
	if err := ensureArchiveImage(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(asked) != 1 || asked[0] != ArchiveImage()+" for backups" {
		t.Fatalf("asked %v", asked)
	}
	EnsureImage = func(context.Context, string, string) error { return errors.New("nexus.corp:8082: manifest unknown") }
	err := ensureArchiveImage(context.Background())
	if err == nil || !strings.Contains(err.Error(), "could not be pulled (nexus.corp:8082: manifest unknown)") || !strings.Contains(err.Error(), "load it from a file") {
		t.Fatalf("err %v", err)
	}
}
