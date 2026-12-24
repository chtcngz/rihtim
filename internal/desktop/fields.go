package desktop

import (
	"encoding/json"
	"fmt"
	"math"
	"net"
	"net/url"
	"strings"

	"github.com/chtcngz/rihtim/internal/i18n"
)

// Field is a setting of Docker Desktop that Rıhtım shows and changes.
type Field struct {
	// The setting's name in settings-store.json.
	Key   string `json:"key"`
	Kind  string `json:"kind"` // bool | int | text | choice
	Label string `json:"label"`
	Help  string `json:"help,omitempty"`
	// Said when it is turned on.
	Warn string `json:"warn,omitempty"`
	Unit string `json:"unit,omitempty"`
	// The label says the opposite of the setting ("…Disabled").
	Invert  bool     `json:"invert,omitempty"`
	Min     int64    `json:"min,omitempty"`
	Max     int64    `json:"max,omitempty"`
	Options []Option `json:"options,omitempty"`
	// What it is now; Docker's default when the file does not have it (Set is false then).
	Value any  `json:"value"`
	Set   bool `json:"set"`

	// Shown only where it means something: with the WSL engine, without it; "" everywhere.
	where string
	check func(string) error
}

type Option struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

type Group struct {
	Name   string  `json:"name"`
	Note   string  `json:"note,omitempty"`
	Fields []Field `json:"fields"`
}

const (
	onWSL     = "wsl"
	onVM      = "vm"
	onWindows = "windows"
)

// groups are the settings, each with Docker's default as its value.
func groups() []Group {
	return []Group{
		{Name: i18n.T("General"), Fields: []Field{
			{Key: "AutoStart", Kind: "bool", Label: i18n.T("Start Docker when you sign in to the computer"), Value: false},
			{Key: "OpenUIOnStartupDisabled", Kind: "bool", Invert: true, Label: i18n.T("Open Docker Desktop's own window when it starts"), Help: i18n.T("Off: the engine starts quietly, Rıhtım is the window."), Value: false},
			{Key: "UseContainerdSnapshotter", Kind: "bool", Label: i18n.T("containerd for pulling and storing images"), Help: i18n.T("Multi-platform images. Each store has its own images and containers: those of the other one are hidden, not deleted, until you switch back."), Value: false},
			{Key: "UpdateHostsFile", Kind: "bool", Label: i18n.T("Add the *.docker.internal names to this computer's hosts file"), Value: false, where: onWindows},
			{Key: "ExposeDockerAPIOnTCP2375", Kind: "bool", Label: i18n.T("Expose the engine on tcp://localhost:2375 without TLS"), Help: i18n.T("For old tools that cannot use Docker's pipe."), Warn: i18n.T("Any program on this computer can then control Docker, and through it the computer's files."), Value: false, where: onWindows},
			{Key: "ExtensionsEnabled", Kind: "bool", Label: "Docker Extensions", Value: true},
			{Key: "SbomIndexing", Kind: "bool", Label: i18n.T("Index images for Docker Scout in the background"), Value: true},
			{Key: "AutoDownloadUpdates", Kind: "bool", Label: i18n.T("Download Docker Desktop's updates by itself"), Value: false},
			{Key: "AnalyticsEnabled", Kind: "bool", Label: i18n.T("Send usage statistics to Docker"), Value: true},
		}},
		{Name: i18n.T("Resources"), Fields: []Field{
			{Key: "Cpus", Kind: "int", Label: i18n.T("CPUs"), Min: 1, Max: 1024, Value: int64(0), where: onVM},
			{Key: "MemoryMiB", Kind: "int", Label: i18n.T("Memory"), Unit: "MB", Min: 1024, Max: 4 << 20, Value: int64(0), where: onVM},
			{Key: "SwapMiB", Kind: "int", Label: i18n.T("Swap"), Unit: "MB", Min: 0, Max: 1 << 20, Value: int64(1024), where: onVM},
			{Key: "DiskSizeMiB", Kind: "int", Label: i18n.T("Disk limit"), Unit: "MB", Min: 8192, Max: 64 << 20, Help: i18n.T("It can be raised here; Docker deletes its disk image, with everything in it, to make it smaller."), Value: int64(0), where: onVM},
			{Key: "UseResourceSaver", Kind: "bool", Label: i18n.T("Resource Saver: give CPU and memory back while no container runs"), Value: true},
			{Key: "AutoPauseTimeoutSeconds", Kind: "int", Label: i18n.T("Resource Saver starts after"), Unit: i18n.T("seconds without a container"), Min: 30, Max: 86400, Value: int64(300)},
		}},
		{Name: i18n.T("Network"), Fields: []Field{
			{Key: "HostNetworkingEnabled", Kind: "bool", Label: i18n.T("Host networking (network_mode: host)"), Help: i18n.T("Docker wants you signed in to it for this."), Value: false},
			{Key: "VpnkitCIDR", Kind: "text", Label: i18n.T("Docker's own subnet"), Help: i18n.T("Change it when it clashes with your network or VPN."), Value: "192.168.65.0/24", check: checkCIDR},
			{Key: "ProxyHTTPMode", Kind: "choice", Label: i18n.T("Proxy for pulling images"), Value: "system", Options: []Option{{"system", i18n.T("the system's")}, {"manual", i18n.T("the ones below")}}},
			{Key: "OverrideProxyHTTP", Kind: "text", Label: i18n.T("HTTP proxy"), Value: "", check: checkProxy},
			{Key: "OverrideProxyHTTPS", Kind: "text", Label: i18n.T("HTTPS proxy"), Value: "", check: checkProxy},
			{Key: "OverrideProxyExclude", Kind: "text", Label: i18n.T("No proxy for"), Help: i18n.T("Hosts and domains, with commas between them."), Value: ""},
		}},
		{Name: "Kubernetes", Fields: []Field{
			{Key: "KubernetesEnabled", Kind: "bool", Label: i18n.T("Run a Kubernetes cluster in Docker"), Help: i18n.T("The first start downloads its images and takes a few minutes."), Value: false},
			{Key: "ShowKubernetesSystemContainers", Kind: "bool", Label: i18n.T("Show its system containers"), Value: false},
		}},
		{Name: i18n.T("Docker's notifications"), Fields: []Field{
			{Key: "ShowGeneralNotifications", Kind: "bool", Label: i18n.T("Status updates"), Value: true},
			{Key: "ShowAnnouncementNotifications", Kind: "bool", Label: i18n.T("Announcements"), Value: true},
			{Key: "ShowSurveyNotifications", Kind: "bool", Label: i18n.T("Surveys"), Value: true},
			{Key: "ShowPromotionalNotifications", Kind: "bool", Label: i18n.T("Promotions"), Value: true},
			{Key: "ScoutNotificationPopupsEnabled", Kind: "bool", Label: "Docker Scout", Value: true},
		}},
	}
}

// The WSL distributions Docker is usable in.
const (
	keyDefaultDistro = "EnableIntegrationWithDefaultWslDistro"
	keyDistros       = "IntegratedWslDistros"
)

// store is Docker Desktop's settings file. Everything the app does not know stays as it is.
type store struct {
	values map[string]json.RawMessage
	// Before 4.35 the file is settings.json, its names begin with a small letter.
	old bool
}

func parseStore(data []byte, old bool) (*store, error) {
	s := &store{values: map[string]json.RawMessage{}, old: old}
	data = []byte(strings.TrimPrefix(string(data), "\ufeff"))
	if len(strings.TrimSpace(string(data))) == 0 {
		return s, nil
	}
	if err := json.Unmarshal(data, &s.values); err != nil {
		return nil, fmt.Errorf("Docker Desktop's settings file is not valid JSON: %w", err)
	}
	return s, nil
}

// name is the setting's name in the file: the names of the two files differ in case only.
func (s *store) name(key string) string {
	if _, ok := s.values[key]; ok {
		return key
	}
	for k := range s.values {
		if strings.EqualFold(k, key) {
			return k
		}
	}
	if s.old {
		return strings.ToLower(key[:1]) + key[1:]
	}
	return key
}

func (s *store) get(key string, into any) bool {
	raw, ok := s.values[s.name(key)]
	return ok && string(raw) != "null" && json.Unmarshal(raw, into) == nil
}

func (s *store) set(key string, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	s.values[s.name(key)] = raw
	return nil
}

func (s *store) bytes() ([]byte, error) {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(s.values); err != nil {
		return nil, err
	}
	return []byte(b.String()), nil
}

// fill gives the field the file's value.
func (f *Field) fill(s *store) {
	switch f.Kind {
	case "bool":
		var v bool
		if f.Set = s.get(f.Key, &v); f.Set {
			f.Value = v
		}
	case "int":
		var v float64
		if f.Set = s.get(f.Key, &v); f.Set {
			f.Value = int64(v)
		}
	default:
		var v string
		// An empty choice is Docker's default too.
		if f.Set = s.get(f.Key, &v) && (v != "" || f.Kind == "text"); f.Set {
			f.Value = v
		}
	}
}

// accept checks a value given for the field and returns it as the file has it.
func (f *Field) accept(v any) (any, error) {
	bad := func(why string) (any, error) { return nil, fmt.Errorf("%s: %s", f.Label, why) }
	switch f.Kind {
	case "bool":
		if b, ok := v.(bool); ok {
			return b, nil
		}
		return bad("on or off")
	case "int":
		n, ok := v.(float64)
		if !ok || n != math.Trunc(n) {
			return bad("a whole number")
		}
		if i := int64(n); i >= f.Min && i <= f.Max {
			return i, nil
		}
		return bad(fmt.Sprintf("between %d and %d", f.Min, f.Max))
	case "choice":
		for _, o := range f.Options {
			if v == o.Value {
				return o.Value, nil
			}
		}
		return bad("not one of the choices")
	}
	s, ok := v.(string)
	if !ok {
		return bad("a text")
	}
	s = strings.TrimSpace(s)
	if f.check != nil {
		if err := f.check(s); err != nil {
			return bad(err.Error())
		}
	}
	return s, nil
}

func checkCIDR(s string) error {
	ip, n, err := net.ParseCIDR(s)
	if err != nil || ip.To4() == nil {
		return fmt.Errorf("a subnet, such as 192.168.65.0/24")
	}
	if ones, _ := n.Mask.Size(); ones > 24 || !ip.Equal(n.IP) {
		return fmt.Errorf("a subnet's first address with /24 or larger, such as 192.168.65.0/24")
	}
	return nil
}

func checkProxy(s string) error {
	if s == "" {
		return nil
	}
	if u, err := url.Parse(s); err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https" && u.Scheme != "socks5") {
		return fmt.Errorf("an address, such as http://proxy.example.com:3128")
	}
	return nil
}
