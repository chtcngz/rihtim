package ownengine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestClearLeftovers(t *testing.T) {
	const desktops = `{"auths":{"ghcr.io":{}},"credsStore":"desktop","currentContext":"desktop-linux","credHelpers":{"a.example":"desktop","b.example":"ecr-login"},"proxies":{"default":{"httpProxy":"http://p"}}}`
	for name, x := range map[string]struct {
		text, want string
		has        bool
	}{
		"all of them":            {desktops, `{"auths":{"ghcr.io":{}},"credHelpers":{"b.example":"ecr-login"},"proxies":{"default":{"httpProxy":"http://p"}}}`, false},
		"its program is there":   {`{"credsStore":"desktop"}`, "", true},
		"the person's own":       {`{"credsStore":"wincred","currentContext":"remote"}`, "", false},
		"nothing in it":          {`{}`, "", false},
		"with a mark in front":   {"\xef\xbb\xbf" + `{"currentContext":"desktop-linux"}`, `{}`, false},
		"the context by itself":  {`{"credsStore":"desktop","currentContext":"desktop-linux"}`, `{"credsStore":"desktop"}`, true},
		"no helper of Desktop's": {`{"credHelpers":{"b.example":"ecr-login"}}`, "", false},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			file := filepath.Join(dir, "config.json")
			if err := os.WriteFile(file, []byte(x.text), 0o600); err != nil {
				t.Fatal(err)
			}
			changed, err := ClearLeftovers(dir, func(p string) bool { return x.has && p == "docker-credential-desktop" })
			if err != nil || changed != (x.want != "") {
				t.Fatal(changed, err)
			}
			data, _ := os.ReadFile(file)
			before, _ := os.ReadFile(file + ".before-rihtim")
			if !changed {
				if string(data) != x.text || before != nil {
					t.Errorf("%s", data)
				}
				return
			}
			var got, want any
			json.Unmarshal(data, &got)
			json.Unmarshal([]byte(x.want), &want)
			a, _ := json.Marshal(got)
			b, _ := json.Marshal(want)
			if string(a) != string(b) || string(before) != x.text {
				t.Errorf("%s, before %s", a, before)
			}
		})
	}
	if changed, err := ClearLeftovers(t.TempDir(), nil); changed || err != nil {
		t.Error("no file:", changed, err)
	}
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "config.json"), []byte("{broken"), 0o600)
	if _, err := ClearLeftovers(dir, nil); err == nil {
		t.Error("a broken file is taken for a good one")
	}
}
