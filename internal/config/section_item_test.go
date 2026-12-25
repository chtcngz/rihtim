package config

import (
	"strings"
	"testing"
)

// An item goes in the service's list as a line of its own; the rest of the file is left as written.
func TestAppendServiceItem(t *testing.T) {
	const tail = "\n  # the database\n  db:\n    image: postgres:16\n"
	cases := []struct{ name, api, want, err string }{
		{"a list", "    volumes:\n      - ./a:/a # code\n    image: x\n", "    volumes:\n      - ./a:/a # code\n      - ./b:/b\n    image: x\n", ""},
		{"the last key", "    image: x\n    volumes:\n      - ./a:/a\n", "    image: x\n    volumes:\n      - ./a:/a\n      - ./b:/b\n", ""},
		{"there already", "    volumes:\n      - ./b:/b\n", "    volumes:\n      - ./b:/b\n", ""},
		{"no such key", "    image: x\n", "    image: x\n    volumes:\n      - ./b:/b\n", ""},
		{"an empty key", "    volumes:\n    image: x\n", "    volumes:\n      - ./b:/b\n    image: x\n", ""},
		{"one value", "    volumes: ./a:/a\n    image: x\n", "    volumes:\n      - ./a:/a\n      - ./b:/b\n    image: x\n", ""},
		{"on one line", "    volumes: [./a:/a]\n", "    volumes: [./a:/a, ./b:/b]\n", ""},
		{"none on one line", "    volumes: []\n", "    volumes: [./b:/b]\n", ""},
		{"a mapping", "    volumes: {a: b}\n", "", "is not a list"},
		{"on several lines", "    volumes:\n      [./a:/a,\n       ./c:/c]\n", "", "over lines"},
		{"an alias", "    volumes: *shared\n", "", "is an alias"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			head := "x-shared: &shared [./s:/s]\nservices:\n  api:\n"
			got, err := AppendServiceItem([]byte(head+c.api+tail), "api", "volumes", "./b:/b")
			if c.err != "" {
				if err == nil || !strings.Contains(err.Error(), c.err) {
					t.Fatalf("error %v, want %q", err, c.err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != head+c.want+tail {
				t.Errorf("got\n%s\nwant\n%s", got, head+c.want+tail)
			}
		})
	}
	if _, err := AppendServiceItem([]byte("services:\n  api: {image: x}\n"), "api", "volumes", "./b:/b"); err == nil {
		t.Error("a service written in {...} was changed")
	}
	if _, err := AppendServiceItem([]byte("services:\n  api:\n    image: x\n"), "web", "volumes", "./b:/b"); err == nil {
		t.Error("a service that is not there was changed")
	}
}
