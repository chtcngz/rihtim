// The playground's workers: one program, one role a container. They place orders, pay and ship them,
// count page views and write logs, so that every store of the workspace keeps filling.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"sort"
	"strings"
	"syscall"
)

var roles = map[string]func(context.Context) error{
	"init":       runInit,
	"traffic":    runTraffic,
	"payment":    runPayment,
	"shipping":   runShipping,
	"analytics":  runAnalytics,
	"audit":      runAudit,
	"log-writer": runLogWriter,
	"lab":        runLab,
	"check":      runCheck,
}

func main() {
	role := ""
	if len(os.Args) > 1 {
		role = os.Args[1]
	}
	run, ok := roles[role]
	if !ok {
		names := make([]string, 0, len(roles))
		for name := range roles {
			names = append(names, name)
		}
		sort.Strings(names)
		fmt.Fprintln(os.Stderr, "usage: workers "+strings.Join(names, "|"))
		os.Exit(2)
	}
	setLogger(role)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil && ctx.Err() == nil {
		slog.Error("stopped", "error", err)
		os.Exit(1) // Docker starts it again
	}
}

// setLogger gives the roles different log formats: JSON for the money, key=value for the rest.
func setLogger(role string) {
	opts := &slog.HandlerOptions{}
	if os.Getenv("LOG_LEVEL") == "debug" {
		opts.Level = slog.LevelDebug
	}
	var h slog.Handler = slog.NewTextHandler(os.Stdout, opts)
	if role == "payment" || role == "audit" {
		h = slog.NewJSONHandler(os.Stdout, opts)
	}
	slog.SetDefault(slog.New(h))
}
