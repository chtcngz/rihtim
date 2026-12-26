package explorer

import (
	"context"
	"regexp"
	"slices"
	"sort"
)

// The other services of a target's workspace that datacc opens too.

// role is what a container of a service's image runs, as its command line tells.
type role int

const (
	roleServer role = iota
	roleUnknown
	roleClient // a job or a worker that uses the image for its client tools
)

type neighbour struct {
	kind    string
	role    role
	details Target
}

// What starts each kind's server, and what its client tools are called.
var serverCommands = map[string]*regexp.Regexp{
	"postgres": regexp.MustCompile(`docker-entrypoint\.sh -|(^|[\s/"'])(postgres|patroni)($|[\s"'])|/postgresql(-repmgr)?/run\.sh`),
	"redis":    regexp.MustCompile(`docker-entrypoint\.sh -|(redis|valkey|keydb)-server|dragonfly|/(redis|valkey)/run\.sh|redis-stack|/entrypoint\.sh$`),
	"kafka":    regexp.MustCompile(`/docker/run($|[\s"'])|kafka-server-start|kafka\.Kafka|/kafka/run\.sh|start-kafka|redpanda|kafka_run\.sh`),
	"nats":     regexp.MustCompile(`docker-entrypoint\.sh -|nats-server`),
}
var clientCommands = map[string]*regexp.Regexp{
	"postgres": regexp.MustCompile(`\b(psql|pgbench|pg_(dump|dumpall|restore|basebackup|isready))\b`),
	"redis":    regexp.MustCompile(`\b(redis|valkey|keydb)-(cli|benchmark)\b`),
	"kafka":    regexp.MustCompile(`\bkafka-(topics|console-consumer|console-producer|consumer-groups|configs|acls|producer-perf-test|consumer-perf-test|broker-api-versions)\b`),
}

// roleOf tells a server from a container that only shares its image: whichever of the two is named first
// in its command line.
func roleOf(kind, command string) role {
	first := func(re *regexp.Regexp) int {
		if re != nil {
			if at := re.FindStringIndex(command); at != nil {
				return at[0]
			}
		}
		return -1
	}
	server, client := first(serverCommands[kind]), first(clientCommands[kind])
	switch {
	case server >= 0 && (client < 0 || server < client):
		return roleServer
	case client >= 0:
		return roleClient
	}
	return roleUnknown
}

// siblings are the running services of the target's workspace (its compose project, else its network)
// on the network given, of one kind or of all (""): the servers first, then by name. A container that
// only uses the image's client tools is left out.
func (m *Manager) siblings(ctx context.Context, eng Engine, target Target, network, only string) []neighbour {
	var filters map[string][]string
	if proj := target.Labels["com.docker.compose.project"]; proj != "" {
		filters = map[string][]string{"label": {"com.docker.compose.project=" + proj}}
	} else if network != "bridge" {
		filters = map[string][]string{"network": {network}}
	} else {
		return nil
	}
	list, err := eng.ContainersFilteredAPI(ctx, false, filters)
	if err != nil {
		return nil
	}
	var out []neighbour
	for _, ct := range list {
		if ct.ID == target.ID || ct.State != "running" {
			continue
		}
		kind := DetectType(m.providers, TargetOfListed(ct))
		if kind == "" || only != "" && kind != only {
			continue
		}
		details, err := eng.ContainerDetailsAPI(ctx, ct.ID)
		if err != nil || !details.Running {
			continue
		}
		if _, on := details.Networks[network]; !on {
			continue
		}
		// The listed container told its image and ports; its environment may say otherwise.
		if DetectType(m.providers, details) != kind {
			continue
		}
		if r := roleOf(kind, commandLine(details)); r != roleClient {
			out = append(out, neighbour{kind, r, details})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].role != out[j].role {
			return out[i].role < out[j].role
		}
		return out[i].details.Name < out[j].details.Name
	})
	return out
}

// Siblings are the ids of the containers a click on another kind of service in a session's datacc may lead
// to, the one datacc is connected to (host, "" for none) first. None where the session's service is
// of that kind, or where datacc was connected by hand to a server that is not of its workspace: datacc
// shows those itself.
func (m *Manager) Siblings(ctx context.Context, id, kind, host string) []string {
	m.mu.Lock()
	s := m.sessions[id]
	var eng Engine
	var target Target
	var network string
	if s != nil {
		eng, target, network = s.eng, s.target, s.network
	}
	m.mu.Unlock()
	if s == nil || target.ID == "" || kind == "" || kind == s.info.Type {
		return nil
	}
	var ids []string
	found := host == ""
	for _, sib := range m.siblings(ctx, eng, target, network, kind) {
		if sib.details.Name == host || slices.Contains(sib.details.Networks[network].Aliases, host) {
			found = true
			ids = append([]string{sib.details.ID}, ids...)
			continue
		}
		ids = append(ids, sib.details.ID)
	}
	if !found {
		return nil
	}
	return ids
}
