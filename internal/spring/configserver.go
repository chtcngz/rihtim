package spring

import (
	"net/url"
	"slices"
	"strings"
)

// serverLogger is there in a program that is itself a config server.
const serverLogger = "org.springframework.cloud.config.server"

// ConfigServer is where a service takes settings from as it starts (Spring Cloud Config).
type ConfigServer struct {
	Uses  bool     `json:"uses"`
	At    []string `json:"at"`    // its addresses, without a login; none when they are not told
	Given int      `json:"given"` // the settings that came from it
	Lost  int      `json:"lost"`  // of those, the ones another value outranks
}

// Given is what the config server gave for a setting. A Secret's value is not told here.
type Given struct {
	Value  string `json:"value"`
	Masked bool   `json:"masked"`
	Secret bool   `json:"secret"`
	Name   string `json:"name"` // of the file it has it in
}

// The names of the sources that came from a config server: spring.config.import's, and those of the
// older bootstrap context, which has other sources too and names the config server's by their files.
const (
	importedFrom  = "configserver:"
	bootstrapped  = "bootstrapProperties-"
	bootstrapSign = "bootstrapProperties-configClient"
)

// markConfig tells the sources that came from a config server.
func markConfig(sources []source) {
	cloud := slices.ContainsFunc(sources, func(x source) bool { return x.name == bootstrapSign })
	for i := range sources {
		name := sources[i].name
		rest, older := strings.CutPrefix(name, bootstrapped)
		switch {
		case strings.HasPrefix(rest, importedFrom):
			sources[i].config = true
		case older && cloud && name != bootstrapSign:
			// Those of Kubernetes, Vault and Consul stand beside them.
			sources[i].config = !slices.ContainsFunc([]string{"configmap.", "secret.", "secret/", "config/"}, func(p string) bool { return strings.HasPrefix(rest, p) })
		}
	}
}

// configFile is the file a config server's source is named after.
func configFile(name string) string {
	name = strings.TrimPrefix(strings.TrimPrefix(name, bootstrapped), importedFrom)
	if m := inBrackets.FindStringSubmatch(name); m != nil {
		name = m[1]
	}
	name, _, _ = strings.Cut(name, " (document")
	name = strings.TrimRight(strings.ReplaceAll(name, `\`, "/"), "/")
	return name[strings.LastIndex(name, "/")+1:]
}

// configServer tells of the service's config server by its sources, also one that gave nothing.
func configServer(sources []source) ConfigServer {
	out := ConfigServer{At: []string{}}
	var uris []string
	off, bare := false, false
	uriOf, enabledTold := -1, false
	for i, x := range sources {
		out.Uses = out.Uses || x.config || x.name == "configClient" || x.name == bootstrapSign
		for _, p := range x.properties {
			key := p.key
			if at := strings.IndexByte(key, '['); at >= 0 {
				key = key[:at]
			}
			switch variable(key) {
			case "SPRINGCONFIGIMPORT":
				// Each file's own import counts, not only the strongest.
				for _, l := range strings.FieldsFunc(p.value, func(r rune) bool { return r == ',' || r == ';' }) {
					at, ok := strings.CutPrefix(strings.TrimPrefix(strings.TrimSpace(l), "optional:"), importedFrom)
					if !ok {
						continue
					}
					out.Uses = true
					if a := address(at); a == "" {
						bare = true
					} else if !slices.Contains(out.At, a) {
						out.At = append(out.At, a)
					}
				}
			case "SPRINGCLOUDCONFIGURI":
				out.Uses = true
				if uriOf < 0 || uriOf == i {
					for _, l := range strings.Split(p.value, ",") {
						if a := address(l); a != "" && !slices.Contains(uris, a) {
							uris = append(uris, a)
						}
					}
				}
				if uriOf < 0 {
					uriOf = i
				}
			case "SPRINGCLOUDCONFIGENABLED":
				off = off || !enabledTold && strings.EqualFold(p.value, "false")
				enabledTold = true
			}
		}
	}
	if len(out.At) == 0 || bare {
		for _, a := range uris {
			if !slices.Contains(out.At, a) {
				out.At = append(out.At, a)
			}
		}
	}
	if len(out.At) == 0 && bare && uriOf < 0 {
		out.At = append(out.At, "http://localhost:8888") // Spring Cloud's own default
	}
	if off {
		return ConfigServer{At: []string{}}
	}
	return out
}

// address is a config server's, without the login and the options that may be in it.
func address(text string) string {
	u, err := url.Parse(strings.TrimSpace(text))
	if err != nil || u.Host == "" {
		return ""
	}
	return strings.TrimSuffix(u.Scheme+"://"+u.Host+u.Path, "/")
}

// With adds what the container's own variables tell of it, where the service hides its values.
func (c ConfigServer) With(env map[string]string) ConfigServer {
	if len(c.At) > 0 {
		return c
	}
	x := source{name: "systemEnvironment"}
	for k, v := range env {
		x.properties = append(x.properties, property{k, v})
	}
	told := configServer([]source{x})
	c.Uses, c.At = c.Uses || told.Uses, told.At
	return c
}
