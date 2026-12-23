package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/shirou/gopsutil/v4/disk"

	"github.com/chtcngz/rihtim/internal/docker"
)

// Where Docker Desktop keeps its disk image, and the folders it shares with containers. Unlike the
// other settings these are not written into its file: Docker Desktop moves the disk itself when it is
// told the new folder, and only then. (With the file edited it starts with a new, empty disk.) So its
// backend is asked, as its own settings window asks it.

const (
	keyHypervisor = "vm.hypervisor.windows"
	keyShares     = "vm.fileSharing.shares"
	keyWSLFolder  = "vm.resources.wslDataFolder"
	keyVMMFolder  = "vm.resources.sailorDataFolder"
	keyVMFolder   = "vm.resources.dataFolder"
)

// Storage is what Docker Desktop says of them.
type Storage struct {
	// The folder the disk image is in; "" where Docker does not let it be moved.
	Folder string `json:"folder"`
	Size   int64  `json:"size"`
	// The folders containers can mount. SharesAll: every one can be, there is nothing to list (WSL 2).
	Shares    []string `json:"shares"`
	SharesAll bool     `json:"sharesAll"`
}

type share struct {
	Path   string `json:"path"`
	Cached bool   `json:"cached"`
}

// backend speaks to Docker Desktop's backend.
type backend struct{ client *http.Client }

func (m *Manager) backend() *backend {
	dial := m.dialBackend
	if dial == nil {
		dial = m.dialDesktop
	}
	return &backend{&http.Client{Transport: &http.Transport{
		DisableKeepAlives: true,
		DialContext:       func(ctx context.Context, _, _ string) (net.Conn, error) { return dial(ctx) },
	}}}
}

func (m *Manager) dialDesktop(ctx context.Context) (net.Conn, error) {
	home, _ := os.UserHomeDir()
	var d net.Dialer
	switch m.os {
	case "windows":
		return docker.DialPipe(ctx, `\\.\pipe\dockerBackendApiServer`)
	case "darwin":
		return d.DialContext(ctx, "unix", filepath.Join(home, "Library", "Containers", "com.docker.docker", "Data", "backend.sock"))
	}
	return d.DialContext(ctx, "unix", filepath.Join(home, ".docker", "desktop", "backend.sock"))
}

func (b *backend) do(ctx context.Context, method string, body, into any) error {
	var r io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		r = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://docker-desktop/app/settings/gui", r)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := b.client.Do(req)
	if err != nil {
		return fmt.Errorf("Docker Desktop does not answer: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		var msg struct{ Message, Error string }
		_ = json.Unmarshal(data, &msg)
		if msg.Message == "" {
			msg.Message = msg.Error
		}
		if msg.Message == "" {
			msg.Message = resp.Status
		}
		return fmt.Errorf("Docker Desktop refused it: %s", msg.Message)
	}
	if into == nil {
		return nil
	}
	if err := json.Unmarshal(data, into); err != nil {
		return errors.New("this version of Docker Desktop answers in a way Rıhtım does not know")
	}
	return nil
}

func (b *backend) settings(ctx context.Context) (map[string]json.RawMessage, error) {
	var out struct {
		Settings map[string]json.RawMessage `json:"settings"`
	}
	if err := b.do(ctx, http.MethodGet, nil, &out); err != nil {
		return nil, err
	}
	if len(out.Settings) == 0 {
		return nil, errors.New("this version of Docker Desktop answers in a way Rıhtım does not know")
	}
	return out.Settings, nil
}

func (b *backend) set(ctx context.Context, key string, value any) error {
	return b.do(ctx, http.MethodPost, map[string]any{"settings": map[string]any{key: value}}, nil)
}

func text(m map[string]json.RawMessage, key string) string {
	var s string
	_ = json.Unmarshal(m[key], &s)
	return s
}

// folderKey is the setting the disk's folder is in, and the folder Docker makes for itself in the one
// that is picked: they go by what runs its Linux.
func (m *Manager) folderKey(s map[string]json.RawMessage) (key, sub string) {
	if m.os != "windows" {
		return keyVMFolder, "DockerDesktop"
	}
	switch text(s, keyHypervisor) {
	case "wsl2":
		return keyWSLFolder, "DockerDesktopWSL"
	case "docker-vmm":
		return keyVMMFolder, "DockerDesktopVMM"
	}
	return keyVMFolder, "DockerDesktop"
}

func (m *Manager) needsDesktop() error {
	if m.Kind != "desktop" {
		return errors.New("these are settings of Docker Desktop, which is not on this computer")
	}
	return nil
}

// Storage reads them. Docker Desktop is to run: nothing else knows.
func (m *Manager) Storage(ctx context.Context) (Storage, error) {
	if err := m.needsDesktop(); err != nil {
		return Storage{}, err
	}
	s, err := m.backend().settings(ctx)
	if err != nil {
		return Storage{}, err
	}
	key, _ := m.folderKey(s)
	out := Storage{Folder: text(s, key), Shares: []string{}, SharesAll: m.os == "windows" && text(s, keyHypervisor) == "wsl2"}
	if out.Folder != "" {
		out.Size = folderSize(out.Folder)
	}
	var shares []share
	_ = json.Unmarshal(s[keyShares], &shares)
	for _, x := range shares {
		out.Shares = append(out.Shares, x.Path)
	}
	return out, nil
}

func folderSize(dir string) int64 {
	var n int64
	_ = filepath.WalkDir(dir, func(_ string, d os.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			if info, err := d.Info(); err == nil {
				n += info.Size()
			}
		}
		return nil
	})
	return n
}

// freeOn is the room left where a folder is. Replaced in tests.
var freeOn = func(dir string) (uint64, error) {
	u, err := disk.Usage(dir)
	if err != nil {
		return 0, err
	}
	return u.Free, nil
}

// diskTarget checks the folder picked for the disk and gives the one Docker is told.
func diskTarget(folder, sub, now string, size int64) (string, error) {
	folder = filepath.Clean(strings.TrimSpace(folder))
	if !filepath.IsAbs(folder) {
		return "", errors.New("give the folder's full path")
	}
	if strings.HasPrefix(folder, `\\`) {
		return "", errors.New("the disk image cannot be on a network share")
	}
	info, err := os.Stat(folder)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%s is not a folder", folder)
	}
	target := folder
	if !strings.EqualFold(filepath.Base(folder), sub) {
		target = filepath.Join(folder, sub)
	}
	if now != "" {
		if rel, err := filepath.Rel(now, target); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return "", errors.New("the disk image is in that folder already")
		}
	}
	if left, err := os.ReadDir(target); err == nil && len(left) > 0 {
		return "", fmt.Errorf("%s is not empty: a disk image may be in it already. Pick another folder, or move what is in it away", target)
	}
	if !dirWritable(folder) {
		return "", fmt.Errorf("%s cannot be written to", folder)
	}
	// With room to spare: a disk that fills the drive stops Docker.
	if free, err := freeOn(folder); err != nil {
		return "", err
	} else if need := uint64(size) + 2<<30; free < need {
		return "", fmt.Errorf("not enough room there: %s are needed, %s are free", docker.FormatBytes(int64(need)), docker.FormatBytes(int64(free)))
	}
	return target, nil
}

// CheckDisk tells what is wrong with moving the disk image to a folder, before anything stops, and
// where it would be.
func (m *Manager) CheckDisk(ctx context.Context, folder string) (string, error) {
	_, target, err := m.diskMove(ctx, folder)
	return target, err
}

func (m *Manager) diskMove(ctx context.Context, folder string) (key, target string, err error) {
	if err := m.needsDesktop(); err != nil {
		return "", "", err
	}
	s, err := m.backend().settings(ctx)
	if err != nil {
		return "", "", err
	}
	key, sub := m.folderKey(s)
	now := text(s, key)
	if now == "" {
		return "", "", errors.New("Docker Desktop does not let its disk image be moved here")
	}
	target, err = diskTarget(folder, sub, now, folderSize(now))
	return key, target, err
}

// MoveDisk has Docker Desktop move its disk image: it stops its engine, copies the image, and starts
// again from the new place.
func (m *Manager) MoveDisk(ctx context.Context, folder string, startAgain bool, out io.Writer) error {
	key, target, err := m.diskMove(ctx, folder)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Docker Desktop moves its disk image to %s: a big one takes minutes. Do not quit Docker meanwhile.\n", target)
	return m.tell(ctx, key, target, startAgain, out, func(s map[string]json.RawMessage) bool {
		// The setting may say so before the disk is there.
		return strings.EqualFold(filepath.Clean(text(s, key)), target) && folderSize(target) > 0
	})
}

// CheckShares tells what is wrong with a list of folders to share.
func (m *Manager) CheckShares(folders []string) error {
	_, err := cleanShares(folders)
	return err
}

func cleanShares(folders []string) ([]share, error) {
	out, seen := []share{}, map[string]bool{}
	for _, f := range folders {
		if f = strings.TrimSpace(f); f == "" {
			continue
		}
		f = filepath.Clean(f)
		if !filepath.IsAbs(f) {
			return nil, fmt.Errorf("%s: give the folder's full path", f)
		}
		if info, err := os.Stat(f); err != nil {
			return nil, err
		} else if !info.IsDir() {
			return nil, fmt.Errorf("%s is not a folder", f)
		}
		if !seen[f] {
			seen[f] = true
			out = append(out, share{Path: f})
		}
	}
	return out, nil
}

// SetShares sets the folders containers can mount.
func (m *Manager) SetShares(ctx context.Context, folders []string, startAgain bool, out io.Writer) error {
	if err := m.needsDesktop(); err != nil {
		return err
	}
	list, err := cleanShares(folders)
	if err != nil {
		return err
	}
	s, err := m.backend().settings(ctx)
	if err != nil {
		return err
	}
	if m.os == "windows" && text(s, keyHypervisor) == "wsl2" {
		return errors.New("with WSL 2 every folder can be mounted: there is no list to change")
	}
	// Those kept stay as they are set (cached).
	var before []share
	_ = json.Unmarshal(s[keyShares], &before)
	for i, x := range list {
		for _, b := range before {
			if filepath.Clean(b.Path) == x.Path {
				list[i] = b
			}
		}
	}
	fmt.Fprintf(out, "Docker Desktop shares %d folders from now on\n", len(list))
	return m.tell(ctx, keyShares, list, startAgain, out, func(s map[string]json.RawMessage) bool {
		var now []share
		return json.Unmarshal(s[keyShares], &now) == nil && len(now) == len(list)
	})
}

// How long Docker is waited for to take a setting over. Shorter in tests.
var tellTimeout, tellEvery = 30 * time.Minute, 2 * time.Second

// tell gives Docker Desktop a setting and waits until it has taken it over (done) and its engine
// answers again; then the containers that were running are started.
func (m *Manager) tell(ctx context.Context, key string, value any, startAgain bool, out io.Writer, done func(map[string]json.RawMessage) bool) error {
	var ids []string
	if startAgain {
		var err error
		if ids, err = m.control.Containers(ctx); err != nil {
			return fmt.Errorf("the running containers could not be listed, nothing was changed: %w", err)
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// Once Docker is told it goes through with it: the task's end does not stop it.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), tellTimeout)
	defer cancel()
	if err := m.backend().set(ctx, key, value); err != nil {
		return err
	}
	for {
		// It may not answer while it restarts.
		if s, err := m.backend().settings(ctx); err == nil && done(s) {
			break
		}
		select {
		case <-ctx.Done():
			return errors.New("Docker Desktop has not made the change: look at its own window")
		case <-time.After(tellEvery):
		}
	}
	// A big disk takes longer to move than an engine is usually waited for.
	for {
		err := m.control.Ready(ctx)
		if err == nil {
			break
		}
		if ctx.Err() != nil {
			return err
		}
		select {
		case <-ctx.Done():
		case <-time.After(tellEvery):
		}
	}
	fmt.Fprintln(out, "Docker answers")
	if len(ids) > 0 {
		fmt.Fprintf(out, "Starting the %d containers that were running\n", len(ids))
		if err := m.control.StartContainers(ctx, ids, out); err != nil {
			return fmt.Errorf("Docker is back, but not every container: %w", err)
		}
	}
	return nil
}
