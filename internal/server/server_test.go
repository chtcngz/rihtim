package server

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

func home(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	t.Setenv("SSH_AUTH_SOCK", "")
	return dir
}

// passwordServer takes one password, and counts how often one was sent to it.
func passwordServer(t *testing.T, password string) (Login, *[]string) {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	var sent []string
	cfg := &ssh.ServerConfig{PasswordCallback: func(_ ssh.ConnMetadata, p []byte) (*ssh.Permissions, error) {
		sent = append(sent, string(p))
		if string(p) != password {
			return nil, errors.New("no")
		}
		return nil, nil
	}}
	cfg.AddHostKey(signer)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			_, chans, reqs, err := ssh.NewServerConn(c, cfg) // one at a time, so sent is not raced for
			if err != nil {
				c.Close()
				continue
			}
			go ssh.DiscardRequests(reqs)
			go func() {
				for ch := range chans {
					_ = ch.Reject(ssh.Prohibited, "")
				}
			}()
		}
	}()
	return Login{Host: "127.0.0.1", Port: l.Addr().(*net.TCPAddr).Port, User: "dana", Password: password}, &sent
}

func why(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Why
	}
	return fmt.Sprint(err)
}

func TestPasswordWaitsForTheServerToBeTrusted(t *testing.T) {
	dir := home(t)
	l, sent := passwordServer(t, "gizli")
	_, err := Dial(context.Background(), l)
	var e *Error
	if !errors.As(err, &e) || e.Why != NewHost || !strings.HasPrefix(e.Fingerprint, "SHA256:") {
		t.Fatalf("a new server: %v", err)
	}
	if len(*sent) != 0 {
		t.Fatal("the password went to a server nobody had said yes to")
	}
	l.Trust = "SHA256:another"
	if _, err := Dial(context.Background(), l); why(err) != NewHost || len(*sent) != 0 {
		t.Fatalf("another fingerprint: %v, sent %d", err, len(*sent))
	}

	// known_hosts without an end of its last line keeps that line.
	if err := os.WriteFile(filepath.Join(dir, ".ssh", "known_hosts"), []byte("# mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	l.Trust = e.Fingerprint
	c, err := Dial(context.Background(), l)
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	if c.Key {
		t.Error("that was the password, not a key")
	}
	if data, _ := os.ReadFile(filepath.Join(dir, ".ssh", "known_hosts")); !strings.HasPrefix(string(data), "# mine\n[127.0.0.1]:") {
		t.Errorf("known_hosts: %q", data)
	}

	l.Trust = ""
	l.Password = "yanlis"
	if _, err := Dial(context.Background(), l); why(err) != Refused {
		t.Errorf("a wrong password: %v", err)
	}
	other, _ := passwordServer(t, "gizli")
	text, _ := os.ReadFile(filepath.Join(dir, ".ssh", "known_hosts"))
	swapped := strings.ReplaceAll(string(text), fmt.Sprint(l.Port), fmt.Sprint(other.Port))
	if err := os.WriteFile(filepath.Join(dir, ".ssh", "known_hosts"), []byte(swapped), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Dial(context.Background(), other); why(err) != ChangedHost {
		t.Errorf("another server at a known address: %v", err)
	}
	// Set up anew, says the person: the old key goes, the other lines stay.
	_, err = Dial(context.Background(), other)
	errors.As(err, &e)
	other.Trust = e.Fingerprint
	if c, err = Dial(context.Background(), other); err != nil {
		t.Fatal(err)
	}
	c.Close()
	now, _ := os.ReadFile(filepath.Join(dir, ".ssh", "known_hosts"))
	was, _ := os.ReadFile(filepath.Join(dir, ".ssh", "known_hosts.old"))
	if string(was) != swapped || strings.Count(string(now), "\n") != strings.Count(swapped, "\n") || !strings.HasPrefix(string(now), "# mine\n") || string(now) == swapped {
		t.Errorf("known_hosts: %q, before %q", now, was)
	}
}

func TestDialSaysWhatIsWrongWithTheAddress(t *testing.T) {
	home(t)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			fmt.Fprint(c, "HTTP/1.1 400 Bad Request\r\n\r\n")
			c.Close()
		}
	}()
	at := Login{Host: "127.0.0.1", Port: port, User: "dana", Password: "x"}
	if _, err := Dial(context.Background(), at); why(err) != NotSSH {
		t.Errorf("a web server: %v", err)
	}
	l.Close()
	if _, err := Dial(context.Background(), at); why(err) != Closed {
		t.Errorf("nobody there: %v", err)
	}
	at.Host = "no-such-server.invalid"
	if _, err := net.LookupHost(at.Host); err == nil {
		t.Skip("this network answers for names nobody has")
	}
	if _, err := Dial(context.Background(), at); why(err) != NoName {
		t.Errorf("a name nobody knows: %v", err)
	}
}

// A new server with several keys shows the one ssh shows too.
func TestTheFingerprintIsTheOneSSHShows(t *testing.T) {
	home(t)
	_, ed, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ec, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &ssh.ServerConfig{NoClientAuth: true}
	want := ""
	for _, key := range []any{ec, ed} {
		s, err := ssh.NewSignerFromKey(key)
		if err != nil {
			t.Fatal(err)
		}
		cfg.AddHostKey(s)
		want = ssh.FingerprintSHA256(s.PublicKey())
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		_, _, _, _ = ssh.NewServerConn(c, cfg)
	}()
	_, err = Dial(context.Background(), Login{Host: "127.0.0.1", Port: l.Addr().(*net.TCPAddr).Port, User: "dana", Password: "x"})
	var e *Error
	if !errors.As(err, &e) || e.Why != NewHost || e.Fingerprint != want {
		t.Errorf("%v, want %s", err, want)
	}
}

func TestAddress(t *testing.T) {
	for want, l := range map[string]Login{
		"ssh://dana@10.0.0.5:22":      {Host: " 10.0.0.5 ", User: "dana "},
		"ssh://dana@[fe80::1]:2222":   {Host: "[fe80::1]", Port: 2222, User: "dana"},
		"ssh://dana@sunucu.local:22":  {Host: "sunucu.local", User: "dana"},
		"ssh://a%40b@sunucu.local:22": {Host: "sunucu.local", User: "a@b"},
	} {
		if got := l.Endpoint(); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}

func TestJudge(t *testing.T) {
	good := map[string]string{"kernel": "Linux", "arch": "x86_64", "os": "Ubuntu 24.04", "home": "/home/dana", "writable": "yes", "tar": "yes",
		"free": "52428800", "dockerfree": "52428800", "docker": "Docker version 29.1.3, build f52814d", "server": "29.1.3", "socket": "/var/run/docker.sock", "hub": "401"}
	cases := map[string]struct {
		change map[string]string
		want   string // the checks that are not ok
	}{
		"everything there": {nil, ""},
		"no docker":        {map[string]string{"docker": "", "server": "", "socket": ""}, "docker:fail engine:wait access:wait"},
		"podman":           {map[string]string{"docker": "podman version 4.9.3", "server": ""}, "docker:fail/podman engine:wait access:wait"},
		"a snap":           {map[string]string{"where": "/snap/docker/1/bin/docker"}, "docker:warn/snap"},
		"a snap, no group": {map[string]string{"where": "/usr/bin/snap", "server": "", "refusal": "permission denied while"}, "docker:warn/snap access:fail/snapgroup"},
		"a snap, stopped":  {map[string]string{"where": "/usr/bin/snap", "server": "", "refusal": "Cannot connect"}, "docker:warn/snap engine:fail/snap access:wait"},
		"an old engine":    {map[string]string{"server": "24.0.7"}, "engine:warn/old"},
		"rootless":         {map[string]string{"rootless": "/run/user/1/docker.sock", "socket": "/run/user/1/docker.sock", "linger": "yes"}, ""},
		"rootless, ends":   {map[string]string{"rootless": "/run/user/1/docker.sock", "socket": "/run/user/1/docker.sock", "linger": "no"}, "engine:warn/linger"},
		"rootless unused":  {map[string]string{"rootless": "/run/user/1/docker.sock", "socket": "", "server": "", "refusal": "Cannot connect"}, "access:fail/rootless"},
		"no internet":      {map[string]string{"hub": "000"}, "images:warn/closed"},
		"behind a proxy":   {map[string]string{"hub": "000", "mirror": "http://proxy"}, ""},
		"full":             {map[string]string{"free": "4096"}, "disk:fail/full"},
		"not in the group": {map[string]string{"server": "", "refusal": "permission denied while trying to connect to the docker API at unix:///var/run/docker.sock"}, "access:fail/group"},
		"engine stopped":   {map[string]string{"server": "", "refusal": "Cannot connect to the Docker daemon at unix:///var/run/docker.sock. Is the docker daemon running?"}, "engine:fail access:wait"},
		"engine elsewhere": {map[string]string{"socket": "", "host": "tcp://10.0.0.9:2375"}, "access:fail/elsewhere"},
		"little room":      {map[string]string{"dockerfree": "2097152"}, "disk:warn"},
		"no tar":           {map[string]string{"tar": ""}, "folder:fail/tar"},
		"a mac":            {map[string]string{"kernel": "Darwin"}, "system:fail/notlinux"},
		"a 32 bit arm":     {map[string]string{"arch": "armv7l"}, "system:fail/arch"},
	}
	for name, c := range cases {
		f := map[string]string{}
		for k, v := range good {
			f[k] = v
		}
		for k, v := range c.change {
			f[k] = v
		}
		var got, ids []string
		for _, k := range judge(f) {
			ids = append(ids, k.ID)
			if k.State != OK {
				got = append(got, strings.TrimSuffix(k.ID+":"+k.State+"/"+k.Why, "/"))
			}
		}
		if strings.Join(got, " ") != c.want {
			t.Errorf("%s: %q, want %q", name, strings.Join(got, " "), c.want)
		}
		if !slices.Equal(ids, All[:len(ids)]) {
			t.Errorf("%s: order %v", name, ids)
		}
	}
}

// realServer is this computer's own OpenSSH server, logged into, with extra lines in its settings.
func realServer(t *testing.T, extra string) (*Conn, string) {
	t.Helper()
	const sshd = "/usr/sbin/sshd"
	if _, err := os.Stat(sshd); err != nil {
		t.Skip("no OpenSSH server")
	}
	me, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	if me.Uid == "0" {
		if err := os.MkdirAll("/run/sshd", 0o755); err != nil {
			t.Fatal(err)
		}
	}
	home(t)
	key, err := ownKey()
	if err != nil {
		t.Fatal(err)
	}
	if again, err := ownKey(); err != nil || string(again.Marshal()) != string(key.Marshal()) {
		t.Fatalf("the key was made anew: %v", err)
	}
	dir := t.TempDir()
	if out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", filepath.Join(dir, "host")).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	cfg := fmt.Sprintf("PidFile none\nStrictModes no\nUsePAM no\nPermitRootLogin prohibit-password\nPasswordAuthentication no\nAuthorizedKeysFile %s\nHostKey %s\n%s",
		filepath.Join(dir, "keys"), filepath.Join(dir, "host"), extra)
	for file, data := range map[string][]byte{"keys": authorized(key), "config": []byte(cfg)} {
		if err := os.WriteFile(filepath.Join(dir, file), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			f, err := c.(*net.TCPConn).File()
			if err != nil {
				return
			}
			cmd := exec.Command(sshd, "-i", "-f", filepath.Join(dir, "config"))
			cmd.Stdin, cmd.Stdout = f, f
			go func() { _ = cmd.Run(); f.Close(); c.Close() }()
		}
	}()
	at := Login{Host: "127.0.0.1", Port: l.Addr().(*net.TCPAddr).Port, User: me.Username}
	_, err = Dial(context.Background(), at)
	var e *Error
	if !errors.As(err, &e) || e.Why != NewHost {
		t.Fatal(err)
	}
	at.Trust = e.Fingerprint
	c, err := Dial(context.Background(), at)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c, me.HomeDir
}

// A real OpenSSH server, once as it comes and once with its tunnels turned off.
func TestE2ELook(t *testing.T) {
	for name, extra := range map[string]string{"as it comes": "", "tunnels off": "AllowTcpForwarding no\nAllowStreamLocalForwarding no\n"} {
		t.Run(name, func(t *testing.T) {
			c, _ := realServer(t, extra)
			var told []string
			r, err := Look(context.Background(), c, func(k Check) { told = append(told, k.ID) })
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(told, All) {
				t.Errorf("told %v", told)
			}
			got := map[string]string{}
			for _, k := range r.Checks {
				got[k.ID] = k.State
			}
			want := OK
			if extra != "" {
				want = Fail
			}
			if got[Ports] != want || got[Key] != OK || got[System] != OK || got[Folder] != OK {
				t.Errorf("%+v", r.Checks)
			}
		})
	}
}
