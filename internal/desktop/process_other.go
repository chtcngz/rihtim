//go:build !windows

package desktop

func processRuns(...string) bool { return false }
