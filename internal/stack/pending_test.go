package stack

import "testing"

func TestChangesData(t *testing.T) {
	for _, c := range []struct {
		args []string
		want bool
	}{
		{nil, false}, {[]string{"up", "-d"}, true}, {[]string{"start", "db"}, true}, {[]string{"restart"}, true}, {[]string{"create"}, true},
		{[]string{"run", "db"}, true}, {[]string{"down"}, false}, {[]string{"down", "--remove-orphans", "-v"}, true}, {[]string{"rm", "-s", "-f", "-v", "db"}, true}, {[]string{"stop"}, false}, {[]string{"ps"}, false},
	} {
		if got := changesData(c.args); got != c.want {
			t.Errorf("%v: %v", c.args, got)
		}
	}
}
