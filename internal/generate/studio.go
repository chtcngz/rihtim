package generate

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	_ "embed"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/state"
	"gopkg.in/yaml.v3"
)

const StudioAgent = "rihtim-studio-agent"
const StudioTrace = "rihtim-studio-jaeger"

// studioRoutesFile is where the switch reads the rules (StudioPlan.Routes), in its state directory.
const studioRoutesFile = "studio"

//go:embed studio-agent.cjs
var agentSource string

type StudioRule struct {
	ReplacePath, AddPrefix                          string
	Compress                                        bool
	Name, Host, Path, Method, Header, Value         string
	Target, Mode, Secondary, Entry, Origin, Chain   string
	Priority, Percent, Rate, Delay, Status, Seconds int
	Strip, TLS, Disabled                            bool
	Body                                            string
}

type StudioPolicy struct {
	RevisionID    int64
	Rules         []StudioRule
	Trace, Access bool
	CertVersion   int64
}

type StudioStore struct {
	Revision int64
	Current  StudioPolicy
	History  []StudioPolicy
}

// Next is the store with policy in effect and what was before in its history, the last ten.
func (s StudioStore) Next(policy StudioPolicy) StudioStore {
	revision := max(time.Now().UnixMilli(), s.Revision+1)
	// Kept with the policy, so that the history can say when it was applied.
	policy.RevisionID = revision
	history := append([]StudioPolicy{s.Current}, s.History...)
	return StudioStore{Revision: revision, Current: policy, History: history[:min(len(history), 10)]}
}

func StudioPath(c *config.Config) string { return filepath.Join(c.HomeDir(), state.Dir, "studio.json") }

func ReadStudio(c *config.Config) (StudioStore, error) {
	var s StudioStore
	b, err := os.ReadFile(StudioPath(c))
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if err = json.Unmarshal(b, &s); err != nil {
		return StudioStore{}, fmt.Errorf("%s: %w", StudioPath(c), err)
	}
	return s, nil
}

func (p StudioPolicy) Helpers() []string {
	var names []string
	if p.Trace {
		names = append(names, StudioTrace)
	}
	for _, r := range p.Rules {
		if !r.Disabled && (r.Mode == "mock" || r.Mode == "chaos" || r.Mode == "inspect") {
			names = append(names, StudioAgent)
			break
		}
	}
	return names
}

type studioMap = map[string]any
type studioEndpoint struct {
	Rule     StudioRule
	Port     int
	Upstream string
	// Where the switch sends the service's requests while it runs on the developer's machine.
	Local   string `json:",omitempty"`
	Expires int64
}
type StudioPlan struct {
	// The rules as Traefik's dynamic configuration, to be read.
	Dynamic string
	// The same for the switch, which writes them among the gateway's routes (studioRoutes).
	Routes   string
	Agents   []studioEndpoint
	Warnings []string
	Domains  []string
}

var studioName = regexp.MustCompile("^[a-z][a-z0-9-]{0,39}$")
var studioHeader = regexp.MustCompile("^[A-Za-z0-9-]+$")
var studioDomain = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9.-]{0,251}$")
var studioMW = regexp.MustCompile("^[A-Za-z0-9_.-]+@(file|docker)$")

var traefikV2Tag = regexp.MustCompile("^v?2([.-].*)?$")

// traefikV2 tells whether a gateway's image is Traefik v2, by its tag.
func traefikV2(image string) bool {
	image, _, _ = strings.Cut(image, "@")
	_, tag, _ := strings.Cut(image[strings.LastIndex(image, "/")+1:], ":")
	return traefikV2Tag.MatchString(tag)
}

func StudioCompile(c *config.Config, plan TraefikPlan, p StudioPolicy) (StudioPlan, error) {
	var o StudioPlan
	if len(p.Rules) > 64 {
		return o, errors.New("maximum 64 Studio routes")
	}
	for _, helper := range p.Helpers() {
		if c.Service(helper) != nil {
			return o, fmt.Errorf("reserved service %s already exists", helper)
		}
	}
	header := "Header"
	if traefikV2(c.Gateway.Image) {
		header = "Headers"
	}
	routers, services, mw := studioMap{}, studioMap{}, studioMap{}
	doc := studioMap{"http": studioMap{"routers": routers, "services": services, "middlewares": mw}}
	keys := map[string]bool{}
	follow := map[string]bool{}
	seen := map[string]bool{}
	type matcher struct {
		entry string
		r     StudioRule
	}
	var active []matcher
	for i, r := range p.Rules {
		if !studioName.MatchString(r.Name) || seen[r.Name] {
			return o, fmt.Errorf("invalid or duplicate route name: %q", r.Name)
		}
		seen[r.Name] = true
		if r.Disabled {
			continue
		}
		name := fmt.Sprintf("studio-%s-%d", r.Name, p.RevisionID)
		if !strings.HasPrefix(r.Path, "/") || strings.ContainsAny(r.Path, "\x60?#\r\n") || len(r.Path) > 512 || r.Priority < 1 || r.Priority > 1000000 {
			return o, fmt.Errorf("%s: invalid path or priority", name)
		}
		entry := r.Entry
		if entry == "" {
			entry = plan.EntryPoint
		}
		if entry == APIEntryPoint || childMap(plan.Static, "entryPoints")[entry] == nil {
			return o, fmt.Errorf("%s: unknown or reserved entry point %s", name, entry)
		}
		rule := "PathPrefix(\x60" + r.Path + "\x60)"
		if r.Host != "" {
			if !studioDomain.MatchString(r.Host) {
				return o, fmt.Errorf("%s: invalid host", name)
			}
			rule += " && Host(\x60" + strings.ToLower(r.Host) + "\x60)"
		}
		if r.Method != "" {
			if !studioHeader.MatchString(r.Method) {
				return o, fmt.Errorf("%s: invalid method", name)
			}
			method := strings.ToUpper(r.Method)
			match := "Method(\x60" + method + "\x60)"
			if r.Origin != "" && method != "OPTIONS" {
				// The browser asks with OPTIONS first: only the preflight of this method is taken.
				match = "(" + match + " || (Method(\x60OPTIONS\x60) && " + header + "(\x60Access-Control-Request-Method\x60, \x60" + method + "\x60)))"
			}
			rule += " && " + match
		}
		if r.Header != "" {
			if !studioHeader.MatchString(r.Header) || strings.ContainsAny(r.Value, "\x60\r\n") || r.Value == "" {
				return o, fmt.Errorf("%s: invalid header matcher", name)
			}
			rule += " && " + header + "(\x60" + strings.ToLower(r.Header) + "\x60,\x60" + r.Value + "\x60)"
			if r.Origin != "" {
				o.Warnings = append(o.Warnings, i18n.F("%s: a browser's CORS preflight does not carry %s, so this route does not answer it", name, r.Header))
			}
		}
		key := fmt.Sprintf("%s %t %s", entry, r.TLS, rule)
		if keys[key] {
			return o, fmt.Errorf("%s: duplicate matcher", name)
		}
		keys[key] = true
		for _, prev := range active {
			a := prev.r
			if prev.entry != entry || a.TLS != r.TLS || (r.Host != "" && a.Host != "" && !strings.EqualFold(r.Host, a.Host)) ||
				(r.Method != "" && a.Method != "" && !strings.EqualFold(r.Method, a.Method)) ||
				(r.Header != "" && strings.EqualFold(a.Header, r.Header) && a.Value != r.Value) {
				continue
			}
			if strings.HasPrefix(r.Path, a.Path) || strings.HasPrefix(a.Path, r.Path) {
				if r.Priority == a.Priority {
					return o, fmt.Errorf("overlapping routes %s and %s need different priorities", a.Name, r.Name)
				}
				o.Warnings = append(o.Warnings, fmt.Sprintf("%s (%d) ↔ %s (%d)", a.Name, a.Priority, r.Name, r.Priority))
			}
		}
		active = append(active, matcher{entry, r})
		for _, svc := range c.Services {
			if svc.Route != "" && (strings.HasPrefix(svc.Route, r.Path) || strings.HasPrefix(r.Path, svc.Route)) {
				o.Warnings = append(o.Warnings, fmt.Sprintf("%s ↔ %s (%s), priority %d", name, svc.Name, svc.Route, r.Priority))
			}
		}
		router := studioMap{"rule": rule, "entryPoints": []string{entry}, "priority": r.Priority, "service": name}
		routers["studio-"+r.Name] = router
		if r.TLS {
			router["tls"] = studioMap{}
			host := strings.ToLower(r.Host)
			if host == "localhost" || strings.HasSuffix(host, ".localhost") {
				o.Domains = append(o.Domains, host)
			}
		}
		var chain []string
		if r.Strip && r.Path != "/" {
			mw[name+"-strip"] = studioMap{"stripPrefix": studioMap{"prefixes": []string{r.Path}}}
			chain = append(chain, name+"-strip")
		}
		if r.ReplacePath != "" {
			if !strings.HasPrefix(r.ReplacePath, "/") || strings.ContainsAny(r.ReplacePath, "?#\r\n") {
				return o, fmt.Errorf("%s: invalid replacement path", name)
			}
			mw[name+"-replace"] = studioMap{"replacePath": studioMap{"path": r.ReplacePath}}
			chain = append(chain, name+"-replace")
		}
		if r.AddPrefix != "" {
			if !strings.HasPrefix(r.AddPrefix, "/") || strings.ContainsAny(r.AddPrefix, "?#\r\n") {
				return o, fmt.Errorf("%s: invalid prefix", name)
			}
			mw[name+"-add"] = studioMap{"addPrefix": studioMap{"prefix": r.AddPrefix}}
			chain = append(chain, name+"-add")
		}
		if r.Compress {
			mw[name+"-compress"] = studioMap{"compress": studioMap{}}
			chain = append(chain, name+"-compress")
		}
		if r.Origin != "" {
			u, err := url.Parse(r.Origin)
			if err != nil || u.User != nil || u.Host == "" || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "http" && u.Scheme != "https") {
				return o, fmt.Errorf("%s: invalid CORS origin", name)
			}
			mw[name+"-cors"] = studioMap{"headers": studioMap{"accessControlAllowOriginList": []string{r.Origin}, "accessControlAllowMethods": []string{"GET", "HEAD", "POST", "PUT", "DELETE", "PATCH", "OPTIONS"}, "accessControlAllowHeaders": []string{"Content-Type", "Authorization", "X-Debug"}, "addVaryHeader": true}}
			chain = append(chain, name+"-cors")
		}
		if r.Rate < 0 || r.Rate > 100000 {
			return o, fmt.Errorf("%s: invalid rate", name)
		}
		if r.Rate > 0 {
			mw[name+"-rate"] = studioMap{"rateLimit": studioMap{"average": r.Rate, "burst": r.Rate}}
			chain = append(chain, name+"-rate")
		}
		for _, m := range strings.Fields(r.Chain) {
			if !studioMW.MatchString(m) {
				return o, fmt.Errorf("%s: expected middleware@file or middleware@docker", name)
			}
			chain = append(chain, m)
		}
		if len(chain) > 0 {
			router["middlewares"] = chain
		}
		target := c.Service(r.Target)
		upstream := ""
		if r.Mode != "mock" {
			if target == nil || target.Port < 1 || target.Name == c.GatewayName() {
				return o, fmt.Errorf("%s: select an HTTP service with a port", name)
			}
			upstream = fmt.Sprintf("http://%s:%d", target.Name, target.Port)
		}
		switch r.Mode {
		case "docker":
			follow[target.Name] = true
		case "ide":
			if target.LocalPort < 1 {
				return o, fmt.Errorf("%s: missing local_port", name)
			}
			upstream = hostURL(target)
		case "split", "mirror":
			alt := c.Service(r.Secondary)
			if alt == nil || alt.Port < 1 || alt == target || alt.Name == c.GatewayName() || r.Percent < 1 || r.Percent > 99 {
				return o, fmt.Errorf("%s: select two distinct targets and 1–99%%", name)
			}
			services[name+"-a"] = studioLB(upstream)
			services[name+"-b"] = studioLB(fmt.Sprintf("http://%s:%d", alt.Name, alt.Port))
			follow[target.Name], follow[alt.Name] = true, true
			if r.Mode == "split" {
				services[name] = studioMap{"weighted": studioMap{"services": []studioMap{{"name": name + "-a", "weight": 100 - r.Percent}, {"name": name + "-b", "weight": r.Percent}}}}
			} else {
				if r.Method != "GET" && r.Method != "HEAD" {
					return o, fmt.Errorf("%s: mirror GET or HEAD only", name)
				}
				services[name] = studioMap{"mirroring": studioMap{"service": name + "-a", "mirrors": []studioMap{{"name": name + "-b", "percent": r.Percent}}}}
			}
			continue
		case "inspect", "mock", "chaos":
			if r.Seconds < 1 || r.Seconds > 3600 || r.Delay < 0 || r.Delay > 30000 || r.Percent < 0 || r.Percent > 100 || len(r.Body) > 16384 {
				return o, fmt.Errorf("%s: invalid simulation limits", name)
			}
			if r.Mode != "inspect" && (r.Status < 200 || r.Status > 599) {
				return o, fmt.Errorf("%s: invalid HTTP status", name)
			}
			port := 8100 + i
			local := ""
			if r.Mode != "mock" && target.Switch {
				local = hostURL(target)
			}
			o.Agents = append(o.Agents, studioEndpoint{Rule: r, Port: port, Upstream: upstream, Local: local, Expires: p.RevisionID/1000 + int64(r.Seconds)})
			upstream = fmt.Sprintf("http://%s:%d", StudioAgent, port)
		default:
			return o, fmt.Errorf("%s: unknown mode", name)
		}
		services[name] = studioLB(upstream)
	}
	if len(routers) == 0 {
		return o, nil
	}
	if len(mw) == 0 {
		// Traefik refuses the whole file for an empty section.
		delete(doc["http"].(studioMap), "middlewares")
	}
	if len(o.Domains) > 0 {
		sort.Strings(o.Domains)
		doc["tls"] = studioMap{"certificates": []studioMap{{"certFile": traefikStaticDir + "/studio.crt", "keyFile": traefikStaticDir + "/studio.key"}}}
	}
	b, err := yaml.Marshal(doc)
	if err != nil {
		return o, err
	}
	o.Dynamic = string(b)
	o.Routes, err = studioRoutes(c, doc, o.Agents, follow)
	return o, err
}

func hostURL(s *config.Service) string {
	return fmt.Sprintf("http://host.docker.internal:%d", s.LocalPort)
}

// studioRoutes is doc for the switch (sync in switch.sh), a line an entry, so that a shell can work
// on it: "router <name>: <JSON>", "middleware ...", "service ..." and "tls <JSON>". A timed router
// ends with "# until <Unix time>": the switch retires it even when the app is closed.
// "follow <container's URL> <local port>" names a service the switch stops while it runs on the
// developer's machine: its URL is this machine then, as on the routes of rihtim.yaml.
func studioRoutes(c *config.Config, doc studioMap, timed []studioEndpoint, follow map[string]bool) (string, error) {
	var out strings.Builder
	for _, s := range c.Services {
		if follow[s.Name] && s.Switch {
			fmt.Fprintf(&out, "follow http://%s:%d %d\n", s.Name, s.Port, s.LocalPort)
		}
	}
	until := map[string]int64{}
	for _, agent := range timed {
		until["studio-"+agent.Rule.Name] = agent.Expires
	}
	for _, kind := range []string{"router", "middleware", "service"} {
		entries := childMap(doc["http"].(studioMap), kind+"s")
		names := make([]string, 0, len(entries))
		for name := range entries {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			raw, err := json.Marshal(entries[name])
			if err != nil {
				return "", err
			}
			fmt.Fprintf(&out, "%s %s: %s", kind, name, raw)
			if end := until[name]; kind == "router" && end > 0 {
				fmt.Fprintf(&out, " # until %d", end)
			}
			out.WriteString("\n")
		}
	}
	if tls := doc["tls"]; tls != nil {
		raw, err := json.Marshal(tls)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&out, "tls %s\n", raw)
	}
	return out.String(), nil
}

// StudioOffWarnings name the services rules send requests to that are off (a variant of another
// profile, say): there is no container to answer.
func StudioOffWarnings(c *config.Config, st state.State, p StudioPolicy) []string {
	var warnings []string
	for _, r := range p.Rules {
		if r.Disabled || r.Mode == "mock" || r.Mode == "ide" {
			continue
		}
		names := []string{r.Target}
		if r.Mode == "split" || r.Mode == "mirror" {
			names = append(names, r.Secondary)
		}
		for _, name := range names {
			if s := c.Service(name); s != nil && !Enabled(s, st) {
				warnings = append(warnings, i18n.F("%s: %s is off, so requests sent to it are not answered", r.Name, name))
			}
		}
	}
	return warnings
}

func studioLB(upstream string) studioMap {
	return studioMap{"loadBalancer": studioMap{"servers": []studioMap{{"url": upstream}}}}
}

func (p TraefikPlan) studioServices(c *config.Config, services studioMap) {
	if len(p.Studio.Agents) > 0 {
		dir := filepath.Join(FilesOf(c.HomeDir()).Dir, "studio")
		b, _ := json.Marshal(p.Studio.Agents)
		services[StudioAgent] = studioMap{"image": "node:22-bookworm-slim", "command": []string{"node", "/app/agent.cjs"}, "volumes": []any{bind(dir, "/app")}, "user": "1000:1000", "read_only": true, "extra_hosts": withHostGateway(nil), "cap_drop": []string{"ALL"}, "labels": studioMap{"dev.config": hash(agentSource + string(b)), "traefik.enable": "false", "rihtim.studio": "true"}}
	}
	if p.Policy.Trace {
		services[StudioTrace] = studioMap{"image": "jaegertracing/all-in-one:1.76.0", "ports": []string{"127.0.0.1::16686"}, "environment": studioMap{"COLLECTOR_OTLP_ENABLED": "true", "MEMORY_MAX_TRACES": "2000"}, "labels": studioMap{"traefik.enable": "false", "rihtim.studio": "true"}}
	}
}

// CheckStudio tells why policy cannot be applied to the workspace as it is.
func CheckStudio(c *config.Config, policy StudioPolicy) error {
	plan, err := BaseTraefik(c)
	if err != nil {
		return err
	}
	if policy.Access {
		if err := studioAccess(&plan); err != nil {
			return err
		}
	}
	if policy.Trace {
		if err := studioTracing(c, &plan); err != nil {
			return err
		}
	}
	_, err = StudioCompile(c, plan, policy)
	return err
}

// studioAccess has the gateway write its access log as JSON to its output.
func studioAccess(plan *TraefikPlan) error {
	logs := childMap(plan.Static, "accessLog")
	if f, _ := getCI(logs, "filePath").(string); f != "" {
		return errors.New("existing accessLog.filePath: remove it explicitly before enabling stdout")
	}
	deleteCI(logs, "format")
	logs["format"] = "json"
	return nil
}

func studioTracing(c *config.Config, plan *TraefikPlan) error {
	if getCI(plan.Static, "tracing") != nil {
		return errors.New("gateway already has tracing configured")
	}
	if traefikV2(c.Gateway.Image) {
		return errors.New("tracing to Jaeger needs Traefik v3")
	}
	if c.Service(StudioTrace) != nil {
		return fmt.Errorf("reserved service %s already exists", StudioTrace)
	}
	plan.Static["tracing"] = studioMap{"serviceName": c.Project + "-gateway", "sampleRate": 1.0, "otlp": studioMap{"http": studioMap{"endpoint": "http://" + StudioTrace + ":4318/v1/traces"}}}
	return nil
}

// prepareStudio adds the saved Studio settings to the plan. They were right when they were saved;
// what no longer fits rihtim.yaml (a service renamed since) is left out with a warning, so that it
// never keeps the workspace from starting. plan.Policy is what is in effect.
func prepareStudio(c *config.Config, plan *TraefikPlan) {
	leftOut := func(what string, err error) {
		plan.Warnings = append(plan.Warnings, fmt.Sprintf("Traefik Studio: %s left out: %v", what, err))
	}
	store, err := ReadStudio(c)
	if err != nil {
		leftOut("settings", err)
		return
	}
	if store.Revision == 0 {
		return
	}
	policy := store.Current
	policy.RevisionID = store.Revision
	policy.Rules = append([]StudioRule{}, policy.Rules...)
	if policy.Access {
		if err := studioAccess(plan); err != nil {
			leftOut("JSON access log", err)
			policy.Access = false
		}
	}
	if policy.Trace {
		if err := studioTracing(c, plan); err != nil {
			leftOut("tracing", err)
			policy.Trace = false
		}
	}
	compiled, err := StudioCompile(c, *plan, policy)
	if err != nil {
		// Rule by rule: turned off, not removed, since a rule's place gives its port.
		rules := policy.Rules
		for i := range rules {
			policy.Rules = rules[:i+1]
			if _, err := StudioCompile(c, *plan, policy); err != nil {
				leftOut("route "+rules[i].Name, err)
				rules[i].Disabled = true
			}
		}
		policy.Rules = rules
		if compiled, err = StudioCompile(c, *plan, policy); err != nil {
			// Not even turned off: a name twice, or too many. Only an edited file has that.
			leftOut("every route", err)
			policy.Rules, compiled = nil, StudioPlan{}
		}
	}
	plan.Policy, plan.Studio = policy, compiled
}

func writeStudio(c *config.Config, plan TraefikPlan, written map[string]string) error {
	files := FilesOf(c.HomeDir())
	if len(plan.Studio.Domains) > 0 {
		if err := studioCertificate(filepath.Dir(files.Traefik), plan.Studio.Domains, plan.Policy.CertVersion); err != nil {
			return err
		}
	}
	if len(plan.Studio.Agents) > 0 {
		dir := filepath.Join(files.Dir, "studio")
		b, err := json.Marshal(plan.Studio.Agents)
		if err != nil {
			return err
		}
		written[filepath.Join(dir, "agent.cjs")] = agentSource
		written[filepath.Join(dir, "rules.json")] = string(b)
	}
	path := filepath.Join(c.HomeDir(), state.Dir, state.SwitchDir, studioRoutesFile)
	if plan.Studio.Routes != "" {
		written[path] = plan.Studio.Routes
	} else if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// Studio certificates are local development certificates. Never install a trust root.
func studioCertificate(dir string, names []string, version int64) error {
	cert, key := filepath.Join(dir, "studio.crt"), filepath.Join(dir, "studio.key")
	if old, _ := os.ReadFile(cert); len(old) > 0 {
		if block, _ := pem.Decode(old); block != nil {
			if x, err := x509.ParseCertificate(block.Bytes); err == nil && strings.Join(x.DNSNames, ",") == strings.Join(names, ",") && x.Subject.SerialNumber == fmt.Sprint(version) && time.Until(x.NotAfter) > 24*time.Hour {
				if _, err := tls.LoadX509KeyPair(cert, key); err == nil {
					return nil
				}
			}
		}
	}
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return err
	}
	x := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: names[0], SerialNumber: fmt.Sprint(version)}, DNSNames: names, NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(90 * 24 * time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, x, x, &k.PublicKey, k)
	if err != nil {
		return err
	}
	kb, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	if err = os.WriteFile(key, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: kb}), 0600); err != nil {
		return err
	}
	return os.WriteFile(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0644)
}
