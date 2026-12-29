package ownengine

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unsafe"

	"github.com/shirou/gopsutil/v4/process"
	"golang.org/x/sys/windows"

	"github.com/chtcngz/rihtim/internal/ownengine/agent"
)

// A computer that sleeps, and one in a company's VPN. ui-test with the category own-hard, parts Sleep and Vpn.

var (
	computecore = windows.NewLazySystemDLL("computecore.dll")
	ntdll       = windows.NewLazySystemDLL("ntdll.dll")
)

// hcs has Windows' service of virtual machines do one thing.
func hcs(do func(operation uintptr) uintptr) (string, error) {
	op, _, _ := computecore.NewProc("HcsCreateOperation").Call(0, 0)
	defer computecore.NewProc("HcsCloseOperation").Call(op)
	if r := do(op); int32(r) < 0 {
		return "", fmt.Errorf("%#x", uint32(r))
	}
	var said *uint16
	r, _, _ := computecore.NewProc("HcsWaitForOperationResult").Call(op, 60000, uintptr(unsafe.Pointer(&said)))
	out := ""
	if said != nil {
		out = windows.UTF16PtrToString(said)
		_, _ = windows.LocalFree(windows.Handle(unsafe.Pointer(said)))
	}
	if int32(r) < 0 {
		return out, fmt.Errorf("%#x %s", uint32(r), out)
	}
	return out, nil
}

// machine is WSL's virtual one, to be frozen: what a computer that sleeps does to it.
func machine(t *testing.T) (freeze, thaw func() error) {
	t.Helper()
	out, err := hcs(func(op uintptr) uintptr {
		r, _, _ := computecore.NewProc("HcsEnumerateComputeSystems").Call(0, op)
		return r
	})
	t.Log("the virtual machines: ", out, err)
	var list []struct{ ID, Owner, State string }
	_ = json.Unmarshal([]byte(out), &list)
	i := slices.IndexFunc(list, func(x struct{ ID, Owner, State string }) bool { return strings.EqualFold(x.Owner, "WSL") })
	if i < 0 {
		t.Fatal("WSL's machine is not among them")
	}
	id, _ := windows.UTF16PtrFromString(list[i].ID)
	var system uintptr
	if r, _, _ := computecore.NewProc("HcsOpenComputeSystem").Call(uintptr(unsafe.Pointer(id)), 0x10000000, uintptr(unsafe.Pointer(&system))); int32(r) < 0 {
		t.Fatalf("WSL's machine is not opened: %#x", uint32(r))
	}
	do := func(name string) func() error {
		return func() error {
			_, err := hcs(func(op uintptr) uintptr {
				r, _, _ := computecore.NewProc(name).Call(system, op, 0)
				return r
			})
			if err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
			return nil
		}
	}
	return do("HcsPauseComputeSystem"), do("HcsResumeComputeSystem")
}

// halt stops the helper and its wsl.exe where they are, until on.
func halt(t *testing.T) (on func()) {
	all := func(name string) {
		list, _ := process.Processes()
		helper := int32(Now(context.Background()).PID)
		if helper == 0 {
			helper = halted
		}
		halted = helper
		for _, p := range list {
			parent, _ := p.Ppid()
			if p.Pid != helper && parent != helper {
				continue
			}
			x, err := windows.OpenProcess(windows.PROCESS_SUSPEND_RESUME, false, uint32(p.Pid))
			if err != nil {
				t.Error(err)
				continue
			}
			ntdll.NewProc(name).Call(uintptr(x))
			windows.CloseHandle(x)
		}
	}
	all("NtSuspendProcess")
	return func() { all("NtResumeProcess") }
}

var halted int32

func clockBy(d time.Duration) error {
	var s windows.Systemtime
	at := time.Now().Add(d).UTC()
	s.Year, s.Month, s.Day = uint16(at.Year()), uint16(at.Month()), uint16(at.Day())
	s.Hour, s.Minute, s.Second, s.Milliseconds = uint16(at.Hour()), uint16(at.Minute()), uint16(at.Second()), uint16(at.Nanosecond()/1e6)
	if ok, _, err := windows.NewLazySystemDLL("kernel32.dll").NewProc("SetSystemTime").Call(uintptr(unsafe.Pointer(&s))); ok == 0 {
		return err
	}
	return nil
}

// off is how far the engine's clock is from Windows'.
func (h *hard) off() time.Duration {
	h.Helper()
	before := time.Now()
	out, err := h.docker(time.Minute, "exec", "clock", "date", "+%s")
	var n int64
	if _, e := fmt.Sscan(out, &n); err != nil || e != nil {
		h.Errorf("its clock: %v %s", err, out)
		return 0
	}
	return time.Unix(n, 0).Sub(before.Add(time.Since(before) / 2)).Round(time.Second)
}

// awake is what has to be so after the computer woke up.
func (h *hard) awake(what, started string) {
	h.Helper()
	at := time.Now()
	answered := false
	for time.Since(at) < 3*time.Minute && !answered {
		out, err := h.docker(20*time.Second, "inspect", "-f", "{{.State.StartedAt}}", "clock")
		if answered = err == nil; answered && out != started {
			h.Errorf("%s: the container was started again: %s, was %s", what, out, started)
		} else if !answered {
			h.Logf("%s: %v", what, err)
			time.Sleep(time.Second)
		}
	}
	h.note("%s: docker answers after %s: %v; %+v", what, time.Since(at).Round(10*time.Millisecond), answered, Now(context.Background()))
	c := http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	var err error
	for end := time.Now().Add(time.Minute); time.Now().Before(end); time.Sleep(time.Second) {
		var r *http.Response
		if r, err = c.Get("http://127.0.0.1:18091/"); err == nil {
			r.Body.Close()
			break
		}
	}
	if err != nil {
		h.Errorf("%s: the port: %v", what, err)
	}
	h.note("%s: the port answers; the clock is %s off", what, h.off())
	time.Sleep(15 * time.Second)
	off := h.off()
	h.note("%s: 15 s later the clock is %s off", what, off)
	if off.Abs() > 3*time.Second {
		h.Errorf("%s: its clock is %s off", what, off)
	}
	if out, err := h.docker(time.Minute, "run", "--rm", hardAlpine, "wget", "-T", "20", "-qO", "/dev/null", "https://dl-cdn.alpinelinux.org/"); err != nil {
		h.Errorf("%s: the network: %v %s", what, err, out)
	}
}

func TestHardSleep(t *testing.T) {
	h := newHard(t, DockerVersion, engineFile)
	out, _ := exec.Command("powercfg", "/a").CombinedOutput()
	t.Logf("%s", out)
	_ = exec.Command("net", "stop", "w32time").Run() // it would put the clock back meanwhile
	h.ok("run", "-d", "--name", "clock", "-p", "18091:80", "mirror.gcr.io/library/nginx:alpine")
	h.ok("run", "--rm", hardAlpine, "true")
	h.ok("exec", "-d", "clock", "sh", "-c", "while :; do date +%s >>/t; sleep 1; done")
	started := h.ok("inspect", "-f", "{{.State.StartedAt}}", "clock")
	h.note("the clock is %s off", h.off())
	freeze, thaw := machine(t)
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	defer thaw()

	must(freeze())
	time.Sleep(20 * time.Second)
	must(thaw())
	h.awake("20 s", started)

	// A computer that sleeps: Windows' half stands still too.
	sleep := func(what string, d, ahead time.Duration) {
		t.Helper()
		// A program that follows the engine all the time, as Rıhtım's window does.
		follow := exec.Command("docker", "-H", Host, "events")
		must(follow.Start())
		on := halt(t)
		must(freeze())
		time.Sleep(d)
		if ahead > 0 {
			must(clockBy(ahead))
			defer clockBy(-ahead)
		}
		must(thaw())
		on()
		h.awake(what, started)
		_ = follow.Process.Kill()
		_ = follow.Wait()
	}
	sleep("3 min of sleep", 3*time.Minute, 0)
	sleep("8 h of sleep", 40*time.Second, 8*time.Hour)

	// WSL alone does not answer for a while; Windows goes on, and somebody asks for the engine.
	must(freeze())
	at := time.Now()
	var both sync.WaitGroup
	both.Go(func() {
		out, err := h.docker(5*time.Minute, "ps", "-q")
		t.Logf("a docker command given while WSL does not answer: %s after %s: %v", out, time.Since(at).Round(time.Second), err)
	})
	for time.Since(at) < 150*time.Second {
		time.Sleep(15 * time.Second)
		st := Now(context.Background())
		t.Logf("%s: %s %+v", time.Since(at).Round(time.Second), st.State, st.Problem)
	}
	must(thaw())
	both.Wait()
	h.awake("WSL did not answer for 150 s", started)

	// docker run and exec end their input at once; what is printed comes much later.
	at = time.Now()
	if out, err := h.docker(8*time.Minute, "exec", "clock", "sh", "-c", "sleep 330; echo after-330-s"); err != nil || out != "after-330-s" {
		t.Errorf("a command that takes 330 s, after %s: %q %v", time.Since(at).Round(time.Second), out, err)
	}

	// It stands still for good: the helper gives it up and begins anew.
	must(freeze())
	at = time.Now()
	for end := at.Add(12 * time.Minute); time.Now().Before(end); time.Sleep(time.Second) {
		if st := Now(context.Background()); st.State == agent.Running && time.Since(st.Since) < time.Since(at) {
			break
		}
	}
	h.note("WSL stood still for good: %s later %+v", time.Since(at).Round(time.Second), Now(context.Background()))
	h.ok("start", "clock")
	started = h.ok("inspect", "-f", "{{.State.StartedAt}}", "clock")
	thaw() // the machine is another one now
	freeze, thaw = machine(t)
	h.awake("begun anew", started)

	// It does not come back by itself: Stop and Start are what a person has.
	must(freeze())
	time.Sleep(5 * time.Second)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	at = time.Now()
	err := Stop(ctx)
	h.note("Stop, while WSL does not answer: %s, %v; %+v", time.Since(at).Round(time.Second), err, Now(ctx))
	at = time.Now()
	err = Start(ctx, "t1")
	h.note("Start, while WSL does not answer: %s, %v; %+v", time.Since(at).Round(time.Second), err, Now(ctx))
	if err != nil {
		t.Error("the engine does not come back while WSL does not answer")
		t.Log("thawed: ", thaw())
		h.eventually("it runs again", 3*time.Minute, func() bool { return Now(t.Context()).State == agent.Running })
	}
}

func TestHardVpn(t *testing.T) {
	guard := filepath.Join(os.Getenv("ProgramFiles"), "WireGuard", "wireguard.exe")
	if _, err := os.Stat(guard); err != nil {
		t.Skip("no WireGuard here")
	}
	f := newFarEnd(t)
	ca := filepath.Join(t.TempDir(), "far.crt")
	if err := os.WriteFile(ca, f.pem(), 0o644); err != nil {
		t.Fatal(err)
	}
	power(t, "certutil -addstore Root '"+ca+"'")
	t.Cleanup(func() { _ = exec.Command("certutil", "-delstore", "Root", "Rihtim Test Far End").Run() })
	h := newHard(t, DockerVersion, engineFile)
	ctx := t.Context()
	state := func() NetworkState { s, _ := Network(ctx); return s }
	until := func(what string, is func(NetworkState) bool) {
		t.Helper()
		at := time.Now()
		for ; time.Since(at) < time.Minute; time.Sleep(200 * time.Millisecond) {
			if is(state()) {
				h.note("%s after %s", what, time.Since(at).Round(100*time.Millisecond))
				return
			}
		}
		t.Errorf("not: %s: %+v", what, state())
	}
	here := ""
	if c, err := net.Dial("udp4", "1.1.1.1:53"); err == nil {
		here = c.LocalAddr().(*net.UDPAddr).IP.String()
		c.Close()
	}
	conf := filepath.Join(t.TempDir(), "rihtimfar.conf")
	down := func() {
		if out, err := exec.Command(guard, "/uninstalltunnelservice", "rihtimfar").CombinedOutput(); err != nil {
			t.Logf("%v %s", err, out)
		}
	}
	up := func(dns, allowed string) {
		t.Helper()
		if err := os.WriteFile(conf, []byte(f.conf(here, dns, allowed)), 0o644); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command(guard, "/installtunnelservice", conf).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	defer down()
	win := func(url string) string {
		out, err := exec.Command("curl.exe", "-sS", "-m", "10", "--ssl-no-revoke", "-o", "-", url).CombinedOutput()
		return fmt.Sprintf("%.200s %v", out, err)
	}
	// tunnel waits until Windows itself reaches the company: without that there is nothing to be told of
	// the engine.
	tunnel := func() bool {
		at := time.Now()
		for time.Since(at) < 30*time.Second {
			if strings.Contains(win("http://"+farHost+"/"), "from-the-company") {
				h.note("Windows itself reaches the company after %s", time.Since(at).Round(100*time.Millisecond))
				return true
			}
		}
		out, _ := exec.Command(filepath.Join(filepath.Dir(guard), "wg.exe"), "show").CombinedOutput()
		t.Logf("Windows itself does not reach the company:\n%s\n%s\n%s", out, f.inside.lately(40),
			power(t, "Get-NetRoute -AddressFamily IPv4 | Format-Table DestinationPrefix,NextHop,InterfaceAlias,RouteMetric | Out-String -Width 200; Get-NetUDPEndpoint | Where-Object LocalPort -eq "+fmt.Sprint(f.port)+" | Out-String"))
		return false
	}
	try := func(what, want string, args ...string) {
		t.Helper()
		at := time.Now()
		out, err := h.docker(2*time.Minute, args...)
		took := time.Since(at).Round(100 * time.Millisecond)
		if err != nil || !strings.Contains(out, want) {
			t.Errorf("FAILED %s after %s: %v %.500s", what, took, err, out)
			return
		}
		t.Logf("ok %s: %s", what, took)
	}
	wget := func(url string) []string { return []string{"exec", "clock", "wget", "-T", "15", "-qO-", url} }
	h.ok("run", "-d", "--name", "clock", "-p", "18091:80", "mirror.gcr.io/library/nginx:alpine")
	h.ok("pull", "-q", hardAlpine)
	// What a service that needs the company sees all the while: one line a second.
	h.ok("exec", "-d", "clock", "sh", "-c", "while :; do echo $(date +%T) $(wget -T 3 -qO- http://git."+farZone+"/ 2>&1 | head -c 60) >>/seen; sleep 1; done")
	since := func(what string) { // its lines, those alike as one
		out, _ := h.docker(time.Minute, "exec", "clock", "sh", "-c", `awk '{t=$1;$1="";if($0!=l){print t $0;l=$0}}' /seen; tail -n 1 /seen; >/seen`)
		t.Logf("%s, what a container saw:\n%s", what, out)
	}
	ide, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ide.Close()
	go http.Serve(ide, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("from-the-ide")) }))
	all := func(public string) {
		t.Helper()
		t.Log("Windows itself: ", win("https://git."+farZone+"/"))
		try("a name of the company's", "from-the-company", wget("http://git."+farZone+"/")...)
		try("an address of the company's", "from-the-company", wget("http://"+farHost+"/")...)
		try("50 MB of it", "", "exec", "clock", "wget", "-T", "15", "-qO", "/dev/null", "http://git."+farZone+"/big")
		_, _ = h.docker(time.Minute, "rmi", "git."+farZone+"/team/app:1")
		try("the company's registry", "", "pull", "-q", "git."+farZone+"/team/app:1")
		try("the world", public, wget("http://dl-cdn.alpinelinux.org/")...)
		try("Windows' own program", "from-the-ide", wget("http://"+strings.Replace(ide.Addr().String(), "127.0.0.1", "host.docker.internal", 1)+"/")...)
		if out := win("http://127.0.0.1:18091/"); !strings.Contains(out, "nginx") {
			t.Error("a container's port: ", out)
		}
	}

	// The company's networks go by the VPN, the rest does not; its names are asked of its name server.
	power(t, "Add-DnsClientNrptRule -Namespace '."+farZone+"' -NameServers "+farDNS)
	t.Cleanup(func() {
		_ = exec.Command("powershell", "-NoProfile", "-Command", "Get-DnsClientNrptRule | Remove-DnsClientNrptRule -Force").Run()
	})
	up("", "10.77.0.0/16")
	until("the VPN is seen", func(s NetworkState) bool { return s.Why == forVPN && s.ByWindows })
	all("")
	since("a VPN for the company's networks")
	k, err := CheckNetwork(ctx, "git."+farZone)
	t.Logf("the check: %+v %v", k, err)
	if k.Code != "" {
		t.Error("the check says ", k.Code)
	}

	// The line is gone for 40 s: no answer, the adapter stays.
	back := f.away()
	time.Sleep(40 * time.Second)
	try("the world, while the company is away", "", wget("http://dl-cdn.alpinelinux.org/")...)
	back()
	h.eventually("the company is back", 90*time.Second, func() bool {
		out, _ := h.docker(time.Minute, wget("http://git."+farZone+"/")...)
		return strings.Contains(out, "from-the-company")
	})
	since("its line gone for 40 s")

	// The engine starts while the VPN is on.
	if err := Stop(ctx); err != nil {
		t.Error(err)
	}
	if err := Start(ctx, "t1"); err != nil {
		t.Error(err)
	}
	until("by Windows from the start", func(s NetworkState) bool { return s.Why == forVPN && s.ByWindows })
	h.ok("start", "clock")
	all("")

	// Off and on again, as at the end of a day.
	h.ok("exec", "-d", "clock", "sh", "-c", "while :; do echo $(date +%T) $(wget -T 3 -qO- http://git."+farZone+"/ 2>&1 | head -c 60) >>/seen; sleep 1; done")
	down()
	until("its own way again", func(s NetworkState) bool { return !s.ByWindows })
	try("the world, without the VPN", "", wget("http://dl-cdn.alpinelinux.org/")...)
	up("", "10.77.0.0/16, 172.17.4.0/24")
	until("the VPN is seen again", func(s NetworkState) bool { return s.Why == forVPN && s.ByWindows })
	try("a name of the company's", "from-the-company", wget("http://git."+farZone+"/")...)
	since("off and on")
	// As with every Docker: the check names it, and the window how to give Docker other addresses.
	out, err := h.docker(time.Minute, wget("http://172.17.4.9/")...)
	k, _ = CheckNetwork(ctx, "git."+farZone)
	t.Logf("an address of the company's that Docker's own network has too: %s %v; %v", out, err, k.Overlaps)
	if !slices.Contains(k.Overlaps, "172.17.0.0/16 = 172.17.4.0/24") {
		t.Errorf("the check does not tell of the same addresses: %+v", k)
	}
	down()
	until("its own way again", func(s NetworkState) bool { return !s.ByWindows })

	// Everything goes by the VPN, and Windows lets nothing out beside it. GitHub does not reach this
	// machine meanwhile, so not for long.
	f.mu.Lock()
	f.everything = true
	f.mu.Unlock()
	watch := time.AfterFunc(5*time.Minute, down)
	defer watch.Stop()
	up(farDNS, "0.0.0.0/0")
	for again := 0; !tunnel(); again++ {
		if again == 2 {
			t.Fatal("the test's own tunnel does not come up")
		}
		down()
		time.Sleep(3 * time.Second)
		up(farDNS, "0.0.0.0/0")
	}
	until("the VPN that takes everything is seen", func(s NetworkState) bool { return s.Why == forVPN && s.ByWindows })
	all("from-the-company")
	try("a site with the company's certificate", "", "pull", "-q", "registry.anywhere.example/team/app:2")
	if err := SetWay(ctx, WayDirect); err != nil {
		t.Error(err)
	}
	until("its own way, as chosen", func(s NetworkState) bool { return !s.ByWindows })
	out, err = h.docker(time.Minute, wget("http://"+farHost+"/")...)
	t.Logf("the engine's own way beside this VPN: %s %v", out, err)
	_ = SetWay(ctx, WayAuto)
	down()
	until("its own way again", func(s NetworkState) bool { return !s.ByWindows })
	try("the world, after it", "", "pull", "-q", "mirror.gcr.io/library/busybox:1.36.1")
	for _, e := range History(50) {
		t.Logf("event %s %s %+v", e.At.Format(time.TimeOnly), e.Kind, e.Problem)
	}
}
