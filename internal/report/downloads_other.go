//go:build !windows

package report

// Downloads is where a report goes: the folder a file for somebody else is looked for in.
func Downloads() string { return homeDownloads() }
