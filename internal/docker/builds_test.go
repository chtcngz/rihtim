package docker

import (
	"context"
	"io"
	"reflect"
	"testing"
)

func TestParseBuilds(t *testing.T) {
	got, err := parseBuilds(`{"cached_steps":1,"completed_at":"2026-12-20T12:27:31.4Z","completed_steps":9,"created_at":"2026-12-20T12:26:51.7Z","name":"app","ref":"desktop-linux/desktop-linux/z3x","status":"Completed","total_steps":9}
{"created_at":"2026-12-21T12:26:51.7Z","name":"web","ref":"b/n/live","status":"Running","total_steps":4,"completed_steps":2}
`)
	want := []Build{
		{ID: "live", Name: "web", Builder: "b", Status: "running", Started: "2026-12-21T12:26:51.7Z", Steps: 4, Completed: 2},
		{ID: "z3x", Name: "app", Builder: "desktop-linux", Status: "completed", Started: "2026-12-20T12:26:51.7Z", Millis: 39700, Steps: 9, Completed: 9, Cached: 1},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("%+v %v", got, err)
	}
}

func TestParseSteps(t *testing.T) {
	got := parseSteps(`#1 [internal] load build definition from Dockerfile
#1 transferring dockerfile: 920B done
#1 DONE 0.0s

#6 [2/4] COPY package.json .
#6 CACHED

#8 [3/4] RUN npm ci
#8 1.204 added 12 packages
#8 DONE 27.6s

#9 [4/4] RUN npm test
#9 0.512 # DONE 3s is only its output
#9 ERROR: process "/bin/sh -c npm test" did not complete successfully: exit code: 1
------
#9 0.512 again
`)
	want := []BuildStep{
		{Name: "[internal] load build definition from Dockerfile"},
		{Name: "[2/4] COPY package.json .", Cached: true},
		{Name: "[3/4] RUN npm ci", Millis: 27600},
		{Name: "[4/4] RUN npm test", Error: `process "/bin/sh -c npm test" did not complete successfully: exit code: 1`},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%+v", got)
	}
}

func TestParseBuilders(t *testing.T) {
	got, err := parseBuilders(`{"Name":"multi","Driver":"docker-container","Current":true,"Nodes":[{"Endpoint":"default","Status":"stopped","Platforms":["linux/amd64","linux/arm64"]}]}
{"Name":"default","Driver":"docker","Nodes":[{"Status":"running","Version":"v0.34.2"}]}
{"Name":"off","Driver":"docker","Nodes":null,"Err":"Cannot connect"}
`)
	if err != nil || len(got) != 3 {
		t.Fatalf("%+v %v", got, err)
	}
	if b := got[0]; !b.Current || b.Builtin || b.Status != "stopped" || b.Platforms != "linux/amd64, linux/arm64" {
		t.Errorf("%+v", b)
	}
	if !got[1].Builtin || got[2].Error != "Cannot connect" {
		t.Errorf("%+v", got[1:])
	}
}

// What comes from the window never reaches docker as an option, nor as nothing at all: history rm
// without a build, say.
func TestBuildNamesAreChecked(t *testing.T) {
	ctx := context.Background()
	for _, id := range []string{"", "--all", "a b"} {
		if RemoveBuild(ctx, "", id) == nil {
			t.Errorf("remove %q", id)
		}
		if _, err := InspectBuild(ctx, "", id); err == nil {
			t.Errorf("inspect %q", id)
		}
		if BuilderAction(ctx, io.Discard, "rm", id) == nil {
			t.Errorf("rm builder %q", id)
		}
		if CreateBuilder(ctx, io.Discard, id, false) == nil {
			t.Errorf("create %q", id)
		}
	}
	if BuilderAction(ctx, io.Discard, "explode", "x") == nil {
		t.Error("an unknown action")
	}
}
