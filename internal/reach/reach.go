// Package reach is the way to a port that a container keeps to itself: the helper (cmd/relay)
// shares the container's network and carries one connection over its own input and output, so
// nothing is published on the computer.
package reach

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The helper's first line, before the ports that are listened on.
const Hello = "listening"

// Serve is the helper: it tells the ports listened on in its network, reads the one to connect to,
// answers "ok", and passes everything on until either side ends.
func Serve(in io.Reader, out io.Writer) error {
	if _, err := fmt.Fprintln(out, strings.TrimSpace(Hello+" "+join(listening()))); err != nil {
		return err
	}
	r := bufio.NewReader(in)
	line, err := r.ReadString('\n')
	if errors.Is(err, io.EOF) && line == "" {
		return nil // nobody needed it
	}
	if err != nil {
		return err
	}
	port, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil || port < 1 || port > 65535 {
		return fmt.Errorf("not a port: %q", line)
	}
	c, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), 5*time.Second)
	if err != nil {
		// A server may listen on IPv6's localhost alone.
		if c, err = net.DialTimeout("tcp", net.JoinHostPort("::1", strconv.Itoa(port)), 5*time.Second); err != nil {
			fmt.Fprintln(out, "refused")
			return nil
		}
	}
	defer c.Close()
	if _, err := fmt.Fprintln(out, "ok"); err != nil {
		return err
	}
	// The end of the input is the end of whoever asked: a server that keeps its connection open
	// must not keep the helper.
	go func() {
		_, _ = io.Copy(c, r)
		c.Close()
	}()
	_, _ = io.Copy(out, c)
	return nil
}

func join(ports []int) string {
	s := make([]string, len(ports))
	for i, p := range ports {
		s[i] = strconv.Itoa(p)
	}
	return strings.Join(s, " ")
}

func listening() []int {
	var out []int
	for _, name := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		if data, err := os.ReadFile(name); err == nil {
			out = append(out, Ports(string(data))...)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// dockerDNS is 127.0.0.11, where Docker answers a container's name lookups, as the table writes it.
const dockerDNS = "0B00007F"

// Ports reads the listening ports of a /proc/net/tcp table, Docker's own left out.
func Ports(table string) []int {
	var out []int
	for _, line := range strings.Split(table, "\n") {
		f := strings.Fields(line)
		if len(f) < 4 || f[3] != "0A" || strings.HasPrefix(f[1], dockerDNS) { // LISTEN
			continue
		}
		if p, err := strconv.ParseUint(f[1][strings.LastIndex(f[1], ":")+1:], 16, 16); err == nil && p > 0 {
			out = append(out, int(p))
		}
	}
	return out
}
