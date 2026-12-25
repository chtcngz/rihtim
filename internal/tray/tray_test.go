package tray

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"os"
	"strings"
	"testing"

	"github.com/chtcngz/rihtim/internal/stack"
)

func TestPausedService(t *testing.T) {
	v := Make(Input{Workspace: "demo", Read: true, Services: []stack.ServiceStatus{svc("worker", stack.WherePaused, true, "paused")}})
	if v.Stack != "demo: 0 of 1 up, 1 paused" || v.CanStart || !v.CanStop || v.Level == Warn {
		t.Fatalf("paused service: %+v", v)
	}
}

func svc(name, where string, enabled bool, state string) stack.ServiceStatus {
	s := stack.ServiceStatus{Name: name, Where: where, Enabled: enabled}
	if state != "" {
		s.Container = &stack.Container{State: state}
	}
	return s
}

func TestSummarizeCountsAsTheSidebar(t *testing.T) {
	sum := Summarize([]stack.ServiceStatus{
		svc("traefik", stack.WhereDocker, true, "running"),
		svc("api", stack.WhereHost, true, ""),
		svc("init", stack.WhereDone, true, "exited"),
		svc("db", stack.WhereDown, true, "exited"),
		svc("web", stack.WherePinned, true, ""),
		svc("tools", stack.WhereOff, false, ""),
	})
	if sum.On != 5 || sum.Up != 3 || sum.Failed != 1 || !sum.AnyRunning || sum.AllUp {
		t.Fatalf("summary %+v", sum)
	}
	if !Summarize([]stack.ServiceStatus{svc("a", stack.WhereDocker, true, "running"), svc("b", stack.WherePinned, true, "")}).AllUp {
		t.Fatal("a service waiting for the developer's process leaves nothing to start")
	}
	if Summarize(nil).AllUp {
		t.Fatal("no service read: not all up")
	}
}

// A project started without rihtim runs with no gateway and no switch: nothing is to be started.
func TestIdleGatewayIsNotMissing(t *testing.T) {
	gw := svc("traefik", stack.WhereMissing, true, "")
	gw.Idle = true
	v := Make(Input{Workspace: "shop", Read: true, Services: []stack.ServiceStatus{svc("web", stack.WhereDocker, true, "running"), gw}})
	if v.CanStart || !v.CanStop || v.Stack != "shop: 1 of 1 up" {
		t.Fatalf("view %+v", v)
	}
	v = Make(Input{Workspace: "shop", Read: true, Services: []stack.ServiceStatus{svc("web", stack.WhereDocker, true, "running"), svc("db", stack.WhereStopped, true, "exited"), gw}})
	if !v.CanStart {
		t.Fatalf("a stopped service is there to start: %+v", v)
	}
}

func TestMakeWorkspace(t *testing.T) {
	v := Make(Input{
		Workspace: "shop", Read: true, Containers: 4,
		Services: []stack.ServiceStatus{
			svc("api", stack.WhereDocker, true, "running"),
			svc("db", stack.WhereDown, true, "exited"),
			svc("worker", stack.WhereDown, true, "exited"),
		},
	})
	if v.Level != Warn || v.Stack != "shop: 1 of 3 up, 2 stopped on their own" || !v.CanStart || !v.CanStop {
		t.Fatalf("view %+v", v)
	}
	if v.Docker != "Docker: 4 containers run" || v.Tooltip != "Rıhtım · shop: 1 of 3 up, 2 stopped on their own" {
		t.Fatalf("lines %q / %q", v.Docker, v.Tooltip)
	}

	all := Make(Input{Workspace: "shop", Read: true, Services: []stack.ServiceStatus{svc("api", stack.WhereDocker, true, "running")}})
	if all.Level != Running || all.CanStart || !all.CanStop || all.Stack != "shop: 1 of 1 up" {
		t.Fatalf("all up %+v", all)
	}
}

func TestMakeBusyStack(t *testing.T) {
	v := Make(Input{
		Workspace: "shop", Read: true, Busy: "Start the stack",
		Services: []stack.ServiceStatus{svc("db", stack.WhereDown, true, "exited")},
	})
	// What a start has not reached yet is starting, not failed.
	if v.Level == Warn || v.CanStart || v.CanStop || v.Stack != "shop: Start the stack…" {
		t.Fatalf("busy %+v", v)
	}
	// A start can be ended before anything runs; a stop under way cannot be stopped.
	v = Make(Input{Workspace: "shop", Read: true, Busy: "Start the stack", Starting: true})
	if v.CanStart || !v.CanStop {
		t.Fatalf("starting %+v", v)
	}
}

func TestMakeDockerDown(t *testing.T) {
	v := Make(Input{DockerError: "cannot connect", Workspace: "shop", Read: true,
		Services: []stack.ServiceStatus{svc("db", stack.WhereDocker, true, "running")}})
	if v.Level != Bad || v.CanStart || v.CanStop || v.Docker != "Docker is not answering" || v.Tooltip != "Rıhtım · Docker is not answering" {
		t.Fatalf("docker down %+v", v)
	}
	// The services as last read do not say how things are now.
	if v.Stack != "shop: waiting for Docker" {
		t.Fatalf("stack line %q", v.Stack)
	}
}

func TestMakeNoWorkspace(t *testing.T) {
	v := Make(Input{Context: "Prod VM", Containers: 1})
	if v.Stack != "No workspace is open" || v.Docker != "Docker (Prod VM): 1 container runs" || v.Level != Running || v.CanStart || v.CanStop {
		t.Fatalf("no workspace %+v", v)
	}
	if idle := Make(Input{}); idle.Level != Idle || idle.Docker != "Docker: no container runs" {
		t.Fatalf("idle %+v", idle)
	}
}

func TestTooltipFitsWindows(t *testing.T) {
	v := Make(Input{Workspace: strings.Repeat("ş", 300), Read: true})
	if n := len([]rune(v.Tooltip)); n > 127 {
		t.Fatalf("tooltip of %d characters", n)
	}
}

func appIcon(t *testing.T) image.Image {
	t.Helper()
	data, err := os.ReadFile("../../cmd/rihtim-desktop/winres/icon-tray.png")
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	return img
}

func TestRecolorPaintsOnlyTheAnchor(t *testing.T) {
	src := appIcon(t)
	idle := Recolor(src, Idle)
	run := Recolor(src, Running)
	// The anchor's shank.
	if got := run.NRGBAAt(128, 160); got != levelColors[Running] {
		t.Fatalf("the anchor's shank is %v", got)
	}
	if got := src.At(128, 160); color.NRGBAModel.Convert(got) != anchorColor {
		t.Fatalf("the file's anchor is not the blue that is painted over: %v", got)
	}
	if got := idle.NRGBAAt(128, 160); got != levelColors[Idle] {
		t.Fatalf("the idle anchor's shank is %v", got)
	}
	// The square around it, top and bottom of its gradient, and the transparent corner.
	for _, p := range []image.Point{{128, 20}, {30, 30}, {0, 0}, {60, 200}, {230, 230}} {
		if run.NRGBAAt(p.X, p.Y) != idle.NRGBAAt(p.X, p.Y) {
			t.Fatalf("%v changed: %v → %v", p, idle.NRGBAAt(p.X, p.Y), run.NRGBAAt(p.X, p.Y))
		}
	}
}

func TestScaleAveragesByArea(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			if x < 2 {
				src.SetNRGBA(x, y, color.NRGBA{200, 100, 0, 255})
			}
		}
	}
	out := Scale(src, 2)
	if got := out.NRGBAAt(0, 0); got != (color.NRGBA{200, 100, 0, 255}) {
		t.Fatalf("opaque half: %v", got)
	}
	if got := out.NRGBAAt(1, 1); got.A != 0 {
		t.Fatalf("transparent half: %v", got)
	}
	mixed := Scale(src, 1).NRGBAAt(0, 0)
	// A transparent pixel lends no color: half as opaque, the same color.
	if mixed != (color.NRGBA{200, 100, 0, 128}) {
		t.Fatalf("mixed: %v", mixed)
	}
}

func TestICO(t *testing.T) {
	sizes := []int{16, 32, 48}
	ico := ICO(appIcon(t), Bad, sizes...)
	le := binary.LittleEndian
	if le.Uint16(ico[0:]) != 0 || le.Uint16(ico[2:]) != 1 || int(le.Uint16(ico[4:])) != len(sizes) {
		t.Fatalf("header % x", ico[:6])
	}
	for i, size := range sizes {
		e := ico[6+16*i:]
		n, off := int(le.Uint32(e[8:])), int(le.Uint32(e[12:]))
		if int(e[0]) != size || int(e[1]) != size || le.Uint16(e[6:]) != 32 || off+n > len(ico) {
			t.Fatalf("entry %d: % x", i, e[:16])
		}
		img := ico[off : off+n]
		if le.Uint32(img[0:]) != 40 || int(le.Uint32(img[4:])) != size || int(le.Uint32(img[8:])) != 2*size {
			t.Fatalf("bitmap %d: % x", size, img[:16])
		}
		if want := 40 + size*size*4 + (size+31)/32*4*size; n != want {
			t.Fatalf("bitmap %d: %d bytes, want %d", size, n, want)
		}
		// The corner is outside the rounded square: transparent, its mask bit set. The bottom row
		// comes first.
		if img[40+3] != 0 || img[40+size*size*4]&0x80 == 0 {
			t.Fatalf("bitmap %d: the corner is not transparent", size)
		}
	}
}

func TestPNG(t *testing.T) {
	data, err := PNG(appIcon(t), Running, 64)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil || img.Bounds().Dx() != 64 {
		t.Fatalf("png: %v %v", err, img.Bounds())
	}
}
