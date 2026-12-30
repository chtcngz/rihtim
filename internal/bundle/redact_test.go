package bundle

import (
	"strings"
	"testing"
)

// Where an error came from is not hidden because the file is named after passwords.
func TestRedactKeepsPlacesInAProgram(t *testing.T) {
	r := &Redactor{}
	for _, line := range []string{
		"\tat com.example.PasswordEncoder.matches(PasswordEncoder.java:87)",
		"\tat o.s.security.TokenFilter.doFilter(TokenFilter.kt:9) ~[app.jar:na]",
		"    at check (/app/src/password.js:3:19)",
		"\t/app/internal/secret.go:112 +0x1d",
	} {
		if got := r.Redact(line); got != line {
			t.Errorf("%q", got)
		}
	}
	for _, line := range []string{"password: 812345", "db.password:812345", "app.js.password:812345", `{"password.java":"Wrong-Word-91"}`} {
		if got := r.Redact(line); strings.Contains(got, "812345") || strings.Contains(got, "Wrong-Word") {
			t.Errorf("%q", got)
		}
	}
}
