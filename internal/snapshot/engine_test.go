package snapshot

import (
	"fmt"
	"testing"
)

// Docker's order of the mounts differs from one inspect to the next: that is no change.
func TestContainerReadsTheSame(t *testing.T) {
	a := `{"Type":"volume","Name":"p_a","Source":"/v/a","Destination":"/a","RW":true}`
	b := `{"Type":"bind","Source":"/w","Destination":"/host","RW":false}`
	read := func(mounts, finished string) string {
		c, err := readContainer(fmt.Sprintf(`"exited" "/w" "db" [%s] "2026-01-01T00:00:00Z" %q "sha256:1"`, mounts, finished))
		if err != nil || c.service != "db" || len(c.mounts) != 2 || c.image != "sha256:1" {
			t.Fatal(c, err)
		}
		return fmt.Sprintf("%+v", c)
	}
	if read(a+","+b, "x") != read(b+","+a, "x") {
		t.Error("another order reads as another container")
	}
	if read(a+","+b, "x") == read(a+","+b, "y") {
		t.Error("a container that ran meanwhile reads the same")
	}
	if _, err := readContainer(`"exited" null`); err == nil {
		t.Error("half an answer is taken")
	}
}
