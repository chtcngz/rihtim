package docker

import (
	"bytes"
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/chtcngz/rihtim/internal/dockertest"
)

func argsOf(calls []dockertest.Call) []string {
	var out []string
	for _, c := range calls {
		out = append(out, c.Args)
	}
	return out
}

func TestBuildHistoryAndDetail(t *testing.T) {
	ctx := context.Background()
	calls := dockertest.CLI(t,
		dockertest.Answer{Args: "buildx history ls", Out: `{"ref":"b/n/id1","name":"app","status":"Completed","total_steps":3}` + "\n"},
		dockertest.Answer{Args: "buildx history inspect --format json --builder b id1", Out: `{"Context":".","Dockerfile":"Dockerfile","Target":"prod","Platform":["linux/amd64"],"Error":{"Message":"exit code: 1"}}`},
		dockertest.Answer{Args: "buildx history inspect --format json odd", Out: `not json`},
		dockertest.Answer{Args: "buildx history inspect --format json long", Out: `{}`},
		dockertest.Answer{Args: "buildx history inspect --format json nolog", Out: `{}`},
		dockertest.Answer{Args: "buildx history inspect", Err: "unknown command: history", Code: 1},
		dockertest.Answer{Args: "buildx history logs --progress plain long", Err: "#1 begin\n" + strings.Repeat("é", maxBuildLog)},
		dockertest.Answer{Args: "buildx history logs --progress plain nolog", Code: 1},
		dockertest.Answer{Args: "buildx history logs", Err: "#1 [1/1] RUN x\n#1 1.20 output\n#1 DONE 2.5s\n#2 ...\n"},
		dockertest.Answer{Args: "buildx history rm"},
	)
	list, err := BuildHistory(ctx, "b")
	if err != nil || len(list) != 1 || list[0].ID != "id1" || list[0].Builder != "b" {
		t.Errorf("%+v %v", list, err)
	}
	d, err := InspectBuild(ctx, "b", "id1")
	if err != nil || d.Target != "prod" || d.Error != "exit code: 1" || !reflect.DeepEqual(d.Platforms, []string{"linux/amd64"}) || len(d.Steps) != 1 || d.Steps[0].Millis != 2500 || d.Cut {
		t.Errorf("%+v %v", d, err)
	}
	if _, err := InspectBuild(ctx, "", "odd"); err == nil || !strings.Contains(err.Error(), "docker's output") {
		t.Errorf("odd: %v", err)
	}
	// Of a long log the end is kept, on whole characters, and the steps are of all of it.
	if d, err = InspectBuild(ctx, "", "long"); err != nil || !d.Cut || len(d.Log) > maxBuildLog || !strings.HasPrefix(d.Log, "é") || len(d.Steps) != 1 {
		t.Errorf("long: cut %v, %d bytes, %d steps, %v", d.Cut, len(d.Log), len(d.Steps), err)
	}
	if d, err = InspectBuild(ctx, "", "nolog"); err != nil || !strings.Contains(d.Log, "exit status 1") {
		t.Errorf("no log: %q %v", d.Log, err)
	}
	if _, err := InspectBuild(ctx, "", "other"); err == nil || !strings.Contains(err.Error(), "buildx 0.20 or newer\nto update docker buildx") {
		t.Errorf("an old buildx: %v", err)
	}
	if err := RemoveBuild(ctx, "b", "id1"); err != nil {
		t.Error(err)
	}
	if a := argsOf(calls()); a[len(a)-1] != "buildx history rm --builder b id1" {
		t.Errorf("removed with %q", a[len(a)-1])
	}
	for _, f := range []func() error{
		func() error { _, err := BuildHistory(ctx, "--all"); return err },
		func() error { _, err := InspectBuild(ctx, "--all", "x"); return err },
	} {
		if err := f(); err == nil || !strings.Contains(err.Error(), "no such builder") {
			t.Errorf("an option for a builder: %v", err)
		}
	}
}

func TestBuildListsThatFail(t *testing.T) {
	ctx := context.Background()
	dockertest.CLI(t, dockertest.Answer{Args: "buildx", Err: "the engine is away", Code: 1})
	if _, err := BuildHistory(ctx, ""); err == nil || !strings.Contains(err.Error(), "away") {
		t.Errorf("history: %v", err)
	}
	if _, err := Builders(ctx); err == nil || !strings.Contains(err.Error(), "away") {
		t.Errorf("builders: %v", err)
	}
	if err := CreateBuilder(ctx, &bytes.Buffer{}, "new", true); err == nil || !strings.Contains(err.Error(), "away") {
		t.Errorf("create: %v", err)
	}
	if _, err := parseBuilds("{"); err == nil {
		t.Error("half a line of builds")
	}
	if _, err := parseBuilders("{"); err == nil {
		t.Error("half a line of builders")
	}
}

func TestBuilderActions(t *testing.T) {
	calls := dockertest.CLI(t, dockertest.Answer{Args: "buildx", Out: "done\n"})
	var out bytes.Buffer
	for _, a := range []string{"use", "start", "stop", "rm", "prune"} {
		if err := BuilderAction(context.Background(), &out, a, "multi"); err != nil {
			t.Errorf("%s: %v", a, err)
		}
	}
	want := []string{"buildx use --default multi", "buildx inspect --bootstrap multi", "buildx stop multi", "buildx rm --force multi", "buildx prune --force --builder multi"}
	if got := argsOf(calls()); !reflect.DeepEqual(got, want) {
		t.Errorf("ran %q", got)
	}
}

func TestCreateBuilder(t *testing.T) {
	ctx := context.Background()
	ls := dockertest.Answer{Args: "buildx ls", Out: `{"Name":"old","Driver":"docker-container"}`}
	calls := dockertest.CLI(t, ls, dockertest.Answer{Args: "ps"}, dockertest.Answer{Args: "buildx create"}, dockertest.Answer{Args: "buildx use"})
	if err := CreateBuilder(ctx, &bytes.Buffer{}, "old", false); err == nil || !strings.Contains(err.Error(), "already") {
		t.Errorf("a name that is taken: %v", err)
	}
	if err := CreateBuilder(ctx, &bytes.Buffer{}, "plain", false); err != nil {
		t.Error(err)
	}
	if a := argsOf(calls()); strings.HasPrefix(a[len(a)-1], "buildx use") {
		t.Error("made the one in use unasked")
	}
	if err := CreateBuilder(ctx, &bytes.Buffer{}, "new", true); err != nil {
		t.Error(err)
	}
	if a := argsOf(calls()); a[len(a)-1] != "buildx use --default new" {
		t.Errorf("ran %q", a)
	}
	// One that does not start is not left in the list; a container that was there before stays.
	calls = dockertest.CLI(t, ls, dockertest.Answer{Args: "ps", Out: "c1 moby/buildkit:buildx-stable-1 happy_name\n"}, dockertest.Answer{Args: "buildx create", Err: "no", Code: 1}, dockertest.Answer{Args: "buildx rm"})
	if err := CreateBuilder(ctx, &bytes.Buffer{}, "bad", true); err == nil {
		t.Error("a builder that does not start")
	}
	all := strings.Join(argsOf(calls()), "\n")
	if !strings.Contains(all, "buildx rm --force bad") || strings.Contains(all, "rm -v") || strings.Contains(all, "buildx use") {
		t.Errorf("ran %s", all)
	}
}

func TestRemoveProbesGivesUpWithItsTime(t *testing.T) {
	calls := dockertest.CLI(t, dockertest.Answer{Args: "ps", Out: "mine moby/buildkit:buildx-stable-1 happy_name\nkept moby/buildkit:buildx-stable-1 other_name\n"}, dockertest.Answer{Args: "rm"})
	removeProbes(context.Background(), map[string]bool{"kept": true})
	if a := argsOf(calls()); a[len(a)-1] != "rm -v mine" || len(a) != 2 {
		t.Errorf("ran %q", a)
	}
}

func TestPushAndLoginThroughDocker(t *testing.T) {
	calls := dockertest.CLI(t,
		dockertest.Answer{Args: "push", Out: "pushed\n"},
		dockertest.Answer{Args: "login --username=dev --password-stdin nexus.corp", Out: "Login Succeeded"},
		dockertest.Answer{Args: "login", Err: "unauthorized: bad password\n", Code: 1},
		dockertest.Answer{Args: "logout", Code: 1},
	)
	ctx := context.Background()
	var out bytes.Buffer
	if err := PushImage(ctx, &out, "team/app:1"); err != nil || out.String() != "pushed\n" {
		t.Errorf("%q %v", &out, err)
	}
	if PushImage(ctx, &out, "--all") == nil {
		t.Error("an option for an image")
	}
	if err := SignIn(ctx, "nexus.corp", "dev", "s3cret"); err != nil {
		t.Error(err)
	}
	got := calls()
	if c := got[len(got)-1]; c.Input != "s3cret" || strings.Contains(c.Args, "s3cret") {
		t.Errorf("the password went as %+v", c)
	}
	if err := SignIn(ctx, "other.corp", "dev", "x"); err == nil || err.Error() != "unauthorized: bad password" {
		t.Errorf("a refusal: %v", err)
	}
	if err := SignOut(ctx, "nexus.corp"); err == nil {
		t.Error("a docker that fails without a word")
	}
	if SignOut(ctx, "a b") == nil {
		t.Error("not an address")
	}
}
