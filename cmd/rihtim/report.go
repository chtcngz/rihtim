package main

import (
	"fmt"

	"github.com/chtcngz/rihtim/internal/anon"
	"github.com/chtcngz/rihtim/internal/applog"
	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/report"
	"github.com/chtcngz/rihtim/internal/stack"
)

// reportCmd writes the problem report without the window: that may be what does not open.
func reportCmd(dir string, args []string, names *anon.Anon) error {
	to := report.Downloads()
	if len(args) > 0 {
		to = args[0]
	}
	ctx, stop := untilStopped()
	defer stop()
	root, _ := workspace(dir) // none is no reason to give none
	path, list, err := report.Write(ctx, report.Options{
		Dir: to, LogDir: applog.Dir(), App: version, Clean: names,
		Extra: []report.Section{
			report.Docker(false),
			report.Workspace(root, func() (*config.Config, error) {
				s, err := stack.Open(root)
				if err != nil {
					return nil, err
				}
				c, _, err := s.Load()
				return c, err
			}),
		},
	})
	if err != nil {
		return err
	}
	fmt.Println(path)
	if list != "" {
		fmt.Printf("\nWhat its stand-ins stand for (not in the file, for you only):\n%s\n", list)
	}
	return nil
}
