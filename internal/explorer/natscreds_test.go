package explorer

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func fakeJWT(claims string) string {
	enc := base64.RawURLEncoding.EncodeToString
	return enc([]byte(`{"typ":"JWT"}`)) + "." + enc([]byte(claims)) + "." + enc([]byte("signature"))
}

func fakeCreds(claims string) string {
	return "-----BEGIN NATS USER JWT-----\n" + fakeJWT(claims) + "\n------END NATS USER JWT------\n-----BEGIN USER NKEY SEED-----\nSUAX\n------END USER NKEY SEED------\n"
}

func account(c string) string { return "A" + strings.Repeat(c, 55) }

func TestFindCreds(t *testing.T) {
	dir := t.TempDir()
	good := fakeCreds(`{"iss":"` + account("A") + `","name":"app"}`)
	write := func(name, text string) {
		file := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("app.creds", good)
	write("nats/keys/USER.CREDS", good)
	write("other.creds", "not one")
	write("half.creds", strings.Split(good, "-----BEGIN USER")[0])
	write("app.txt", good)
	write("node_modules/x/lib.creds", good)
	write(strings.Repeat("d/", 12)+"deep.creds", good)
	write("large.creds", strings.Repeat(" ", credsSize)+good)
	var got []string
	for _, f := range FindCreds(t.Context(), dir, filepath.Join(dir, "nats"), filepath.Join(dir, "gone"), "relative", "/") {
		got = append(got, f.Name)
		if f.User != "app" || !filepath.IsAbs(f.Path) || strings.Contains(fmt.Sprintf("%v %+v %#v", f, f, f), "SUAX") {
			t.Errorf("%v", f)
		}
	}
	if want := "app.creds nats/keys/USER.CREDS"; strings.Join(got, " ") != want {
		t.Errorf("%q, want %q", got, want)
	}
}

// A file goes by itself only to a server whose settings name its account.
func TestNATSLoginsWith(t *testing.T) {
	ours, others, system, signing := account("A"), account("B"), account("C"), account("D")
	file := func(name, claims string) CredsFile {
		f, ok := parseCreds(fakeCreds(claims))
		if !ok {
			t.Fatal(name)
		}
		f.Name = name
		return f
	}
	files := []CredsFile{
		file("other", `{"iss":"`+others+`"}`),
		file("system", `{"iss":"`+system+`"}`),
		file("expired", fmt.Sprintf(`{"iss":"%s","exp":%d}`, ours, time.Now().Add(-time.Hour).Unix())),
		file("narrow", `{"iss":"`+ours+`","nats":{"pub":{"allow":["a"]}}}`),
		file("valid", fmt.Sprintf(`{"iss":"%s","exp":%d}`, ours, time.Now().Add(time.Hour).Unix())),
		file("signed", `{"iss":"`+signing+`","nats":{"issuer_account":"`+ours+`","sub":{}}}`),
	}
	names := map[string]string{}
	for _, f := range files {
		names[f.text] = f.Name
	}
	operator := fakeJWT(`{"nats":{"system_account":"` + system + `"}}`)
	server := func(conf string, more map[string]string) Workspace {
		in := map[string]string{"nats-id:/etc/n.conf": conf}
		for k, v := range more {
			in["nats-id:"+k] = v
		}
		return workspaceOf(in, service("nats", "nats:2", nil, "nats-server", "-c", "/etc/n.conf"))
	}
	preload := "resolver: MEMORY\nresolver_preload: { " + ours + ": eyJx, " + system + ": eyJy }\n"
	cases := map[string]struct {
		w    Workspace
		want string
		jwt  bool
	}{
		"preloaded":           {server("operator: "+operator+"\n"+preload, nil), "valid signed narrow", true},
		"system by name":      {server("operator: /jwt/op.jwt\nsystem_account: "+system+"\n"+preload, nil), "valid signed narrow", true},
		"operator's file":     {server("operator: \"/jwt/op.jwt\"\n"+preload, map[string]string{"/jwt/op.jwt": operator}), "valid signed narrow", true},
		"included":            {server("operator: "+operator+"\ninclude r.conf", map[string]string{"/etc/r.conf": preload}), "valid signed narrow", true},
		"kept in a folder":    {server("operator: "+operator+"\nresolver { type: full, dir: './jwt' }", map[string]string{"/jwt/" + ours + ".jwt": "eyJ", "/jwt/" + system + ".jwt": "eyJ"}), "valid signed narrow", true},
		"asks another server": {server("operator: "+operator+"\nresolver: URL(http://accounts:9090/jwt/v1/accounts/)", nil), "", true},
		"no JWTs":             {server("port: 4222", nil), "", false},
		"no settings":         {workspaceOf(nil, service("nats", "nats:2", nil)), "", false},
	}
	for name, c := range cases {
		var got []string
		for _, l := range c.w.NATSLoginsWith(files) {
			got = append(got, names[l.Creds])
		}
		if strings.Join(got, " ") != c.want || c.w.UsesJWT() != c.jwt || c.w.RefusesJWT() != (name == "no JWTs") {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}

	// To choose from: the server's own first, what is expired last, and the system account told apart.
	var order []string
	for _, f := range cases["preloaded"].w.MatchCreds(files) {
		order = append(order, fmt.Sprintf("%s:%v:%v", f.Name, f.Known, f.System))
	}
	if want := "valid:true:false signed:true:false narrow:true:false system:true:true other:false:false expired:true:false"; strings.Join(order, " ") != want {
		t.Errorf("%q", order)
	}

	// The system account's file of another service is not used by itself either.
	w := server("operator: "+operator+"\n"+preload, map[string]string{})
	w.Peers = []Target{service("watch", "watch", map[string]string{"NATS_URL": "nats://nats:4222", "NATS_CREDS": "/sys.creds"})}
	read := w.Read
	w.Read = func(id, f string) string {
		if id == "watch-id" {
			return files[1].text
		}
		return read(id, f)
	}
	if got := w.NATSLogins(); len(got) != 0 {
		t.Error("the system account's was used")
	}
}

type fakeFinder map[string]string // "container:/path" -> text

func (f fakeFinder) FindFilesAPI(_ context.Context, id, ext string, folders []string) (out []string) {
	for k := range f {
		if at, p, _ := strings.Cut(k, ":"); at == id && slices.Contains(folders, "/mounted") {
			out = append(out, p)
		}
	}
	slices.Sort(out)
	return out
}

func (f fakeFinder) ReadTextAPI(_ context.Context, id, p string, _ int64) (string, error) {
	return f[id+":"+p], nil
}

func TestFindCredsInside(t *testing.T) {
	a, b := fakeCreds(`{"iss":"`+account("A")+`"}`), fakeCreds(`{"iss":"`+account("B")+`"}`)
	nats, app, web := service("nats", "nats:2", nil), service("app", "app", nil), service("web", "web", nil)
	nats.Mounts, app.Mounts, web.Mounts = []string{"/mounted"}, []string{"/mounted"}, []string{"/mounted"}
	w := workspaceOf(map[string]string{"app-id:/k/b.creds": b, "app-id:/etc/passwd": "root"}, nats, app, web)
	files := w.FindCredsInside(t.Context(), fakeFinder{"nats-id:/a.creds": a, "app-id:/k/b.creds": b, "app-id:/k/no.creds": "x", "web-id:/copy.creds": a})
	if len(files) != 2 || files[0].Name != "shop-nats-1:/a.creds" || files[1].Name != "shop-app-1:/k/b.creds" || files[1].Container != "app-id" {
		t.Fatalf("%v", files)
	}
	if w.CredsText("app-id", "/k/b.creds") != b || w.CredsText("app-id", "/etc/passwd") != "" || w.CredsText("elsewhere", "/k/b.creds") != "" || w.CredsText("", "/k/b.creds") != "" {
		t.Error("read more than the workspace's .creds files")
	}
}
