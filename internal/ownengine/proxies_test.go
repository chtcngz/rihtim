package ownengine

import "testing"

func TestReadProxy(t *testing.T) {
	for _, c := range []struct{ text, scheme, want string }{
		{"proxy.company.example:8080", "https", "http://proxy.company.example:8080"},
		{"http=a:80;https=b:81", "https", "http://b:81"},
		{"http=a:80;https=b:81", "http", "http://a:80"},
		{"http=a:80", "https", ""}, // Windows then goes without one
		{"socks=c:1080", "https", "socks5://c:1080"},
		{"a:80;b:81", "https", "http://a:80"}, // a script's: the second is for when the first is gone
		{"http://a:80/", "https", "http://a:80"},
		{"https=https://a:443", "https", "https://a:443"},
		{"", "https", ""},
	} {
		got := ""
		if u := readProxy(c.text, c.scheme); u != nil {
			got = u.String()
		}
		if got != c.want {
			t.Errorf("readProxy(%q, %s) = %q, want %q", c.text, c.scheme, got, c.want)
		}
	}
}

func TestExcepted(t *testing.T) {
	const list = "*.company.example;10.*;<local>;http://one.example:8080;172.16.*.1"
	for host, want := range map[string]bool{
		"git.company.example": true, "GIT.Company.Example": true, "company.example": false, "10.2.3.4": true, "110.2.3.4": false,
		"intranet": true, "fd00::1": false, "one.example": true, "two.example": false, "172.16.5.1": true, "172.16.5.2": false,
	} {
		if got := excepted(list, host); got != want {
			t.Errorf("excepted(%s) = %v", host, got)
		}
	}
	if excepted("", "a") {
		t.Error("an empty list has nothing")
	}
	for host, want := range map[string]bool{"localhost": true, "x.localhost": true, "127.0.0.1": true, "::1": true, "10.0.0.1": false, "a": false} {
		if nearby(host) != want {
			t.Errorf("nearby(%s)", host)
		}
	}
}
