package askai

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"

	"github.com/chtcngz/rihtim/internal/run"
)

// Goes is where a question ends up, for the window to say so.
type Goes struct {
	To   string `json:"to"`   // "server" (of the settings), "anthropic", "provider" (a cloud's), "" when it is not known
	Name string `json:"name"` // the server's host or the provider's name
	By   string `json:"by"`   // at Anthropic: "account" (signed in on this computer), "key" (of the settings) or ""
}

var providers = map[string]string{"bedrock": "Amazon Bedrock", "vertex": "Google Cloud", "foundry": "Microsoft Foundry"}

// Where tells where the CLI sends what it is asked. The CLI is asked itself who it is signed in with, as a
// provider can also be chosen at its login; one that does not tell is taken by its settings.
func Where(ctx context.Context, cli string, s Setup) Goes {
	var said struct {
		LoggedIn bool   `json:"loggedIn"`
		Provider string `json:"apiProvider"`
	}
	// It ends with an error when nobody is signed in, and still says the rest.
	out, _ := run.Output(ctx, "", cli, "auth", "status", "--json")
	_ = json.Unmarshal([]byte(out), &said)
	return whereOf(s, said.Provider, said.LoggedIn)
}

func whereOf(s Setup, provider string, signedIn bool) Goes {
	if provider == "" {
		for p := range providers {
			if on := s.Env["CLAUDE_CODE_USE_"+strings.ToUpper(p)]; on != "" && on != "0" && !strings.EqualFold(on, "false") {
				provider = p
			}
		}
	}
	if provider != "" && provider != "firstParty" {
		return Goes{To: "provider", Name: orElse(providers[provider], provider)}
	}
	if base := s.Env[envURL]; base != "" {
		u, err := url.Parse(base)
		if err != nil || u.Host == "" {
			return Goes{}
		}
		if h := u.Hostname(); h != "anthropic.com" && !strings.HasSuffix(h, ".anthropic.com") {
			return Goes{To: "server", Name: u.Host}
		}
	}
	switch {
	case s.Env[envToken] != "" || s.Env[envKey] != "" || s.Helper:
		return Goes{To: "anthropic", By: "key"}
	case signedIn:
		return Goes{To: "anthropic", By: "account"}
	}
	return Goes{To: "anthropic"}
}
