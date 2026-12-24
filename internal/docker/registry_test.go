package docker

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestRegistries(t *testing.T) {
	withConfig(t, `{
		"auths": {"https://index.docker.io/v1/": {}, "nexus.corp:8082": {"auth": "ZGV2OnB3"}, "gone.corp": {}, "tok.corp": {"identitytoken": "x"}},
		"credsStore": "desktop", "credHelpers": {"ghcr.io": "gh"}
	}`, map[string]map[string][2]string{
		"desktop": {"https://index.docker.io/v1/": {"me", "hub"}, "https://index.docker.io/v1/access-token": {"me", "a"}, "harbor.corp": {"<token>", "t"}},
		"gh":      {"ghcr.io": {"octo", "s"}},
	})
	want := []Registry{{"docker.io", "me", true}, {"ghcr.io", "octo", false}, {"harbor.corp", "", false}, {"nexus.corp:8082", "dev", false}, {"tok.corp", "", false}}
	if got := Registries(); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
}

func TestCleanRegistry(t *testing.T) {
	for in, want := range map[string]string{
		"https://Nexus.corp:8082/": "nexus.corp:8082", "ghcr.io": "ghcr.io", "localhost:5000": "localhost:5000", "[::1]:5000": "[::1]:5000",
		"": "docker.io", "index.docker.io": "docker.io", "https://index.docker.io/v1/": "docker.io",
	} {
		if got, err := CleanRegistry(in); err != nil || got != want {
			t.Errorf("CleanRegistry(%q) = %q %v", in, got, err)
		}
	}
	for _, in := range []string{"--help", "a b", "host:port", "x;y"} {
		if got, err := CleanRegistry(in); err == nil {
			t.Errorf("CleanRegistry(%q) = %q", in, got)
		}
	}
}

// docker logout can leave a login where it is and still end well (its credential store refused).
func TestSignOutThatLeavesTheLogin(t *testing.T) {
	withConfig(t, `{"auths": {"nexus.corp:8082": {"auth": "ZGV2OnB3"}}}`, nil)
	old := dockerWithInput
	dockerWithInput = func(context.Context, string, ...string) error { return nil }
	defer func() { dockerWithInput = old }()
	if err := SignOut(context.Background(), "nexus.corp:8082"); err == nil {
		t.Error("signed out, though the login is still there")
	}
	if err := SignOut(context.Background(), "docker.io"); err != nil {
		t.Error(err)
	}
}

func TestLoginAndLogout(t *testing.T) {
	withConfig(t, `{}`, nil)
	var ran [][]string
	var fed string
	fail := error(nil)
	old := dockerWithInput
	dockerWithInput = func(_ context.Context, input string, args ...string) error {
		ran, fed = append(ran, args), input
		return fail
	}
	defer func() { dockerWithInput = old }()
	ctx := context.Background()
	if err := SignIn(ctx, "https://nexus.corp:8082/", " dev ", "s3cret"); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(ran[0], []string{"login", "--username=dev", "--password-stdin", "nexus.corp:8082"}) || fed != "s3cret" {
		t.Errorf("ran %q, fed %q", ran[0], fed)
	}
	if strings.Contains(strings.Join(ran[0], " "), "s3cret") {
		t.Error("the password is in the arguments")
	}
	SignIn(ctx, "docker.io", "me", "x")
	SignOut(ctx, "docker.io")
	SignOut(ctx, "nexus.corp:8082")
	if got := ran[1:]; !reflect.DeepEqual(got, [][]string{{"login", "--username=me", "--password-stdin"}, {"logout"}, {"logout", "nexus.corp:8082"}}) {
		t.Errorf("%q", got)
	}
	n := len(ran)
	if SignIn(ctx, "nexus.corp", "", "x") == nil || SignIn(ctx, "nexus.corp", "dev", "") == nil || SignIn(ctx, "--x", "a", "b") == nil {
		t.Error("an empty login or a bad address was taken")
	}
	if len(ran) != n {
		t.Error("docker was run for it")
	}
	fail = errors.New("unauthorized")
	if SignIn(ctx, "nexus.corp", "dev", "bad") == nil {
		t.Error("a refused login passed")
	}
}
