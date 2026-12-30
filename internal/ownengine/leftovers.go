package ownengine

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/chtcngz/rihtim/internal/files"
)

// Docker Desktop, when it is removed, leaves its marks in the docker command's config.json: a context
// that leads to an engine that is gone, and a program for passwords that is gone too. With them no
// docker command finds this engine, and none downloads an image.

const credentialProgram = "docker-credential-"

// ClearLeftovers takes them out of dir (~\.docker), where has does not find that program anymore, and
// tells whether there were any. The file as it was is kept beside it.
func ClearLeftovers(dir string, has func(program string) bool) (bool, error) {
	file := filepath.Join(dir, "config.json")
	was, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var all map[string]json.RawMessage
	if err := json.Unmarshal(bytes.TrimPrefix(was, []byte("\xef\xbb\xbf")), &all); err != nil {
		return false, err
	}
	text := func(key string) (s string) { _ = json.Unmarshal(all[key], &s); return s }
	gone := func(helper string) bool {
		return strings.HasPrefix(helper, "desktop") && !has(credentialProgram+helper)
	}
	changed := false
	if strings.HasPrefix(text("currentContext"), "desktop-") {
		delete(all, "currentContext")
		changed = true
	}
	if gone(text("credsStore")) {
		delete(all, "credsStore")
		changed = true
	}
	var by map[string]string
	if json.Unmarshal(all["credHelpers"], &by) == nil {
		n := len(by)
		for registry, helper := range by {
			if gone(helper) {
				delete(by, registry)
			}
		}
		if len(by) != n {
			if all["credHelpers"], err = json.Marshal(by); err != nil {
				return false, err
			}
			changed = true
		}
	}
	if !changed {
		return false, nil
	}
	now, err := json.MarshalIndent(all, "", "\t")
	if err != nil {
		return false, err
	}
	if err := files.Replace(file+".before-rihtim", was, 0o600); err != nil {
		return false, err
	}
	return true, files.Replace(file, now, 0o600)
}
