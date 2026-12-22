package docker

import (
	"os"
	"testing"

	"github.com/chtcngz/rihtim/internal/dockertest"
)

func TestMain(m *testing.M) {
	dockertest.Main()
	os.Exit(m.Run())
}
