package lab

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/stack"
	"github.com/chtcngz/rihtim/internal/state"
)

// RouteEnvironment writes only a temporary IDE launch file. A running client must
// be relaunched to consume it. No Compose or persistent IDE config is changed.
func RouteEnvironment(c *config.Config, st state.State, source, target string, port, proxy int) (string, error) {
	svc := c.Service(source)
	if !c.IsCompose() || svc == nil || svc.Name != source || source == target {
		return "", errors.New("select a Compose client service")
	}
	docker := svc.Env.With(st.Env[source])
	ide := stack.IDEValues(c, st, svc)
	refs := c.HostEnvRefs(svc, docker)
	counts := map[string]int{}
	for _, r := range refs {
		counts[r.Key]++
		if r.PortKey != "" {
			counts[r.PortKey]++
		}
	}
	changes := map[string]string{}
	for _, r := range refs {
		if r.Service != target || c.HostAddress(target, r.Port) != port {
			continue
		}
		if counts[r.Key] != 1 || r.SamePort || r.PortKey != "" && counts[r.PortKey] != 1 {
			return "", errors.New("ambiguous connection variable or fixed port")
		}
		if _, ok := svc.HostEnv.Get(r.Key); ok {
			return "", errors.New("explicit host_env would override the test route")
		}
		value, _ := docker.Get(r.Key)
		addr := fmt.Sprintf("127.0.0.1:%d", proxy)
		if r.PortKey != "" {
			if _, ok := svc.HostEnv.Get(r.PortKey); ok {
				return "", errors.New("explicit host port override")
			}
			changes[r.PortKey] = strconv.Itoa(proxy)
			addr = "127.0.0.1"
		}
		changes[r.Key] = value[:r.Start] + addr + value[r.End:]
	}
	if len(changes) == 0 {
		return "", errors.New("no unambiguous reference to this published port in the selected service")
	}
	pairs := ide.With(changes)
	text := stack.FormatEnv(pairs, "\n") + "\n"
	check, err := config.ParseDotenvPairs(strings.NewReader(text))
	if err != nil || !slices.Equal(check, pairs) {
		return "", errors.New("IDE environment cannot be represented losslessly as dotenv")
	}
	file, err := os.CreateTemp("", "rihtim-chaos-*.env")
	if err != nil {
		return "", err
	}
	_, e := file.WriteString(text)
	if err = errors.Join(e, file.Close()); err != nil {
		os.Remove(file.Name())
		return "", err
	}
	return file.Name(), nil
}
