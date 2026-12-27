package stack

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/chtcngz/rihtim/internal/config"
)

// planned is a task's output that keeps the plans it is told, merged as the app does.
type planned struct {
	bytes.Buffer
	plan Plan
}

func (p *planned) Plan(later Plan) { p.plan = p.plan.Merge(later) }

func TestStartsOf(t *testing.T) {
	c := &config.Config{Project: "shop"}
	c.Gateway.Kind = config.NoGateway
	db := &config.Service{Name: "db", Compose: map[string]any{"container_name": "my_db"}}
	mig := &config.Service{Name: "mig", Compose: map[string]any{"container_name": "${X}", "depends_on": map[string]any{
		"db": map[string]any{"condition": "service_healthy"}, "off": nil}}}
	web := &config.Service{Name: "web", Compose: map[string]any{"depends_on": map[string]any{
		"mig": map[string]any{"condition": "service_completed_successfully"}, "db": nil}}}
	jobs := &config.Service{Name: "jobs", Compose: map[string]any{"depends_on": []any{"web"}}}
	got := startsOf(c, []*config.Service{db, mig, web, jobs}, map[string]string{"web": "local"})
	want := []PlanService{
		{Name: "db", Container: "my_db", Needs: []Need{}},
		{Name: "mig", Needs: []Need{{"db", "healthy"}}}, // off is not started
		{Name: "web", Needs: []Need{{"db", "started"}, {"mig", "done"}}, Skip: "local"},
		{Name: "jobs", Needs: []Need{{"web", "started"}}},
		{Name: c.SwitchName(), Needs: []Need{}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
}

// The services are listed in the order they can start, whatever order the workspace has them in.
func TestStartsInTheOrderOfNeeds(t *testing.T) {
	cases := []struct {
		name     string
		services []string // "name: what it needs"
		want     []string
	}{
		{"a chain written backwards", []string{"web: api", "api: mig db", "mig: db", "db:"}, []string{"db", "mig", "api", "web"}},
		{"those that start together keep their order", []string{"web: db", "redis:", "api: db", "db:", "mail:"}, []string{"redis", "db", "mail", "web", "api"}},
		{"the longest way counts", []string{"a: db c", "db:", "b: db", "c: b"}, []string{"db", "b", "c", "a"}},
		{"one that is not started holds nothing back", []string{"web: off", "db:"}, []string{"web", "db"}},
		{"nothing is lost in a circle", []string{"a: b", "b: a", "c:"}, []string{"c", "b", "a"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := &config.Config{Project: "shop"}
			c.Gateway.Kind = config.NoGateway
			var targets []*config.Service
			for _, line := range tc.services {
				name, needs, _ := strings.Cut(line, ":")
				on := []any{}
				for _, n := range strings.Fields(needs) {
					on = append(on, n)
				}
				targets = append(targets, &config.Service{Name: name, Compose: map[string]any{"depends_on": on}})
			}
			var got []string
			for _, s := range startsOf(c, targets, nil) {
				got = append(got, s.Name)
			}
			if want := append(tc.want, c.SwitchName()); !reflect.DeepEqual(got, want) {
				t.Fatalf("got %v, want %v", got, want)
			}
		})
	}
}

func TestPlanMerge(t *testing.T) {
	first := Plan{Project: "shop", Services: []PlanService{{Name: "db"}}}
	got := first.Merge(Plan{Images: []string{}}).Merge(Plan{Builds: []string{"api"}, Images: []string{"redis:7"}})
	want := Plan{Project: "shop", Services: first.Services, Builds: []string{"api"}, Images: []string{"redis:7"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
}

// A start tells its services and only the images it lacks, before it pulls the first one; an update
// tells every image it pulls again.
func TestUpAndUpdateTellTheirPlan(t *testing.T) {
	s, _ := pullWorkspace(t, func(bool) error { return errors.New("offline") })
	compose := "services:\n  db:\n    image: alpine:3.20\n  cache:\n    image: redis:7\n    depends_on: [db]\n"
	if err := os.WriteFile(filepath.Join(s.Root, "docker-compose.yml"), []byte(compose), 0o644); err != nil {
		t.Fatal(err)
	}
	old := HasImage
	t.Cleanup(func() { HasImage = old })
	HasImage = func(_ context.Context, image string) bool { return image != "redis:7" }

	var out planned
	if err := s.Up(context.Background(), &out); err == nil {
		t.Fatal("the pull fails, the start does not")
	}
	if got := out.plan; got.Project != "rihtim-pull-test" || !reflect.DeepEqual(got.Images, []string{"redis:7"}) ||
		len(got.Services) < 2 {
		t.Fatalf("start: %+v", got)
	}
	for _, svc := range out.plan.Services {
		if svc.Name == "cache" && !reflect.DeepEqual(svc.Needs, []Need{{"db", "started"}}) {
			t.Fatalf("cache needs %+v", svc.Needs)
		}
	}

	out = planned{}
	if err := s.Update(context.Background(), &out, "", "db"); err == nil {
		t.Fatal("the pull fails, the update does not")
	}
	if !reflect.DeepEqual(out.plan.Images, []string{"alpine:3.20"}) {
		t.Fatalf("update: %+v", out.plan)
	}
}
