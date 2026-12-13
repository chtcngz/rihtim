//go:build darwin

package main

// newTray: no icon on macOS. The systray library would take the application's delegate, which is
// Wails'; closing the window quits, as before.
func newTray(*App) trayIcon { return nil }
