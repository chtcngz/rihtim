package stack

import (
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/generate"
	"github.com/chtcngz/rihtim/internal/state"
)

// HostPorts are the ports of this computer a workspace's services publish (those its profiles and
// switches leave on), each with the service that takes it, and the workspace's compose project.
func HostPorts(root string) (project string, ports map[int]string, err error) {
	c, err := config.Load(root)
	if err != nil {
		return "", nil, err
	}
	st, err := state.NewStore(root).Load()
	if err != nil {
		return "", nil, err
	}
	text, _, err := generate.Compose(c, st, "", "")
	if err != nil {
		return c.Project, nil, err
	}
	ports, err = composePorts(text)
	return c.Project, ports, err
}

// composePorts reads the host ports out of a compose file: short syntax ("8080:80",
// "127.0.0.1:5432:5432/tcp", "8000-8002:8000-8002") and long syntax (published:). A port with no
// host side is published at random and cannot clash.
func composePorts(text string) (map[int]string, error) {
	var doc struct {
		Services map[string]struct {
			Ports []any `yaml:"ports"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
		return nil, err
	}
	out := map[int]string{}
	for name, svc := range doc.Services {
		for _, p := range svc.Ports {
			var published string
			switch v := p.(type) {
			case string:
				spec, _, _ := strings.Cut(v, "/")
				parts := strings.Split(spec, ":")
				switch {
				case len(parts) >= 3:
					published = parts[len(parts)-2]
				case len(parts) == 2:
					published = parts[0]
				}
			case int:
				// a bare container port: published at random
			case map[string]any:
				published = fmt.Sprint(v["published"])
			}
			for _, port := range portRange(published) {
				out[port] = name
			}
		}
	}
	return out, nil
}

func portRange(s string) []int {
	s = strings.Trim(strings.TrimSpace(s), `"`)
	if s == "" || s == "<nil>" {
		return nil
	}
	lo, hi, isRange := strings.Cut(s, "-")
	a, err := strconv.Atoi(lo)
	if err != nil || a <= 0 {
		return nil
	}
	b := a
	if isRange {
		if b, err = strconv.Atoi(hi); err != nil || b < a || b-a > 1000 {
			return []int{a}
		}
	}
	var out []int
	for p := a; p <= b; p++ {
		out = append(out, p)
	}
	return out
}

// StopAll stops the workspace's containers and keeps them: they start again as they were.
func (s *Stack) StopAll(ctx context.Context, out io.Writer) error {
	c, st, err := s.Load()
	if err != nil {
		return err
	}
	return s.compose(ctx, c, st, out, "stop")
}
