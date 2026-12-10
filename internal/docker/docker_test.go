package docker

import "testing"

func TestParseSize(t *testing.T) {
	for in, want := range map[string]int64{
		"0B": 0, "460MB": 460e6, "1.431GB": 1431e6, "632KiB": 632 << 10, "15.47GiB": 16610786017,
		"2.748GB (43%)": 2748e6, "": 0, "N/A": 0, "12": 12,
	} {
		if got := ParseSize(in); got != want {
			t.Errorf("ParseSize(%q) = %d, want %d", in, got, want)
		}
	}
	if a, b := pair("23.2MiB / 15.47GiB"); a != 24326963 || b != 16610786017 {
		t.Errorf("pair: %d %d", a, b)
	}
}

func TestParsePorts(t *testing.T) {
	ports := parsePorts("0.0.0.0:8080->80/tcp, [::]:8080->80/tcp, 5432/tcp, 127.0.0.1:9000-9001->9000-9001/tcp")
	if len(ports) != 3 {
		t.Fatalf("ports %+v", ports)
	}
	if p := ports[0]; p.Public != 8080 || p.Private != 80 || p.Protocol != "tcp" || p.Host != "0.0.0.0" {
		t.Errorf("first %+v", p)
	}
	if p := ports[1]; p.Public != 0 || p.Private != 5432 {
		t.Errorf("unpublished %+v", p)
	}
	if p := ports[2]; p.Public != 9000 || p.Host != "127.0.0.1" {
		t.Errorf("range %+v", p)
	}
}

func TestParseLabels(t *testing.T) {
	l := parseLabels("com.docker.compose.project=shop,com.docker.volume.anonymous=,x=a=b")
	if l["com.docker.compose.project"] != "shop" || l["x"] != "a=b" {
		t.Errorf("labels %v", l)
	}
	if _, ok := l["com.docker.volume.anonymous"]; !ok {
		t.Error("an empty label is kept")
	}
}
