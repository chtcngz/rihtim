package anon

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func fixed() *Anon { return With([]byte("0123456789abcdef0123456789abcdef")) }

// What belongs to a company goes, whatever sentence it is in; what a fault is found by stays.
func TestTextHidesAndKeeps(t *testing.T) {
	cases := []struct {
		text string
		gone []string
		stay []string
	}{
		{`dial tcp: lookup registry.acme-holding.com.tr on 10.20.30.40:53: no such host`, []string{"acme", "10.20", "30.40"}, []string{"dial tcp: lookup ", "ip-private-", ":53: no such host"}},
		{`Get "https://registry-1.docker.io/v2/": proxyconnect tcp: dial tcp: lookup vekil on 127.0.0.1:53`, []string{"vekil"}, []string{"registry-1.docker.io/v2/", "127.0.0.1:53"}},
		{`x509: certificate is valid for vpn.sirket.local, not ghcr.io`, []string{"sirket"}, []string{"x509: certificate is valid for ", "not ghcr.io"}},
		{`open C:\Users\ayse.yilmaz\IdeaProjects\acme odeme\docker-compose.yml: The system cannot find the file`, []string{"ayse", "yilmaz", "acme", "odeme"}, []string{`C:\Users\`, `\IdeaProjects\`, `docker-compose.yml: The system cannot find the file`}},
		{`stat /mnt/c/Users/ayse/is/gizliproje/app.yaml`, []string{"ayse", "gizliproje"}, []string{"/mnt/c/Users/", "app.yaml"}},
		{`mail from ayse@acme.com.tr`, []string{"ayse", "acme"}, []string{"mail from email-"}},
		{`postgres://app:Hunter2x@db.acme.internal:5432/orders`, []string{"Hunter2x", "acme", "orders"}, []string{"postgres://app:[secret-", ":5432/"}},
		{`git clone https://github.com/acme/odeme-servisi.git`, []string{"acme", "odeme"}, []string{"https://github.com/", ".git"}},
		{`java.lang.IllegalStateException at com.acme.odeme.OdemeService.run(OdemeService.java:42) org.springframework.boot.SpringApplication.run`, []string{"acme", "odeme."}, []string{"java.lang.IllegalStateException", "org.springframework.boot.SpringApplication.run"}},
		{`fe80::1ff:fe23:4567:890a and 2001:db8:1::5 but ::1`, []string{"4567", "2001:db8"}, []string{"but ::1"}},
		{`eth 3c:52:82:aa:bb:cc`, []string{"52:82"}, []string{"eth mac-"}},
		{`route 172.17.0.1 via 192.168.65.254, 85.96.1.2/24`, []string{"85.96"}, []string{"172.17.0.1", "192.168.65.254", "ip-public-", "/24"}},
		{`Authorization: Bearer abcdefghijklmnop1234567 API_KEY=xyz987654`, []string{"abcdefghijklmnop", "xyz987"}, []string{"API_KEY=[secret-"}},
		{`stat ./ayarlar/musteri.yml and /opt/acme/bin/run.sh: no such file`, []string{"ayarlar", "musteri", "acme"}, []string{"stat ./folder-", ".yml and /opt/folder-", "/bin/run.sh: no such file"}},
		{`POST /v1.54/containers/siparis-1/start?t=10 and /var/lib/postgresql/data`, []string{"siparis"}, []string{"POST /v1.54/containers/", "/start?t=10 and /var/lib/postgresql/data"}},
		// Nothing of these is anybody's.
		{`WSL version: 2.6.1.0 at 13:26:24.123`, nil, []string{`WSL version: 2.6.1.0 at 13:26:24.123`}},
		{`main.go:42 docker.sh rihtim.yaml com.docker.compose.project=x app.js`, nil, []string{`main.go:42 docker.sh rihtim.yaml com.docker.compose.project=x app.js`}},
		{`Error response from daemon: Conflict. port is already allocated 0.0.0.0:8080`, nil, []string{`Error response from daemon: Conflict. port is already allocated 0.0.0.0:8080`}},
		{`http://localhost:8081/api and host.docker.internal:5432`, nil, []string{`http://localhost:8081/api and host.docker.internal:5432`}},
	}
	for _, c := range cases {
		a := fixed()
		got := a.Text(c.text)
		for _, g := range c.gone {
			if strings.Contains(strings.ToLower(got), strings.ToLower(g)) {
				t.Errorf("%q is still in %q", g, got)
			}
		}
		for _, s := range c.stay {
			if !strings.Contains(got, s) {
				t.Errorf("%q is missing in %q", s, got)
			}
		}
		if again := a.Text(got); again != got {
			t.Errorf("a second pass changes it:\n%q\n%q", got, again)
		}
	}
}

func TestSameThingSameStandIn(t *testing.T) {
	a := fixed()
	one := a.Text("lookup vpn.acme.com.tr failed")
	two := a.Text("https://VPN.acme.com.tr:8443/x")
	name := regexp.MustCompile(`host-\w+\.domain-\w+`).FindString(one)
	if name == "" || !strings.Contains(two, name) {
		t.Errorf("%q and %q name one host in two ways", one, two)
	}
	// Two on one network are seen to be.
	net := regexp.MustCompile(`ip-private-\w+`)
	x, y, z := a.Text("10.1.2.3"), a.Text("10.1.2.4"), a.Text("10.1.9.4")
	if net.FindString(x) != net.FindString(y) || x == y || net.FindString(x) == net.FindString(z) {
		t.Errorf("networks: %s %s %s", x, y, z)
	}
	if other := With([]byte("another computer's own key......")).Text("10.1.2.3"); other == x {
		t.Error("another computer has the same stand-ins: they can be looked up")
	}
	p := a.Text("DB_PASSWORD=Hunter2x")
	if q := a.Text("PGPASSWORD=Hunter2x"); p[len("DB_PASSWORD="):] != q[len("PGPASSWORD="):] {
		t.Errorf("one password, two marks: %s %s", p, q)
	}
}

func TestLearnedNames(t *testing.T) {
	a := fixed()
	a.Learn("project", "kargo-takip")
	a.Learn("service", "siparis", "redis", "api-gateway")
	a.LearnImage("harbor.acme.com/lojistik/siparis-api:1.4")
	got := a.Text(`Container kargo-takip-siparis-1 Error, No such image: harbor.acme.com/lojistik/siparis-api:1.4; redis and api-gateway wait for "siparis" ACME_URL`)
	for _, g := range []string{"kargo", "takip", "siparis", "lojistik", "acme"} {
		if strings.Contains(strings.ToLower(got), g) {
			t.Errorf("%q is still in %q", g, got)
		}
	}
	for _, s := range []string{"project-", "-service-", "-1 Error", "redis and api-gateway wait for", "_URL", ":1.4"} {
		if !strings.Contains(got, s) {
			t.Errorf("%q is missing in %q", s, got)
		}
	}
	a.Hide("Lojistik A.Ş.", "Yıldız")
	if got := a.Text("yıldız-api YILDIZX"); strings.Contains(got, "yıldız") {
		t.Errorf("a word of the person's own is still there: %q", got)
	}
	if list := a.Given(a.Text("kargo-takip")); !strings.HasSuffix(list, " = kargo-takip") {
		t.Errorf("the list for this computer: %q", list)
	}
}

func TestValueByKey(t *testing.T) {
	a := fixed()
	for key, v := range map[string]string{"service": "siparis", "adapter": "Acme Uzak Baglanti", "issuer": "CN=Acme Kurumsal Kok CA,O=Acme A.S.", "host": "vekil01",
		"password": "acik", "volume": "siparis_veri", "name": "Ayşe", "path": `D:\isler\siparis`, "token": "abc"} {
		if got := a.Value(key, v); strings.Contains(got, v) || strings.Contains(got, "Acme") || strings.Contains(got, "siparis") {
			t.Errorf("%s: %q stays as %q", key, v, got)
		}
	}
	for key, v := range map[string]string{"service": "redis", "host": "registry-1.docker.io", "adapter": "vEthernet (WSL)", "issuer": "DigiCert Global G2", "name": "3fa85f6457174562b3fc2c963f66afa6"} {
		if got := a.Value(key, v); got != v {
			t.Errorf("%s: %q became %q", key, v, got)
		}
	}
	if got := a.Value("adapter", "Cisco AnyConnect Virtual Miniport Adapter for Acme"); !strings.HasPrefix(got, "Cisco AnyConnect adapter-") {
		t.Errorf("which VPN it is got lost: %q", got)
	}
	if got := a.Value("arg", "--project-name=kargo"); got == "--project-name=kargo" || !strings.HasPrefix(got, "--project-name=name-") {
		t.Errorf("arg: %q", got)
	}
	if got := a.JSON([]byte(`{"adapter":"Acme Uzak","ms":12,"steps":[{"host":"vekil01","ok":false}]}`)); strings.Contains(got, "Acme") || strings.Contains(got, "vekil") || !strings.Contains(got, `"ms":12`) {
		t.Errorf("JSON: %s", got)
	}
}

const compose = `# Acme'nin siparis servisi
name: kargo
services:
  siparis:
    image: harbor.acme.com/lojistik/siparis:2.1
    container_name: kargo_siparis
    environment:
      DB_URL: jdbc:postgresql://db:5432/siparisdb
      DB_PASSWORD: cokgizli77
      MUSTERI: Yildiz Holding
      LOG_LEVEL: debug
    ports:
      - "8080:80"
    volumes:
      - ./ayarlar/musteri.yml:/etc/app.yml:ro
    depends_on:
      db:
        condition: service_healthy
  db:
    image: postgres:16
    restart: unless-stopped
`

func TestSettingsKeepTheirShape(t *testing.T) {
	dir := t.TempDir()
	file, env := filepath.Join(dir, "docker-compose.yml"), filepath.Join(dir, ".env")
	for p, data := range map[string]string{file: compose, env: "SIFRE=Abc12345x\nPORT=8080\nBOS=\nMUSTERI=Yildiz Holding\n"} {
		if err := os.WriteFile(p, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	a := fixed()
	a.LearnFiles(file, env)
	a.Learn("service", "siparis", "db")
	a.Learn("project", "kargo")
	got := a.Settings(file, compose)
	for _, g := range []string{"acme", "siparis", "lojistik", "kargo", "cokgizli", "yildiz", "holding", "musteri", "ayarlar"} {
		if strings.Contains(strings.ToLower(strings.ReplaceAll(got, "MUSTERI", "")), g) {
			t.Errorf("%q is still in\n%s", g, got)
		}
	}
	for _, s := range []string{"services:\n", "    environment:\n", "LOG_LEVEL: debug", `8080:80`, "/etc/app.yml:ro", "image: postgres:16", "restart: unless-stopped", "condition: service_healthy", ":2.1"} {
		if !strings.Contains(got, s) {
			t.Errorf("%q is missing in\n%s", s, got)
		}
	}
	got = a.Settings(env, "SIFRE=Abc12345x\nPORT=8080\nBOS=\nMUSTERI=Yildiz Holding\n")
	if want := "SIFRE=(set, 9 characters)\nPORT=8080\nBOS=(empty)\nMUSTERI=(set, 14 characters)"; got != want {
		t.Errorf(".env: %q", got)
	}
	// The value read from the files is known in a sentence too.
	if got := a.Text("the word Abc12345x was refused"); strings.Contains(got, "Abc12345x") {
		t.Error(got)
	}
}

func TestKeyIsKept(t *testing.T) {
	file := filepath.Join(t.TempDir(), "rihtim", "anonymous.json")
	one := New(file).Text("vpn.acme.com")
	if two := New(file).Text("vpn.acme.com"); one != two {
		t.Errorf("another run has other stand-ins: %s %s", one, two)
	}
}

func BenchmarkText(b *testing.B) {
	a := fixed()
	for _, n := range strings.Fields("siparis kargo-takip lojistik odeme stok fatura") {
		a.Learn("service", n)
	}
	line := `docker compose up: exit status 1: Error response from daemon: driver failed programming external connectivity on endpoint kargo-takip-siparis-1: listen tcp4 0.0.0.0:8080: bind: address already in use at C:\Users\x\IdeaProjects\kargo`
	b.SetBytes(int64(len(line)))
	for b.Loop() {
		a.Text(line)
	}
}

// Where a crash happened has to stay readable: the stack of a released program (go build -trimpath).
func TestStackStays(t *testing.T) {
	a := fixed()
	a.Learn("service", "siparis")
	stack := "goroutine 38 [running]:\nruntime/debug.Stack()\n\truntime/debug/stack.go:26 +0x5e\ngithub.com/chtcngz/rihtim/internal/stack.(*Runner).Up(0xc000123400, {0x9cdcb0?, 0x738ea0?})\n\tgithub.com/chtcngz/rihtim/internal/stack/stack.go:120 +0x58\nmain.(*App).Start(...)\n\tgithub.com/chtcngz/rihtim/cmd/rihtim-desktop/app.go:859\ngithub.com/wailsapp/wails/v2/internal/binding.(*BoundMethod).Call(0x1)\n\tgithub.com/wailsapp/wails/v2@v2.17.2/internal/binding/boundMethod.go:78 +0x1"
	if got := a.Text(stack); got != stack {
		t.Errorf("%s", got)
	}
}

// Which version runs and how much is logged is not a secret; a password that looks like one is.
func TestEnvFileKeepsVersions(t *testing.T) {
	got := fixed().Settings("/x/.env", "PG_VERSION=16.6-alpine\nLOG_LEVEL=debug\nDB_PASSWORD=1.2.3\nPEER=10.20.30.40\nTENANT=kargotakip\n")
	want := "PG_VERSION=16.6-alpine\nLOG_LEVEL=debug\nDB_PASSWORD=(set, 5 characters)\nPEER=(set, 11 characters)\nTENANT=(set, 10 characters)"
	if strings.TrimSpace(got) != want {
		t.Errorf("%s", got)
	}
}

func TestWindowsOwnPageStays(t *testing.T) {
	for _, s := range []string{
		"TypeError: x is null\n    at openLog (http://wails.localhost/app.js:120:5)\n    at http://wails.localhost/vendor/xterm/xterm.js:2:900",
		"open@wails://wails/app.js:120:5",
	} {
		if got := fixed().Text(s); got != s {
			t.Errorf("%s", got)
		}
	}
}

func TestNetworkCheck(t *testing.T) {
	got := fixed().JSON([]byte(`{"vpn":["Cisco AnyConnect","Kargotakip Uzak"],"roots":["Zscaler Root CA","Kargotakip Root CA"],"script":"http://pac.kargotakip.com.tr/a.pac","code":"dns"}`))
	if strings.Contains(strings.ToLower(got), "kargotakip") || !strings.Contains(got, "AnyConnect") || !strings.Contains(got, "Zscaler") || !strings.Contains(got, `"code":"dns"`) {
		t.Error(got)
	}
}

// A password that stands plainly in the workspace's files too, in a command, is one all the same.
func TestPasswordThatIsPlainElsewhere(t *testing.T) {
	file := filepath.Join(t.TempDir(), "docker-compose.yml")
	text := "services:\n  db:\n    image: postgres:16\n    command: serve Wrong-Word-91 cokgizli GizliKelime postgres\n    environment:\n      DB_PASSWORD: Wrong-Word-91\n      API_PASSWORD: cokgizli\n      MAIL_PASSWORD: GizliKelime\n      PG_PASSWORD: postgres\n"
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	a := fixed()
	a.LearnFiles(file)
	got := a.Text("started with Wrong-Word-91, cokgizli, GizliKelime on postgres") + a.Settings(file, text)
	for _, w := range []string{"Wrong-Word-91", "cokgizli", "GizliKelime"} {
		if strings.Contains(got, w) {
			t.Errorf("%s is told:\n%s", w, got)
		}
	}
	if !strings.Contains(got, "on postgres") {
		t.Errorf("a word everybody has is hidden:\n%s", got)
	}
}
