package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/chtcngz/rihtim/internal/mcpserver"
	"github.com/chtcngz/rihtim/internal/stack"
	"github.com/chtcngz/rihtim/internal/workspaces"
)

// mcpCmd answers an AI tool until it closes the input. The workspace is looked for at each question: the
// tool may have been started outside of one, and says so then instead of not starting at all.
func mcpCmd(dir string) error {
	ctx, stop := untilStopped()
	defer stop()
	server := mcpserver.New(mcpserver.Options{Version: version, Open: func(name string) (*stack.Stack, error) {
		if name == "" {
			name = dir
		}
		root, err := workspace(name)
		if err != nil {
			var known []string
			for _, w := range workspaces.List() {
				known = append(known, w.Name)
			}
			if len(known) > 0 {
				return nil, fmt.Errorf("no Rıhtım workspace here; give one of these as workspace: %s", strings.Join(known, ", "))
			}
			return nil, err
		}
		return stack.Open(root)
	}})
	err := server.Run(ctx, &mcp.StdioTransport{})
	if errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}

// whyCmd is the same answer without any AI.
func whyCmd(ctx context.Context, s *stack.Stack, args []string) error {
	var names []string
	asJSON := false
	for _, a := range args {
		if a == "--json" {
			asJSON = true
			continue
		}
		names = append(names, a)
	}
	if len(names) == 0 {
		all, err := s.Status(ctx)
		if err != nil {
			return err
		}
		if names = stack.Broken(all); len(names) == 0 && !asJSON {
			fmt.Println("Every service that was started works.")
			return nil
		}
	}
	answers := []stack.Why{}
	for _, n := range names {
		w, err := s.Why(ctx, n)
		if err != nil {
			return err
		}
		answers = append(answers, w)
	}
	if asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(answers)
	}
	for i, w := range answers {
		if i > 0 {
			fmt.Println()
		}
		fmt.Print(mcpserver.WhyText(w))
	}
	return nil
}
