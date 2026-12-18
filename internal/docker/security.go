package docker

import (
	"fmt"
	"strings"

	"github.com/chtcngz/rihtim/internal/i18n"
)

var sensitivePorts = map[int]string{
	1433:  "MSSQL",
	1521:  "Oracle DB",
	2375:  "Docker API",
	3306:  "MySQL",
	5432:  "PostgreSQL",
	5433:  "PostgreSQL",
	5672:  "RabbitMQ",
	6379:  "Redis",
	9092:  "Kafka",
	9200:  "Elasticsearch",
	11211: "Memcached",
	27017: "MongoDB",
	33060: "MySQL X",
}

// AuditContainerSecurity inspects running containers for root user execution, privileged mode,
// and unnecessary 0.0.0.0/:: host port bindings.
func AuditContainerSecurity(inspects []ContainerInspectSummary) []SecurityFinding {
	findings := []SecurityFinding{}
	for _, ins := range inspects {
		if !ins.Running {
			continue
		}
		if ins.Privileged {
			findings = append(findings, SecurityFinding{
				Severity:      "high",
				Category:      "privileged",
				ContainerID:   ins.ID,
				ContainerName: ins.Name,
				Project:       ins.Project,
				Detail:        i18n.T("Running in privileged mode (--privileged)"),
			})
		}
		if isRootUser(ins.User) {
			findings = append(findings, SecurityFinding{
				Severity:      "warn",
				Category:      "root",
				ContainerID:   ins.ID,
				ContainerName: ins.Name,
				Project:       ins.Project,
				Detail:        i18n.T("Running as root user (UID 0)"),
			})
		}
		isGateway := strings.EqualFold(ins.Service, "gateway") ||
			strings.Contains(strings.ToLower(ins.Name), "traefik") ||
			strings.Contains(strings.ToLower(ins.Name), "caddy")
		seenPorts := map[string]bool{}
		for _, p := range ins.Ports {
			if p.Public <= 0 {
				continue
			}
			host := strings.TrimSpace(p.Host)
			if host != "" && host != "0.0.0.0" && host != "::" {
				continue
			}
			if isGateway && (p.Public == 80 || p.Public == 443) {
				continue
			}
			key := fmt.Sprintf("%d/%s", p.Public, p.Protocol)
			if seenPorts[key] {
				continue
			}
			seenPorts[key] = true
			if svcLabel, sens := sensitivePorts[p.Public]; sens {
				findings = append(findings, SecurityFinding{
					Severity:      "high",
					Category:      "public-port",
					ContainerID:   ins.ID,
					ContainerName: ins.Name,
					Project:       ins.Project,
					Port:          p.Public,
					Detail:        i18n.F("%s port %d/%s exposed on 0.0.0.0", svcLabel, p.Public, p.Protocol),
				})
			} else {
				findings = append(findings, SecurityFinding{
					Severity:      "warn",
					Category:      "public-port",
					ContainerID:   ins.ID,
					ContainerName: ins.Name,
					Project:       ins.Project,
					Port:          p.Public,
					Detail:        i18n.F("Port %d/%s bound to 0.0.0.0 (consider 127.0.0.1)", p.Public, p.Protocol),
				})
			}
		}
	}
	return findings
}

func isRootUser(user string) bool {
	u := strings.TrimSpace(strings.ToLower(user))
	if u == "" || u == "0" || u == "root" {
		return true
	}
	return strings.HasPrefix(u, "0:") || strings.HasPrefix(u, "root:")
}
