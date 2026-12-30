package explorer

import (
	"context"
	"errors"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/chtcngz/rihtim/internal/i18n"
)

// SQLTarget is a PostgreSQL a service's query may have run on.
type SQLTarget struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Database string `json:"database"` // "" where it is not known
}

// SQLTargets are the containers a query a service (from) wrote in its log may have run on: the one at the
// address in the log (jdbc:postgresql://host:port/database), else at the one the service is given, else
// every PostgreSQL of its workspace.
func (m *Manager) SQLTargets(ctx context.Context, from Target, address string) ([]SQLTarget, error) {
	eng, err := m.Engine()
	if err != nil {
		return nil, err
	}
	host, port, database := postgresPlace(address)
	if host == "" && strings.Contains(address, "://") {
		return nil, errors.New(i18n.T("The query did not run on a PostgreSQL"))
	}
	if host == "" {
		for _, k := range envKeys(from) {
			if host, port, database = postgresPlace(from.Env[k]); host != "" {
				break
			}
		}
	}
	var near []neighbour
	at := ""
	for network, e := range from.Networks {
		if host != "" && (host == e.IP || slices.Contains(e.Aliases, host)) {
			host = "localhost"
		}
		for _, n := range m.siblings(ctx, eng, from, network, "postgres") {
			if slices.ContainsFunc(near, func(x neighbour) bool { return x.details.ID == n.details.ID }) {
				continue
			}
			near = append(near, n)
			on := n.details.Networks[network]
			if host != "" && (n.details.Name == host || on.IP == host || slices.Contains(on.Aliases, host)) {
				at = n.details.ID
			}
		}
	}
	if host != "" && at == "" && (host == "localhost" || strings.HasSuffix(host, ".internal") || net.ParseIP(host) != nil) {
		// A port of this computer: whichever container publishes it.
		list, err := eng.ContainersFilteredAPI(ctx, false, map[string][]string{"status": {"running"}})
		if err != nil {
			return nil, err
		}
		for _, c := range list {
			for _, p := range c.Ports {
				if p.Public == port && DetectType(m.providers, TargetOfListed(c)) == "postgres" {
					return []SQLTarget{{c.ID, c.Name, database}}, nil
				}
			}
		}
	}
	var out []SQLTarget
	for _, n := range near {
		if at == "" || n.details.ID == at {
			out = append(out, SQLTarget{n.details.ID, n.details.Name, database})
		}
	}
	// A name of the workspace that is no PostgreSQL may be a pooler in front of one; another server's is not.
	if host != "" && at == "" && strings.ContainsAny(host, ".:") || len(out) == 0 {
		if host == "" {
			return nil, errors.New(i18n.T("No PostgreSQL of this workspace runs"))
		}
		return nil, errors.New(i18n.F("The query ran on %s, which is no running PostgreSQL of this workspace", host))
	}
	return out, nil
}

// postgresPlace reads the first PostgreSQL address in s.
func postgresPlace(s string) (host string, port int, database string) {
	raw := postgresURL.FindString(s)
	if raw == "" {
		return "", 0, ""
	}
	_, rest, _ := strings.Cut(strings.TrimRight(raw, ",;)]}"), "://")
	rest, _, _ = strings.Cut(rest, "?")
	server, database, _ := strings.Cut(rest, "/")
	server = server[strings.LastIndex(server, "@")+1:]
	server, _, _ = strings.Cut(server, ",")
	host, p, err := net.SplitHostPort(server)
	if err != nil {
		host = strings.Trim(server, "[]")
	}
	if port, err = strconv.Atoi(p); err != nil {
		port = 5432
	}
	if d, err := url.PathUnescape(database); err == nil {
		database = d
	}
	if host == "127.0.0.1" || host == "::1" {
		host = "localhost"
	}
	return host, port, database
}
