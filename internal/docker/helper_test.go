package docker

import (
	"context"
	"io"
	"net/http"
	"sync"
	"testing"
	"time"
)

// A tool closed while the engine still creates its container: the engine
// finishes the create, so the container must be removed and not forgotten.
func TestRunHelperClosedWhileCreating(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	removed := make(chan string, 1)
	var once sync.Once
	useEngine(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		switch {
		case r.URL.Path == "/containers/create":
			cancel()
			time.Sleep(100 * time.Millisecond)
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"Id":"late"}`)
		case r.Method == http.MethodDelete:
			once.Do(func() { removed <- r.URL.Path })
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	if id, err := DefaultManager().ActiveClient().RunHelper(ctx, HelperSpec{Name: "tool", Image: "tool", Port: "8080", Network: "n"}); err == nil {
		t.Fatalf("a closed tool was started: %s", id)
	}
	select {
	case path := <-removed:
		if path != "/containers/late" {
			t.Fatal(path)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the container was left behind")
	}
}
