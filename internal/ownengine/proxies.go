package ownengine

import (
	"net"
	"net/url"
	"strings"
)

// Windows writes its proxies as text: "proxy:8080", "http=a:80;https=b:81;socks=c:1080", and from a
// script "a:80;b:80". readProxy gives the one for scheme; nil for none.
func readProxy(text, scheme string) *url.URL {
	kinds := map[string]string{}
	any := ""
	for _, p := range strings.FieldsFunc(text, func(r rune) bool { return r == ';' || r == ' ' || r == '\t' }) {
		if k, v, ok := strings.Cut(p, "="); ok {
			if k = strings.ToLower(k); kinds[k] == "" {
				kinds[k] = v
			}
		} else if any == "" {
			any = p
		}
	}
	at, kind := kinds[scheme], "http"
	if at == "" {
		at = any
	}
	if at == "" && kinds["socks"] != "" {
		at, kind = kinds["socks"], "socks5"
	}
	if at == "" {
		return nil
	}
	if !strings.Contains(at, "://") {
		at = kind + "://" + at
	}
	u, err := url.Parse(at)
	if err != nil || u.Host == "" {
		return nil
	}
	return &url.URL{Scheme: strings.ToLower(u.Scheme), Host: u.Host, User: u.User}
}

// excepted tells whether Windows' list of exceptions ("*.company.com;10.*;<local>") has host.
func excepted(list, host string) bool {
	host = strings.ToLower(host)
	for _, p := range strings.FieldsFunc(strings.ToLower(list), func(r rune) bool { return r == ';' || r == ' ' || r == ',' || r == '\t' }) {
		if p == "<local>" {
			if !strings.Contains(host, ".") && !strings.Contains(host, ":") {
				return true
			}
			continue
		}
		if _, rest, ok := strings.Cut(p, "://"); ok {
			p = rest
		}
		if h, _, err := net.SplitHostPort(p); err == nil {
			p = h
		}
		if p != "" && fits(p, host) {
			return true
		}
	}
	return false
}

// fits tells whether s is as p says, where * stands for anything.
func fits(p, s string) bool {
	parts := strings.Split(p, "*")
	if len(parts) == 1 {
		return p == s
	}
	if !strings.HasPrefix(s, parts[0]) {
		return false
	}
	s = s[len(parts[0]):]
	last := parts[len(parts)-1]
	for _, m := range parts[1 : len(parts)-1] {
		i := strings.Index(s, m)
		if i < 0 {
			return false
		}
		s = s[i+len(m):]
	}
	return strings.HasSuffix(s, last)
}

// nearby is what no proxy is asked for: this computer.
func nearby(host string) bool {
	if strings.EqualFold(host, "localhost") || strings.HasSuffix(strings.ToLower(host), ".localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && (ip.IsLoopback() || ip.IsUnspecified())
}
