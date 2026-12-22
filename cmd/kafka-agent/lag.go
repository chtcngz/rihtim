package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/twmb/franz-go/pkg/kadm"
)

// Kafka offsets are positions, not record counts. Never clamp invalid
// commits to zero or present an unavailable partition as caught up.
type lagRow struct {
	Topic                            string
	Partition                        int32
	Commit, Start, End, Lag, Problem string
}

func lagAt(commit, start, end int64) (string, string) {
	switch {
	case commit < 0:
		return "", "no commit"
	case start < 0 || end < start:
		return "", "inconsistent bounds"
	case commit < start:
		return "", "commit expired"
	case commit > end:
		return "", "commit beyond high watermark"
	default:
		return fmt.Sprint(end - commit), ""
	}
}

func groupLag(ctx context.Context, a *kadm.Client, group string) ([]lagRow, error) {
	if group == "" {
		return nil, errors.New("select a group")
	}
	// Asked first: a partition assigned meanwhile is then in neither answer,
	// rather than taken for one without a commit.
	g, err := describeGroup(ctx, a, group)
	if err != nil {
		return nil, err
	}
	commits, err := a.FetchOffsets(ctx, group)
	if err != nil {
		return nil, err
	}
	commits = withAssigned(commits, g.assigned)
	rows := []lagRow{}
	if len(commits) == 0 {
		return rows, nil
	}
	names := make([]string, 0, len(commits))
	for t := range commits {
		names = append(names, t)
	}
	starts, startsErr := a.ListStartOffsets(ctx, names...)
	ends, endsErr := a.ListEndOffsets(ctx, names...)
	for _, c := range commits.Sorted() {
		if c.Err != nil {
			return nil, c.Err
		}
		rows = append(rows, lagOf(c.Topic, c.Partition, c.At, starts, startsErr, ends, endsErr))
	}
	return rows, nil
}

// withAssigned adds the partitions a member reads but never committed. Left
// out, they would make the group look smaller and less behind than it is.
func withAssigned(commits kadm.OffsetResponses, assigned kadm.TopicsSet) kadm.OffsetResponses {
	assigned.Each(func(t string, p int32) {
		if _, ok := commits.Lookup(t, p); !ok {
			if commits == nil {
				commits = kadm.OffsetResponses{}
			}
			commits.Add(kadm.OffsetResponse{Offset: kadm.Offset{Topic: t, Partition: p, At: -1}})
		}
	})
	return commits
}

func lagOf(t string, p int32, commit int64, starts kadm.ListedOffsets, startsErr error, ends kadm.ListedOffsets, endsErr error) lagRow {
	row := lagRow{Topic: t, Partition: p}
	if commit >= 0 {
		row.Commit = fmt.Sprint(commit)
	}
	start, err := offset(starts, startsErr, t, p)
	if err == nil {
		row.Start = fmt.Sprint(start)
		var end int64
		if end, err = offset(ends, endsErr, t, p); err == nil {
			row.End = fmt.Sprint(end)
			row.Lag, row.Problem = lagAt(commit, start, end)
			return row
		}
	}
	row.Problem = "unavailable: " + err.Error()
	return row
}
