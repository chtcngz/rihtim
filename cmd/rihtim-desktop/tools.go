package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/chtcngz/rihtim/internal/certgen"
	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// --- tools: certificate generator ------------------------------------------------------------------

// PEMFile is a PEM file the user picked: its path and text.
type PEMFile struct {
	Path string `json:"path"`
	Text string `json:"text"`
}

// ChoosePEMFile asks for a certificate or key file and reads it (an empty path when cancelled).
func (a *App) ChoosePEMFile(title string) (PEMFile, error) {
	path, err := openFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title: title,
		Filters: []runtime.FileFilter{
			{DisplayName: i18n.T("Certificates and keys (*.crt, *.pem, *.cer, *.key)"), Pattern: "*.crt;*.pem;*.cer;*.key"},
			{DisplayName: i18n.T("All files"), Pattern: "*"},
		},
	})
	if err != nil || path == "" {
		return PEMFile{}, err
	}
	return readPEMFile(path)
}

func readPEMFile(path string) (PEMFile, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return PEMFile{}, err
	}
	if fi.Size() > 1<<20 {
		return PEMFile{}, errors.New("the file is larger than 1 MB: not a PEM certificate or key")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return PEMFile{}, err
	}
	return PEMFile{Path: path, Text: string(b)}, nil
}

// CertRequest is certgen's request with the SANs as the user typed them.
type CertRequest struct {
	certgen.Request
	SANText string `json:"sanText"`
}

// IssueCertificate makes a key and a certificate for it signed by the given root.
func (a *App) IssueCertificate(req CertRequest) (*certgen.Result, error) {
	r := req.Request
	r.SANs = append(r.SANs, certgen.SplitSANs(req.SANText)...)
	return certgen.Issue(r)
}

// IssueRootCertificate makes a new root CA and its key. Neither is written anywhere nor trusted by
// this computer: the user saves them.
func (a *App) IssueRootCertificate(req certgen.Request) (*certgen.Result, error) {
	return certgen.IssueRoot(req)
}

// RootSubject reads the subject of a root certificate, to fill the form with.
func (a *App) RootSubject(cert string) (*certgen.Subject, error) {
	return certgen.ReadSubject(cert)
}

// SavedCert is where a certificate and its key were written.
type SavedCert struct {
	Cert string `json:"cert"`
	Key  string `json:"key"`
}

// ChooseCertFolder asks for the folder to save a certificate and its key in ("" when cancelled).
func (a *App) ChooseCertFolder(start string) (string, error) {
	opts := runtime.OpenDialogOptions{Title: i18n.T("Folder to save the certificate (.crt) and key (.key) in"), CanCreateDirectories: true}
	if fi, err := os.Stat(start); err == nil && fi.IsDir() {
		opts.DefaultDirectory = start
	}
	return runtime.OpenDirectoryDialog(a.ctx, opts)
}

// CertFilesExist tells which of name.crt and name.key are in dir already.
func (a *App) CertFilesExist(dir, name string) []string {
	var out []string
	base := filepath.Join(dir, safeCertName(name))
	for _, p := range []string{base + ".crt", base + ".key"} {
		if _, err := os.Stat(p); err == nil {
			out = append(out, p)
		}
	}
	return out
}

// SaveCertificate writes the certificate as dir/name.crt and its key as dir/name.key (the key
// readable only by the user where the system allows it), replacing files of those names.
func (a *App) SaveCertificate(dir, name, cert, key string) (SavedCert, error) {
	if dir == "" {
		return SavedCert{}, errors.New("no folder chosen")
	}
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		return SavedCert{}, errors.New("not a folder: " + dir)
	}
	return writeCertPair(filepath.Join(dir, safeCertName(name)+".crt"), cert, key)
}

// safeCertName makes a file name of a CN: "*.api.local" → "wildcard.api.local".
func safeCertName(s string) string {
	s = strings.TrimSpace(strings.Replace(s, "*", "wildcard", 1))
	s = strings.Map(func(r rune) rune {
		if strings.ContainsRune(`<>:"/\|?* `, r) || r < 32 {
			return '_'
		}
		return r
	}, s)
	if s == "" {
		return "certificate"
	}
	return s
}

func writeCertPair(path, cert, key string) (SavedCert, error) {
	base := strings.TrimSuffix(path, filepath.Ext(path))
	certPath, keyPath := base+".crt", base+".key"
	if err := os.WriteFile(certPath, []byte(cert), 0o644); err != nil {
		return SavedCert{}, err
	}
	if err := os.WriteFile(keyPath, []byte(key), 0o600); err != nil {
		return SavedCert{}, err
	}
	return SavedCert{Cert: certPath, Key: keyPath}, nil
}
