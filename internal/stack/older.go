package stack

import (
	"bytes"
	"context"
	"strings"
	"time"
)

// OlderLogs returns up to count lines of a service's log from right before the line stamped before
// (Docker's timestamp, as Logs writes it with Timestamps), oldest first and stamped too, and whether
// the log starts with them. newer is how many lines the caller has from that line on; more may have
// been logged since.
//
// Docker cannot be asked for them directly: it takes --tail from the end of the log and applies
// --until to what is left, which is nothing. So the tail is read back to that line and beyond.
func (s *Stack) OlderLogs(ctx context.Context, name, before string, newer, count int) ([]string, bool, error) {
	return olderLines(before, newer, count, func(tail int) ([]string, error) {
		var out bytes.Buffer
		if err := s.Logs(ctx, &out, LogOptions{Tail: tail, Timestamps: true, NoPrefix: true}, name); err != nil {
			return nil, err
		}
		// Logs takes a cancelled context for the end of a followed log.
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return stampedLines(out.String()), nil
	})
}

func olderLines(before string, newer, count int, read func(tail int) ([]string, error)) ([]string, bool, error) {
	for tail := newer + count; ; tail *= 2 {
		lines, err := read(tail)
		if err != nil {
			return nil, false, err
		}
		whole := len(lines) < tail
		at := -1
		for i, line := range lines {
			if stamp, _, _ := strings.Cut(line, " "); stamp == before {
				at = i
				break
			}
		}
		switch {
		case at > count:
			return lines[at-count : at], false, nil
		case at > 0:
			return lines[:at], whole, nil
		case whole:
			// Nothing before it, or the line itself is gone: the container was created anew.
			return nil, true, nil
		}
		// So much was logged since that the tail did not reach past the line: further back.
	}
}

// stampedLines leaves out what is not of the log: warnings about the configuration come before it.
func stampedLines(out string) []string {
	var lines []string
	for _, line := range strings.Split(out, "\n") {
		stamp, _, _ := strings.Cut(line, " ")
		if _, err := time.Parse(time.RFC3339Nano, stamp); err == nil {
			lines = append(lines, line)
		}
	}
	return lines
}
