package ownengine

import (
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A computer without internet: an engine that is there is updated from the package, and one is set up
// on a Windows without WSL. It takes WSL off the computer and shuts the test's programs off from the
// network, so only on GitHub's machine: ui-test, own-hard, the part Offline.
func TestHardOffline(t *testing.T) {
	path := os.Getenv("RIHTIM_TEST_PACKAGE")
	if os.Getenv("RIHTIM_TEST_OWN_ENGINE") == "" || path == "" {
		t.Skip("takes WSL and the network away: RIHTIM_TEST_OWN_ENGINE=1 and RIHTIM_TEST_PACKAGE=<the package>")
	}
	ctx := t.Context()
	ps := func(script string) string {
		t.Helper()
		out, err := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-Command", "$ErrorActionPreference='Stop'; "+script).CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", script, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	docker := func(want string, args ...string) {
		t.Helper()
		if out, err := cli(t, "", args...); err != nil || !strings.Contains(out, want) {
			t.Errorf("docker %v: %v\n%s\nwant %q", args, err, out, want)
		}
	}
	appVersion(t, "t1")

	// While there is internet: the main version before, without the tar the copy of the data needs.
	now, file := DockerVersion, engineFile
	DockerVersion, engineFile = "28.5.2", docker28
	err := installer(t).Run(ctx)
	DockerVersion, engineFile = now, file
	if err != nil {
		t.Fatal(err)
	}
	UsePath()
	docker("28.5.2", "version", "--format", "{{.Server.Version}}")
	docker("", "volume", "create", "kept")
	if _, err := runWSL(ctx, nil, "-d", Distro, "-u", "root", "-e", "sh", "-c", "apk del tar"); err != nil {
		t.Fatal(err)
	}

	self, err := os.Executable()
	if err == nil {
		self, err = filepath.EvalSymlinks(self) // the firewall takes no RUNNER~1
	}
	if err != nil {
		t.Fatal(err)
	}
	const vm = "'{40E0AC32-46A5-438A-A0B2-2B479E8F2E90}'" // WSL's, for Windows' firewall
	t.Cleanup(func() {
		_ = exec.Command("powershell.exe", "-NoProfile", "-Command", "Remove-NetFirewallRule -DisplayName rihtim-offline; Set-NetFirewallHyperVVMSetting -Name "+vm+" -DefaultOutboundAction Allow").Run()
	})
	for _, p := range []string{self, helperExe()} {
		ps("New-NetFirewallRule -DisplayName rihtim-offline -Direction Outbound -Action Block -Program '" + p + "' | Out-Null")
	}
	ps("Set-NetFirewallHyperVVMSetting -Name " + vm + " -DefaultOutboundAction Block")
	offline := func() {
		t.Helper()
		c := http.Client{Timeout: 5 * time.Second}
		if r, err := c.Get("https://download.docker.com/"); err == nil {
			r.Body.Close()
			t.Fatal("this program still reaches the internet")
		}
		if out, err := runWSL(ctx, nil, "-d", Distro, "-u", "root", "-e", "wget", "-T", "5", "-qO-", "http://dl-cdn.alpinelinux.org/"); err == nil {
			t.Fatal("the engine's Linux still reaches the internet", out)
		}
	}
	offline()

	i := installer(t)
	i.Package = path
	if err := i.Update(ctx); err != nil {
		t.Fatal(err)
	}
	docker(now, "version", "--format", "{{.Server.Version}}")
	docker("kept", "volume", "ls", "-q")

	if err := Remove(ctx); err != nil {
		t.Fatal(err)
	}
	t.Log(ps("$k = Get-ChildItem HKLM:\\SOFTWARE\\Microsoft\\Windows\\CurrentVersion\\Uninstall | Where-Object { $_.GetValue('DisplayName') -eq 'Windows Subsystem for Linux' }; " +
		"if (!$k) { throw 'WSL is not here as a program' }; $p = Start-Process msiexec -ArgumentList '/x',$k.PSChildName,'/qn','/norestart' -Wait -PassThru; \"WSL removed: $($p.ExitCode)\""))
	i = installer(t)
	if i.goodWSL(ctx) {
		t.Fatal("WSL is still here")
	}
	appVersion(t, "t1")
	i.Package = path
	if err := i.Run(ctx); err != nil {
		t.Fatal(err)
	}
	offline()
	out, err := runWSL(ctx, nil, "--version")
	if err != nil || wslVersion(out) != "3.0.5.0" {
		t.Error("not the package's WSL", err, out)
	}
	docker(now, "version", "--format", "{{.Server.Version}}")
	docker("5.", "compose", "version", "--short")
	if err := Remove(ctx); err != nil {
		t.Error(err)
	}
}
