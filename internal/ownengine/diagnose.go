package ownengine

import (
	"strings"
)

// Problem is why the engine does not run: a code the window has a sentence and a way out for, and what
// was said word for word.
type Problem struct {
	Code string   `json:"code"`
	Text string   `json:"text"`
	Rows []string `json:"rows,omitempty"` // the last lines of the engine's log
}

func (p *Problem) Error() string { return p.Text }

// Codes, from the outside in: Windows, WSL, the distribution, the engine.
const (
	NoVirtualization = "virtualization" // turned off in the computer's firmware
	NoWSL            = "wsl"            // not installed, or not whole
	NeedsRestart     = "restart"        // Windows has to be started again to finish WSL
	WSLHeld          = "wsl-held"       // WSL has to be ended for the engine's disk, and others use it
	WSLStopped       = "wsl-stopped"    // something else shut WSL down
	NoDistro         = "distro"         // the engine's distribution is not there
	DiskFull         = "disk"
	BadConfig        = "config" // daemon.json
	NoMemory         = "memory"
	NoNetwork        = "network"
	Crashed          = "crash" // the rest: its own words are all there is
)

// lasting ones do not go by trying again.
func lasting(code string) bool {
	switch code {
	case NoVirtualization, NoWSL, NeedsRestart, NoDistro, WSLHeld, WSLForbidden:
		return true
	}
	return false
}

var signs = []struct {
	code string
	any  []string
}{
	{NoVirtualization, []string{"HCS_E_HYPERV_NOT_INSTALLED", "0x80370102", "HCS_E_HYPERV_NOT_PRESENT"}},
	{NeedsRestart, []string{"ERROR_SUCCESS_REBOOT_REQUIRED", "0x80070bc2", "HCS_E_SERVICE_NOT_AVAILABLE", "0x80370114"}},
	{WSLForbidden, []string{"ERROR_ACCESS_DISABLED_BY_POLICY", "0x800704ec"}},
	{NoWSL, []string{"WSL_E_WSL_OPTIONAL_COMPONENT_REQUIRED", "WSL_E_WSL_MOUNT_NOT_SUPPORTED", "REGDB_E_CLASSNOTREG", "0x80040154", "0x8007019e", "executable file not found", "wsl.exe --install"}},
	{NoDistro, []string{"WSL_E_DISTRO_NOT_FOUND"}},
	{NoDrive, []string{"MountDisk/ERROR_FILE_NOT_FOUND", "MountDisk/ERROR_PATH_NOT_FOUND", "FVE_E_LOCKED_VOLUME", "0x80310000"}},
	{DiskFull, []string{"no space left on device", "ERROR_DISK_FULL", "0x80070070", "not enough space on the disk", "read-only file system"}},
	{BadConfig, []string{"unable to configure the Docker daemon with file"}},
	{NoMemory, []string{"cannot allocate memory", "out of memory", "0x800705aa", "0x8007000e"}},
	{NoNetwork, []string{"no such host", "network is unreachable", "i/o timeout", "TLS handshake timeout", "temporary error (try again later)", "connection refused", "proxyconnect"}},
}

// diagnose reads what a program said.
func diagnose(text string, rows []string) *Problem {
	low := strings.ToLower(text)
	for _, s := range signs {
		for _, w := range s.any {
			if strings.Contains(low, strings.ToLower(w)) {
				return &Problem{s.code, text, rows}
			}
		}
	}
	return &Problem{Crashed, text, rows}
}
