//go:build windows

package main

// hasTrayHost: Windows always has its notification area.
func hasTrayHost() bool { return true }
