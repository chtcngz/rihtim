package explorer

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"strconv"
	"strings"
)

// natsProvider opens a NATS in datacc, on the server's own Docker network, so its port needs not be
// published. datacc tries the logins found in turn; where none is let in, its own form asks for one.
type natsProvider struct {
	dataccBase
	server NATSServer
	logins []Credential
}

func (natsProvider) Type() string         { return "nats" }
func (natsProvider) Detect(t Target) bool { return IsNATS(t) }

func (p natsProvider) BuildContainerConfig(t Target, network string) (*ContainerConfig, error) {
	host, err := hostOn(t, network)
	if err != nil {
		return nil, err
	}
	return &ContainerConfig{Image: dataccImage, Env: append(p.env(host), startWith("nats"))}, nil
}

func (p natsProvider) env(host string) []string {
	port := p.server.Port
	if port == 0 {
		port = natsPort
	}
	env := []string{"NATS_HOST=" + host, "NATS_PORT=" + strconv.Itoa(port)}
	if p.server.TLS {
		env = append(env, "NATS_TLS=true")
		if p.server.First {
			env = append(env, "NATS_TLS_FIRST=true")
		}
		if c := p.server.Cert; c != nil {
			env = append(env, "NATS_TLS_PINNED_CERT="+string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.Raw})))
		}
	}
	// None comes last: a server with a no_auth_user lets anyone in, with less to see.
	type login struct {
		User     string `json:"user,omitempty"`
		Password string `json:"password,omitempty"`
		Token    string `json:"token,omitempty"`
		Creds    string `json:"creds,omitempty"`
	}
	list := make([]login, 0, len(p.logins)+1)
	for _, c := range p.logins {
		list = append(list, login{c.User, c.Password, c.Token, c.Creds})
	}
	b, _ := json.Marshal(append(list, login{}))
	return append(env, "NATS_LOGINS="+string(b))
}

// natsFor is the provider with the server's settings and the logins its workspace holds.
func (m *Manager) natsFor(ctx context.Context, eng Engine, t Target) natsProvider {
	w := LoadWorkspace(ctx, eng, t)
	var files []CredsFile
	if w.UsesJWT() {
		files = m.credsFor(ctx, eng, w)
	}
	return natsProvider{server: w.NATSServer(), logins: w.NATSLoginsWith(files)}
}

// credsFor are the .creds files for a server: those of the folders, and where none of them is known to
// be the server's, those inside the workspace's containers too.
func (m *Manager) credsFor(ctx context.Context, eng Engine, w Workspace) []CredsFile {
	files := m.findCreds(ctx, w.Target)
	if !w.HasCreds(files) {
		files = append(files, w.FindCredsInside(ctx, eng)...)
	}
	return w.MatchCreds(files)
}

// findCreds looks in the open workspace's folders, and in the folder of the container's compose project
// where that is another one.
func (m *Manager) findCreds(ctx context.Context, t Target) []CredsFile {
	var roots []string
	if m.CredsRoots != nil {
		roots = append(roots, m.CredsRoots()...)
	}
	if dir := t.Labels["com.docker.compose.project.working_dir"]; dir != "" {
		roots = append(roots, dir)
	}
	return FindCreds(ctx, roots...)
}

// CredsFiles are the .creds files to choose from in the form of a session's NATS, those known to be the
// server's first; none where the server takes no JWTs.
func (m *Manager) CredsFiles(ctx context.Context, sessionID string) ([]CredsFile, error) {
	m.mu.Lock()
	s := m.sessions[sessionID]
	m.mu.Unlock()
	if s == nil {
		return nil, errors.New("this explorer was closed")
	}
	if strings.HasPrefix(s.info.TargetID, externalTarget) || s.info.Type != "nats" {
		return m.findCreds(ctx, Target{}), nil
	}
	t, err := s.eng.ContainerDetailsAPI(ctx, s.info.TargetID)
	if err != nil {
		return nil, err
	}
	w := LoadWorkspace(ctx, s.eng, t)
	if w.RefusesJWT() {
		return nil, nil
	}
	return m.credsFor(ctx, s.eng, w), nil
}

// Key names the file to the window, which gets no path to ask for on its own.
func (f CredsFile) Key() string { return f.Container + ":" + f.Path }

// Text is the file's content, the login itself.
func (f CredsFile) Text() string { return f.text }
