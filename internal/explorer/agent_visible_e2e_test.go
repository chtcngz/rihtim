//go:build e2e

package explorer_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"testing"

	"github.com/chtcngz/rihtim/internal/explorer"
)

// The page lists the topics again as soon as a change is done. A list without
// it reads as a change that failed, and invites doing it twice.
func TestE2EChangesAreVisibleWhenDone(t *testing.T) {
	m := concernManager(t)
	_, ids, _ := concernBrokers(t, 3)
	s := openAgent(t, m, ids[0], &explorer.Login{Manage: true})
	root, err := url.Parse(s.URL)
	if err != nil {
		t.Fatal(err)
	}
	type topicRow struct {
		Name, ID   string
		Partitions []struct{ Leader int }
	}
	var cluster struct {
		Cluster string
		Topics  []topicRow
	}
	list := func(name string) topicRow {
		t.Helper()
		cluster.Topics = nil
		if err := json.Unmarshal([]byte(ok(t, s, "cluster", nil)), &cluster); err != nil {
			t.Fatal(err)
		}
		for _, x := range cluster.Topics {
			if x.Name == name {
				return x
			}
		}
		return topicRow{}
	}
	list("")
	change := func(action, name, id string, params map[string]any) {
		t.Helper()
		params["Action"], params["Topic"], params["ID"] = action, name, id
		params["Cluster"], params["Confirm"] = cluster.Cluster, action+" "+name
		b, _ := json.Marshal(params)
		u, _ := root.Parse("manage")
		r, _ := http.NewRequest("POST", u.String(), bytes.NewReader(b))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Rihtim-Change", "confirm")
		res, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if b, _ := io.ReadAll(res.Body); res.StatusCode != 200 {
			t.Fatalf("%s %s: %s", action, name, b)
		}
	}
	missed := 0
	for i := range 15 {
		name := fmt.Sprintf("wave-%02d", i)
		change("create", name, "", map[string]any{"Partitions": 2, "Replicas": 3})
		row := list(name)
		if len(row.Partitions) != 2 || row.Partitions[0].Leader < 1 || row.Partitions[1].Leader < 1 {
			missed++
			t.Errorf("%s created but listed as %+v", name, row)
			continue
		}
		change("expand", name, row.ID, map[string]any{"Partitions": 4})
		if got := list(name); len(got.Partitions) != 4 {
			missed++
			t.Errorf("%s has 4 partitions but %d are listed", name, len(got.Partitions))
		}
		change("delete", name, row.ID, map[string]any{})
		if got := list(name); got.ID != "" {
			missed++
			t.Errorf("%s deleted but still listed", name)
		}
	}
	t.Log(missed, "stale lists after 15 rounds")
}
