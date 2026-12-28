package agent

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"gvisor.dev/gvisor/pkg/tcpip/link/fdbased"
	"gvisor.dev/gvisor/pkg/tcpip/link/tun"

	"github.com/chtcngz/rihtim/internal/ownengine/channel"
)

const (
	hostDevice = "rihtim0"    // where channel.HostIP is
	hostSide   = channel.Gate // this side of it
	hostMTU    = 1500
	// The mark and the routing table of what the containers send by way of Windows.
	wayMark  = "0x524"
	wayTable = "524"
	resolv   = "/etc/resolv.conf"
	wslNames = "/mnt/wsl/resolv.conf" // what WSL would have it be
)

func ip(args ...string) error {
	if out, err := exec.Command("ip", args...).CombinedOutput(); err != nil {
		return fmt.Errorf("ip %s: %w %s", strings.Join(args, " "), err, out)
	}
	return nil
}

func iptables(args ...string) error {
	if out, err := exec.Command("iptables", append([]string{"-w", "10", "-t", "mangle"}, args...)...).CombinedOutput(); err != nil {
		return fmt.Errorf("iptables %s: %w %s", strings.Join(args, " "), err, out)
	}
	return nil
}

// openGate brings the network shared with Windows to life: a device of this distribution with
// answerFor behind it, and on this side a web proxy for dockerd and a name server.
func (s *Server) openGate() error {
	fd, err := tun.Open(hostDevice)
	if err != nil {
		return err
	}
	// The device's own address is what the containers' connections come from (dockerd masquerades them).
	if err := errors.Join(
		ip("link", "set", hostDevice, "mtu", strconv.Itoa(hostMTU), "up"),
		ip("addr", "replace", hostSide+"/32", "dev", hostDevice),
		ip("route", "replace", channel.HostIP+"/32", "dev", hostDevice, "src", hostSide),
	); err != nil {
		return err
	}
	link, err := fdbased.New(&fdbased.Options{FDs: []int{fd}, MTU: hostMTU})
	if err != nil {
		return err
	}
	if _, err = answerFor(link, windows{host: s.Host, dial: func(ctx context.Context, k channel.Kind, to string) (net.Conn, error) {
		return s.session().DialTo(ctx, k, to)
	}}); err != nil {
		return err
	}
	if err := prepareWay(); err != nil { // everything but the containers' own traffic does without
		log.Print("the containers' traffic cannot go by way of Windows: ", err)
	} else {
		s.route = setRoute
	}

	web, err := net.Listen("tcp", net.JoinHostPort(channel.Gate, strconv.Itoa(channel.WebPort)))
	if err != nil {
		return err
	}
	go s.serveWeb(web)
	s.gate = true

	u, err := net.ListenPacket("udp", channel.Gate+":53")
	if err != nil {
		return err
	}
	t, err := net.Listen("tcp", channel.Gate+":53")
	if err != nil {
		u.Close()
		return err
	}
	text, err := os.ReadFile(wslNames)
	if err != nil {
		text, _ = os.ReadFile(resolv)
	}
	s.names, text = ownNames(text)
	go s.serveNames(u, t)
	// WSL makes it a link to a file all distributions share, and does so again at every start.
	_ = os.Remove(resolv)
	return os.WriteFile(resolv, text, 0o644)
}

// ownNames puts the gate in the place of a resolv.conf's name servers; it gives the first of them.
func ownNames(text []byte) (was string, now []byte) {
	now = []byte("# Rıhtım's Docker engine: names are looked up by Windows\nnameserver " + channel.Gate + "\n")
	for _, l := range strings.Split(string(text), "\n") {
		f := strings.Fields(l)
		if len(f) < 2 {
			continue
		}
		switch f[0] {
		case "nameserver":
			if was == "" && f[1] != channel.Gate {
				was = f[1]
			}
		case "search", "options", "domain":
			now = append(now, l+"\n"...)
		}
	}
	return was, now
}

const wayChain = "RIHTIM-WAY"

// prepareWay has marked packets leave by the device. All distributions of WSL share one network: only
// what comes from a bridge (a container's) is ever marked, and only while setRoute says so.
func prepareWay() error {
	// Answers come from addresses that lie elsewhere.
	if err := os.WriteFile("/proc/sys/net/ipv4/conf/"+hostDevice+"/rp_filter", []byte("2"), 0o644); err != nil {
		return err
	}
	if err := ip("route", "replace", "default", "dev", hostDevice, "src", hostSide, "table", wayTable); err != nil {
		return err
	}
	for _, r := range [][]string{
		// Everything nearer than "the rest of the world" stays where it is: other containers, the VM.
		{"pref", "523", "fwmark", wayMark, "lookup", "main", "suppress_prefixlength", "0"},
		{"pref", "524", "fwmark", wayMark, "lookup", wayTable},
	} {
		_ = ip(append([]string{"rule", "del"}, r...)...)
		if err := ip(append([]string{"rule", "add"}, r...)...); err != nil {
			return err
		}
	}
	if iptables("-n", "-L", wayChain) != nil {
		if err := iptables("-N", wayChain); err != nil {
			return err
		}
	}
	if iptables("-C", "PREROUTING", "-j", wayChain) != nil {
		if err := iptables("-A", "PREROUTING", "-j", wayChain); err != nil {
			return err
		}
	}
	return setRoute(false)
}

// setRoute has the containers' new connections go by way of Windows, or not. Those that do already go
// on doing so: they would hang on any other way.
func setRoute(byWindows bool) error {
	if err := iptables("-F", wayChain); err != nil {
		return err
	}
	rules := [][]string{}
	for _, dev := range []string{"lo", "eth+", "loopback+", hostDevice} { // not from a container
		rules = append(rules, []string{"-i", dev, "-j", "RETURN"})
	}
	rules = append(rules, []string{"-m", "addrtype", "--dst-type", "LOCAL", "-j", "RETURN"})
	if byWindows {
		for _, p := range []string{"tcp", "udp"} {
			rules = append(rules, []string{"-p", p, "-m", "conntrack", "--ctdir", "ORIGINAL", "-j", "CONNMARK", "--set-mark", wayMark})
		}
	}
	rules = append(rules, []string{"-m", "conntrack", "--ctdir", "ORIGINAL", "-m", "connmark", "--mark", wayMark, "-j", "MARK", "--set-mark", wayMark})
	for _, r := range rules {
		if err := iptables(append([]string{"-A", wayChain}, r...)...); err != nil {
			return err
		}
	}
	return nil
}

// byWindows runs a command of the setup whose web requests are sent by the program at the other end of
// this one's input and output.
func byWindows(args []string) error {
	sess, err := channel.Server(stdio{})
	if err != nil {
		return err
	}
	// The session ends with this program: to close it would wait for the other side's input to end.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer l.Close()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				to, err := sess.Dial(channel.Web, 0)
				if err != nil {
					c.Close()
					return
				}
				channel.Join(c, to)
			}()
		}
	}()
	cmd := exec.Command(args[0], args[1:]...)
	at := "http://" + l.Addr().String()
	cmd.Env = append(os.Environ(), "http_proxy="+at, "https_proxy="+at, "HTTP_PROXY="+at, "HTTPS_PROXY="+at)
	if _, err := os.Stat(everyRoot); err == nil {
		cmd.Env = append(cmd.Env, "SSL_CERT_FILE="+everyRoot, "SSL_CA_CERT_FILE="+everyRoot)
	}
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr // the output is the channel's
	if err := cmd.Run(); err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, channel.Ended)
	return nil
}
