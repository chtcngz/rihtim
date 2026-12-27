package report

import "golang.org/x/sys/windows"

// Downloads is where a report goes: the folder a file for somebody else is looked for in. It may have
// been moved to another drive.
func Downloads() string {
	if dir, err := windows.KnownFolderPath(windows.FOLDERID_Downloads, 0); err == nil {
		return dir
	}
	return homeDownloads()
}
