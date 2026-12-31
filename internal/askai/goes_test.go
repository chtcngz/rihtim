package askai

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestWhereOf(t *testing.T) {
	for _, c := range []struct {
		name     string
		env      map[string]string
		provider string
		signedIn bool
		want     Goes
	}{
		{"nothing set, signed in", nil, "firstParty", true, Goes{"anthropic", "", "account"}},
		{"nothing set, not signed in", nil, "firstParty", false, Goes{"anthropic", "", ""}},
		{"a key and no server", map[string]string{envKey: "k"}, "firstParty", true, Goes{"anthropic", "", "key"}},
		{"a server", map[string]string{envURL: "https://user:pw@llm.example:8443/v", envToken: "k"}, "firstParty", true, Goes{"server", "llm.example:8443", ""}},
		{"Anthropic by its address", map[string]string{envURL: "https://api.anthropic.com"}, "firstParty", true, Goes{"anthropic", "", "account"}},
		{"only like Anthropic's", map[string]string{envURL: "https://notanthropic.com"}, "", false, Goes{"server", "notanthropic.com", ""}},
		{"a cloud, by the CLI", map[string]string{envURL: "https://llm.example"}, "bedrock", true, Goes{"provider", "Amazon Bedrock", ""}},
		{"a cloud, by the settings", map[string]string{"CLAUDE_CODE_USE_VERTEX": "1"}, "", false, Goes{"provider", "Google Cloud", ""}},
		{"a cloud that is off", map[string]string{"CLAUDE_CODE_USE_VERTEX": "0"}, "", true, Goes{"anthropic", "", "account"}},
		{"one not known here", nil, "gateway", true, Goes{"provider", "gateway", ""}},
		{"an address that is none", map[string]string{envURL: "llm"}, "", true, Goes{}},
	} {
		if got := whereOf(Setup{Env: c.env}, c.provider, c.signedIn); got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestWhereAsksTheCLI(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a shell script plays the CLI")
	}
	cli := filepath.Join(t.TempDir(), "claude")
	for text, want := range map[string]Goes{
		`echo '{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty","email":"x@example.com"}'`: {"anthropic", "", "account"},
		`echo '{"loggedIn":true,"apiProvider":"foundry"}'`:                                                     {"provider", "Microsoft Foundry", ""},
		`echo "unknown command" >&2; exit 1`:                                                                   {"anthropic", "", ""},
	} {
		if err := os.WriteFile(cli, []byte("#!/bin/sh\n"+text+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		if got := Where(t.Context(), cli, Setup{}); got != want {
			t.Errorf("%s: %+v", text, got)
		}
	}
}
