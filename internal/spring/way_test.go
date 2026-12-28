package spring

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/reach"
)

// A docker whose first helper says nothing, or only its greeting; the next ones work.
func TestDialPassesOverASilentHelper(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in for docker is a shell script")
	}
	old := patience
	patience = 500 * time.Millisecond
	t.Cleanup(func() { patience = old })
	for name, first := range map[string]string{"nothing": "", "no answer to the port": "echo '" + reach.Hello + " 80'"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			script := "#!/bin/sh\ncd '" + dir + "'\nif [ ! -e tried ]; then touch tried; " + first + "\ncat >/dev/null; exit; fi\n" +
				"echo again >>tried; echo '" + reach.Hello + " 80'; read -r port; echo ok; echo \"to $port\"; cat >/dev/null\n"
			if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			c := &Container{ID: "x", Image: func(context.Context) (string, error) { return "relay", nil }}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			conn, err := c.Dial(ctx, 80)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			b := make([]byte, 5)
			if n, err := conn.Read(b); err != nil || string(b[:n]) != "to 80" {
				t.Errorf("%q, %v", b[:n], err)
			}
		})
	}
}
