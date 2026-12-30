package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Local is what the Switch tab set for a service, where it is not as rihtim.yaml has it: the tab never
// writes into rihtim.yaml or the project's files. What is not given here is rihtim.yaml's word, so an
// edit of that file by hand still counts.
type Local struct {
	Switch *bool `json:"switch,omitempty"`
	// local_port; 0: none, the default one.
	Port *int `json:"port,omitempty"`
	// Variables of host_env; null: rihtim.yaml has it, and it is taken out.
	Env map[string]*string `json:"env,omitempty"`
}

// Empty: nothing differs from rihtim.yaml.
func (l Local) Empty() bool { return l.Switch == nil && l.Port == nil && len(l.Env) == 0 }

// ReadLocal is only that part of the state of the workspace at root, by service: config reads it over
// rihtim.yaml.
func ReadLocal(root string) (map[string]Local, error) {
	path := filepath.Join(root, Dir, fileName)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if blank(data) {
		return nil, nil
	}
	var st struct {
		Local map[string]Local `json:"local"`
	}
	if err := json.Unmarshal(data, &st); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return st.Local, nil
}
