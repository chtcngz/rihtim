//go:build linux

package main

import "github.com/godbus/dbus/v5"

// hasTrayHost: the desktop shows status icons (KDE, Xfce, Cinnamon, GNOME with the AppIndicator
// extension...): something owns the StatusNotifierWatcher on the session bus. Without it a hidden
// window could not be brought back, so there is no icon and closing the window quits.
func hasTrayHost() bool {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return false
	}
	defer conn.Close()
	var owned bool
	err = conn.BusObject().Call("org.freedesktop.DBus.NameHasOwner", 0, "org.kde.StatusNotifierWatcher").Store(&owned)
	return err == nil && owned
}
