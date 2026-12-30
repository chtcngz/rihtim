package spring

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/chtcngz/rihtim/internal/i18n"
)

// Settings are a service's own (application.yml and what overrides it), as it runs with them.
type Settings struct {
	Open    bool            `json:"open"`  // it lists them
	Shown   bool            `json:"shown"` // with their values
	Cloud   bool            `json:"cloud"` // Spring Cloud is in it: a setting can change while it runs
	Live    bool            `json:"live"`  // and it takes such changes
	List    []Setting       `json:"list"`
	Changes []SettingChange `json:"changes"`
	Config  ConfigServer    `json:"config"`
}

// Setting is one of them. A Secret's value is not told here: Manager.Secret gives it.
type Setting struct {
	Key    string `json:"key"`
	Value  string `json:"value"`
	Masked bool   `json:"masked"` // by the service itself
	Secret bool   `json:"secret"`
	From   string `json:"from"`  // file | config | env | json | live | command | system | other
	Name   string `json:"name"`  // of the file or the variable
	Own    bool   `json:"own"`   // the application's, not Java's or the system's
	Live   bool   `json:"live"`  // may change while it runs
	Fixed  bool   `json:"fixed"` // not changed from here
	Above  bool   `json:"above"` // it outranks the variables: saving another value would do nothing
	Given  *Given `json:"given"` // by the config server, whether it counts or not
}

// SettingChange is a value given from here to the running service.
type SettingChange struct {
	Key    string `json:"key"`
	Value  string `json:"value"`
	Was    string `json:"was"`
	Undo   bool   `json:"undo"` // what it was is known
	Secret bool   `json:"secret"`
}

// masked is what Spring writes for a value it does not tell.
const masked = "******"

// The variables that let the settings' values be read, and be changed while the service runs.
const (
	ShowKey  = "MANAGEMENT_ENDPOINT_ENV_SHOW_VALUES"
	PostKey  = "MANAGEMENT_ENDPOINT_ENV_POST_ENABLED"
	RegexKey = "MANAGEMENT_ENDPOINT_ENV_POST_VALID_KEYS_REGEX"
	JSONKey  = "SPRING_APPLICATION_JSON"
	refresh  = "refresh" // the endpoint that makes the refresh scope's beans again
)

// liveKeys are the settings that may change while the service runs: the application's own. The
// frameworks read theirs as they start, and some of theirs run code of whoever changes them.
const liveKeys = `^(?!(spring|logging|management|server|eureka|encrypt|java|sun|jdk)\.)[A-Za-z][\w.\-\[\]]*$`

var (
	settingKey = regexp.MustCompile(`^[A-Za-z][\w.\-\[\]$]*$`)
	framework  = regexp.MustCompile(`^(?i)(spring|logging|management|server|eureka|encrypt|java|sun|jdk)\.`)
	secretKey  = regexp.MustCompile(`(?i)passw|passphrase|pwd|secret|token|credential|vcap_services|private|(^|[._\-])key$|api[._\-]?key|access[._\-]?key`)
	secretText = regexp.MustCompile(`(?i)passw(or)?d=|pwd=|secret=|token=|://[^/\s@:]*:[^/\s@]+@|-----BEGIN`)
	inBrackets = regexp.MustCompile(`\[([^\]]+)\]`)
	bound      = regexp.MustCompile(`^(SPRING|SERVER|LOGGING)_`) // a variable that is a setting of Spring Boot
	notInName  = regexp.MustCompile(`[^A-Z0-9]+`)
)

func canLive(key string) bool { return settingKey.MatchString(key) && !framework.MatchString(key) }

// Secretive: the setting is a password or the like, or has one in it.
func Secretive(key, value string) bool {
	return secretKey.MatchString(key) || secretText.MatchString(value)
}

// Showing lets the values of the settings be read; Changing lets the application's own change while it
// runs. env is what the container has.
func Showing(on bool) map[string]*string {
	if !on {
		return map[string]*string{ShowKey: nil}
	}
	always := "always"
	return map[string]*string{ShowKey: &always}
}

func Changing(on bool, env map[string]string) map[string]*string {
	list := slices.DeleteFunc(strings.Split(env[ExposeKey], ","), func(e string) bool { return e == refresh })
	if !on {
		exposed := strings.Join(list, ",")
		return map[string]*string{PostKey: nil, RegexKey: nil, ExposeKey: &exposed}
	}
	exposed, yes, regex := strings.Join(append(list, refresh), ","), "true", liveKeys
	if env[ExposeKey] == "*" {
		exposed = "*"
	}
	return map[string]*string{PostKey: &yes, RegexKey: &regex, ExposeKey: &exposed}
}

// Saved gives the settings kept for the service in its SPRING_APPLICATION_JSON.
func Saved(text string) (map[string]string, error) {
	out := map[string]string{}
	if strings.TrimSpace(text) == "" {
		return out, nil
	}
	var raw map[string]any
	d := json.NewDecoder(strings.NewReader(text))
	d.UseNumber()
	if err := d.Decode(&raw); err != nil {
		return nil, errors.New(i18n.F("%s is not readable as JSON", JSONKey))
	}
	flatten("", raw, out)
	return out, nil
}

func flatten(prefix string, v any, out map[string]string) {
	switch t := v.(type) {
	case map[string]any:
		for k, x := range t {
			if prefix != "" {
				k = prefix + "." + k
			}
			flatten(k, x, out)
		}
	case []any:
		if len(t) == 0 { // as Spring Boot reads it: it takes the place of a list below
			out[prefix] = ""
		}
		for i, x := range t {
			flatten(fmt.Sprintf("%s[%d]", prefix, i), x, out)
		}
	case nil:
		out[prefix] = ""
	default:
		out[prefix] = fmt.Sprint(t)
	}
}

// Save puts changes (nil: taken out) into the settings kept in text, and gives the new text, nil when
// none is left. It outranks files, variables and system properties, and names keys as they are.
func Save(text string, changes map[string]*string) (*string, error) {
	all, err := Saved(text)
	if err != nil {
		return nil, err
	}
	for k, v := range changes {
		if k == "" || strings.ContainsAny(k, " \t\r\n") {
			return nil, errors.New(i18n.F("%q is not the name of a setting", k))
		}
		if v == nil {
			delete(all, k)
		} else {
			all[k] = *v
		}
	}
	if len(all) == 0 {
		return nil, nil
	}
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	if err := e.Encode(all); err != nil {
		return nil, err
	}
	out := strings.TrimSpace(b.String())
	return &out, nil
}

// Settings reads the service's settings.
func (m *Manager) Settings(ctx context.Context, key string) (Settings, error) {
	s, ctx, done, err := m.known(ctx, key)
	defer done()
	if err != nil {
		return Settings{}, err
	}
	return s.settings(ctx)
}

// Secret is the value of a setting that is not shown by itself.
func (m *Manager) Secret(ctx context.Context, key, name string) (string, error) {
	s, ctx, done, err := m.known(ctx, key)
	defer done()
	if err != nil {
		return "", err
	}
	_, values, _, err := s.read(ctx)
	return values[name], err
}

// SetSetting gives the running service a value for one of its settings; undo: the one it had.
func (m *Manager) SetSetting(ctx context.Context, key, name, value string, undo bool) (Settings, error) {
	s, ctx, done, err := m.known(ctx, key)
	defer done()
	if err != nil {
		return Settings{}, err
	}
	if !canLive(name) {
		return Settings{}, errors.New(i18n.F("%q cannot change while the service runs", name))
	}
	now, values, _, err := s.read(ctx)
	if err != nil {
		return Settings{}, err
	}
	at := slices.IndexFunc(s.given, func(c SettingChange) bool { return c.Key == name })
	c := SettingChange{Key: name}
	if at >= 0 {
		c = s.given[at]
	} else if i := slices.IndexFunc(now.List, func(x Setting) bool { return x.Key == name }); i >= 0 && !now.List[i].Masked {
		c.Was, c.Undo = values[name], true
	}
	if undo {
		if !c.Undo {
			return Settings{}, errors.New(i18n.T("What it was is not known: it comes back when the service starts again"))
		}
		value = c.Was
	}
	code, _, err := s.client.call(ctx, s.at, http.MethodPost, "/env", map[string]string{"name": name, "value": value})
	switch {
	case err != nil:
		return Settings{}, err
	case code == http.StatusUnauthorized, code == http.StatusForbidden, code == http.StatusFound:
		return Settings{}, errors.New(i18n.T("The service's own security refuses the change: let POST requests to /actuator/env through in its Spring Security settings"))
	case code == http.StatusNotFound, code == http.StatusMethodNotAllowed:
		return Settings{}, errors.New(i18n.T("The service takes no changes of its settings while it runs"))
	case code/100 != 2:
		return Settings{}, answered(code)
	}
	if at >= 0 {
		s.given = slices.Delete(s.given, at, at+1)
	}
	if c.Value = value; !undo && (!c.Undo || c.Was != value) {
		c.Secret = Secretive(name, value) || Secretive(name, c.Was)
		s.given = append(s.given, c)
	}
	// What is in the refresh scope takes it now. Without that endpoint the rest has it still.
	_, _, _ = s.client.call(ctx, s.at, http.MethodPost, "/"+refresh, nil)
	return s.settings(ctx)
}

// known is the service of key, locked, once its Actuator was found.
func (m *Manager) known(ctx context.Context, key string) (*service, context.Context, func(), error) {
	s, ctx, done := m.service(ctx, key)
	s.mu.Lock()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	end := func() { cancel(); s.mu.Unlock(); done() }
	if s.client == nil || s.at == (endpoint{}) {
		return s, ctx, end, errors.New(i18n.T("The service is not read yet"))
	}
	return s, ctx, end, nil
}

func (s *service) settings(ctx context.Context) (Settings, error) {
	out, _, live, err := s.read(ctx)
	if err != nil {
		return out, err
	}
	// A program that started again in the meantime no longer has them.
	s.given = slices.DeleteFunc(s.given, func(c SettingChange) bool { return !live[c.Key] })
	for _, c := range s.given {
		if c.Secret {
			c.Value, c.Was = "", ""
		}
		out.Changes = append(out.Changes, c)
	}
	return out, nil
}

// read gives the settings, the values by key (the secret ones too), and which were given live.
func (s *service) read(ctx context.Context) (Settings, map[string]string, map[string]bool, error) {
	out := Settings{List: []Setting{}, Changes: []SettingChange{}}
	code, body, err := s.client.call(ctx, s.at, http.MethodGet, "/env", nil)
	if err != nil {
		return out, nil, nil, err
	}
	if code != http.StatusOK {
		return out, nil, nil, nil
	}
	sources, err := parseSources(body)
	if err != nil {
		return out, nil, nil, err
	}
	out.Open = true
	values, live := map[string]string{}, map[string]bool{}
	out.List, out.Config = list(sources, values), configServer(sources)
	for _, x := range out.List {
		if x.Given != nil {
			out.Config.Given++
			if x.From != "config" {
				out.Config.Lost++
			}
		}
	}
	for _, x := range sources {
		for _, p := range x.properties {
			out.Shown = out.Shown || p.value != masked && x.own()
			live[p.key] = live[p.key] || x.from() == "live"
		}
	}
	out.Cloud = s.cloud
	out.Live = out.Cloud && takesChanges(sources)
	return out, values, live, nil
}

// takesChanges: the service was told to.
func takesChanges(sources []source) bool {
	for _, x := range sources {
		for _, p := range x.properties {
			if variable(p.key) == variable(PostKey) {
				// Its value may be masked: then it is taken for yes, and a change tells the rest.
				return p.value != "false"
			}
		}
	}
	return false
}

type source struct {
	name       string
	properties []property
	config     bool // it came from a config server
}

type property struct{ key, value string }

func parseSources(body []byte) ([]source, error) {
	var raw struct {
		PropertySources []struct {
			Name       string
			Properties map[string]struct{ Value any }
		}
	}
	d := json.NewDecoder(bytes.NewReader(body))
	d.UseNumber()
	if err := d.Decode(&raw); err != nil {
		return nil, err
	}
	var out []source
	for _, r := range raw.PropertySources {
		x := source{name: r.Name}
		for k, v := range r.Properties {
			value := ""
			if v.Value != nil {
				value = fmt.Sprint(v.Value)
			}
			x.properties = append(x.properties, property{k, value})
		}
		slices.SortFunc(x.properties, func(a, b property) int { return strings.Compare(a.key, b.key) })
		out = append(out, x)
	}
	markConfig(out)
	return out, nil
}

func (x source) from() string {
	if x.config {
		return "config"
	}
	switch x.name {
	case "manager":
		return "live"
	case "spring.application.json":
		return "json"
	case "systemEnvironment":
		return "env"
	case "systemProperties":
		return "system"
	case "commandLineArgs":
		return "command"
	case "server.ports", "servletContextInitParams", "servletConfigInitParams", "random", "applicationInfo", "Management Server", "defaultProperties", "springCloudClientHostInfo", "configClient", bootstrapSign:
		return "other"
	}
	return "file"
}

func (x source) own() bool {
	return slices.Contains([]string{"file", "config", "json", "live", "command"}, x.from())
}

// file is the last file named: "Config resource 'class path resource [application.yml]' via …".
func (x source) file() string {
	if x.config {
		return configFile(x.name)
	}
	if m := inBrackets.FindStringSubmatch(x.name); m != nil {
		return path.Base(strings.TrimPrefix(strings.ReplaceAll(m[1], `\`, "/"), "classpath:"))
	}
	return x.name
}

// variable is what a setting's name and that of the variable it binds to have in common.
func variable(key string) string {
	return notInName.ReplaceAllString(strings.ToUpper(key), "")
}

var dashes = strings.NewReplacer("-", "", "_", "")

// list gives each setting once, with the value that counts: the sources come strongest first. values
// gets that of every one.
func list(sources []source, values map[string]string) []Setting {
	type winner struct {
		source
		property
		at int
	}
	first, variables, named := map[string]winner{}, map[string]winner{}, map[string]property{}
	given, env := map[string]*Given{}, slices.IndexFunc(sources, func(x source) bool { return x.from() == "env" })
	var order []string
	for i, x := range sources {
		for _, p := range x.properties {
			id := strings.ToLower(dashes.Replace(p.key))
			if x.from() == "env" {
				id = "$" + p.key
				variables[variable(p.key)] = winner{x, p, i}
			}
			if _, ok := first[id]; !ok {
				first[id] = winner{x, p, i}
				order = append(order, id)
			}
			if given[id] == nil && x.config {
				g := &Given{Value: p.value, Masked: p.value == masked, Name: x.file()}
				if g.Secret = !g.Masked && Secretive(p.key, p.value); g.Secret || g.Masked {
					g.Value = ""
				}
				given[id] = g
			}
			// Named as in the application's file, whatever overrides it.
			if _, ok := named[id]; !ok && x.own() {
				named[id] = p
			}
		}
	}
	used := map[string]bool{}
	for id := range named {
		if v, ok := variables[variable(named[id].key)]; ok {
			used["$"+v.key] = true
			if v.at < first[id].at {
				first[id] = v
			}
		}
	}
	out := make([]Setting, 0, len(order))
	for _, id := range order {
		w := first[id]
		p, own := named[id]
		row := Setting{Key: w.key, From: w.from(), Own: own, Given: given[id]}
		if own {
			row.Key = p.key
		} else if row.From == "env" {
			row.Own = !used[id] && w.key != JSONKey && bound.MatchString(w.key)
		}
		switch row.From {
		case "file", "config":
			row.Name = w.file()
			row.Above = w.at < env
		case "env":
			row.Name = w.key
		}
		values[row.Key] = w.value
		row.Masked = w.value == masked
		row.Secret = !row.Masked && Secretive(row.Key, w.value)
		if !row.Secret && !row.Masked {
			row.Value = w.value
		}
		// Java's own, and variables by their names, are changed elsewhere.
		row.Fixed = !own || !settingKey.MatchString(row.Key)
		row.Live = !row.Fixed && canLive(row.Key)
		out = append(out, row)
	}
	slices.SortFunc(out, func(a, b Setting) int { return strings.Compare(a.Key, b.Key) })
	return out
}
