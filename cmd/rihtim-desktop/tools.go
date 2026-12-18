package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/chtcngz/rihtim/internal/certgen"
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
	path, err := runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title: title,
		Filters: []runtime.FileFilter{
			{DisplayName: "Certificates and keys (*.crt, *.pem, *.cer, *.key)", Pattern: "*.crt;*.pem;*.cer;*.key"},
			{DisplayName: "All files", Pattern: "*"},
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

// RootSubject reads the subject of a root certificate, to fill the form with.
func (a *App) RootSubject(cert string) (*certgen.Subject, error) {
	return certgen.ReadSubject(cert)
}

// SavedCert is where a certificate and its key were written.
type SavedCert struct {
	Cert string `json:"cert"`
	Key  string `json:"key"`
}

// SaveCertificate asks where to save the certificate (name.crt) and writes its key next to it
// (name.key, readable only by the user where the system allows it). Empty paths when cancelled.
func (a *App) SaveCertificate(suggestedName, cert, key string) (SavedCert, error) {
	path, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title:           "Save the certificate (the key is saved next to it as .key)",
		DefaultFilename: safeCertName(suggestedName) + ".crt",
		Filters:         []runtime.FileFilter{{DisplayName: "Certificate (*.crt)", Pattern: "*.crt"}},
	})
	if err != nil || path == "" {
		return SavedCert{}, err
	}
	return writeCertPair(path, cert, key)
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
