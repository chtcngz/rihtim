// Package certgen issues a certificate (and its new RSA key) signed by a root CA the user gives as a
// certificate and key in PEM, or makes such a root. Everything is done with Go's own crypto: no
// openssl or other program is run, so it works the same on Windows, macOS and Linux.
package certgen

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/chtcngz/rihtim/internal/i18n"
)

// Request is what the new certificate is made of.
type Request struct {
	CACert string `json:"caCert"` // the root (issuer) certificate, PEM
	CAKey  string `json:"caKey"`  // its private key, PEM (PKCS#1, PKCS#8 or SEC 1)

	CommonName         string   `json:"cn"`
	SANs               []string `json:"sans"` // DNS names, IP addresses, e-mail addresses or URIs
	Organization       string   `json:"o"`
	OrganizationalUnit string   `json:"ou"`
	Country            string   `json:"c"`
	Province           string   `json:"st"`
	Locality           string   `json:"l"`

	Days    int  `json:"days"`    // validity, from now
	KeyBits int  `json:"keyBits"` // RSA key size of the new key: 2048 (default), 3072 or 4096
	Chain   bool `json:"chain"`   // append the root certificate after the new one
}

// Result is the new certificate and key, and what was put in it.
type Result struct {
	Cert string `json:"cert"` // -----BEGIN CERTIFICATE-----
	Key  string `json:"key"`  // -----BEGIN RSA PRIVATE KEY-----

	Subject     string   `json:"subject"`
	Issuer      string   `json:"issuer"`
	Serial      string   `json:"serial"`
	NotBefore   string   `json:"notBefore"`
	NotAfter    string   `json:"notAfter"`
	SANs        []string `json:"sans"`
	Fingerprint string   `json:"fingerprint"` // SHA-256 of the certificate
	Warnings    []string `json:"warnings"`
}

// MaxDays is the longest validity accepted (100 years).
const MaxDays = 36500

// Issue makes a new RSA key and a certificate for it signed by the CA in req.
func Issue(req Request) (*Result, error) {
	return issue(req, time.Now())
}

func issue(req Request, now time.Time) (*Result, error) {
	ca, err := ParseCert(req.CACert)
	if err != nil {
		return nil, fmt.Errorf("root certificate: %w", err)
	}
	caKey, err := ParseKey(req.CAKey)
	if err != nil {
		return nil, fmt.Errorf("root key: %w", err)
	}
	if !samePublic(ca.PublicKey, caKey.Public()) {
		return nil, errors.New("the root key does not belong to the root certificate")
	}
	cn := strings.TrimSpace(req.CommonName)
	sans := cleanList(req.SANs)
	if cn == "" && len(sans) == 0 {
		return nil, errors.New("give a CN or at least one SAN")
	}
	if err := req.checkDays(); err != nil {
		return nil, err
	}
	subject, err := req.subject(cn)
	if err != nil {
		return nil, err
	}
	bits, err := req.keyBits(2048)
	if err != nil {
		return nil, err
	}

	var warnings []string
	// Browsers read only the SANs: a CN that looks like a host name is put there too.
	if len(sans) == 0 {
		sans = []string{cn}
		warnings = append(warnings, i18n.T("No SAN given: the CN was added as a SAN, since browsers ignore the CN."))
	}
	tmpl := &x509.Certificate{
		Subject:               subject,
		NotBefore:             now.Add(-time.Minute),
		NotAfter:              now.AddDate(0, 0, req.Days),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		BasicConstraintsValid: true,
	}
	for _, s := range sans {
		if err := addSAN(tmpl, s); err != nil {
			return nil, err
		}
	}
	if tmpl.NotAfter.After(ca.NotAfter) {
		warnings = append(warnings, i18n.F("The certificate is valid longer than the root (%s): it stops being trusted when the root expires.", ca.NotAfter.Format("2006-01-02")))
	}
	if !ca.IsCA {
		warnings = append(warnings, i18n.T("The root certificate is not marked as a CA: clients may not accept what it signs."))
	}
	if ca.NotAfter.Before(now) {
		warnings = append(warnings, i18n.T("The root certificate has expired."))
	}
	key, err := newKey(tmpl, bits)
	if err != nil {
		return nil, err
	}

	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca, &key.PublicKey, caKey)
	if err != nil {
		return nil, fmt.Errorf("signing: %w", err)
	}
	res, err := result(der, key, sans, warnings)
	if err == nil && req.Chain {
		res.Cert += string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ca.Raw}))
	}
	return res, err
}

// IssueRoot makes a new RSA key and a root CA for it, which signs itself: what Issue then signs with.
// The request's CA, SANs and chain are not used. Nothing is installed: whoever is to trust it adds
// the certificate to their own store.
func IssueRoot(req Request) (*Result, error) {
	return issueRoot(req, time.Now())
}

func issueRoot(req Request, now time.Time) (*Result, error) {
	cn := strings.TrimSpace(req.CommonName)
	if cn == "" {
		return nil, errors.New("give the root a CN: the name it is known by in a trust store")
	}
	if err := req.checkDays(); err != nil {
		return nil, err
	}
	subject, err := req.subject(cn)
	if err != nil {
		return nil, err
	}
	bits, err := req.keyBits(4096)
	if err != nil {
		return nil, err
	}
	tmpl := &x509.Certificate{
		Subject:               subject,
		NotBefore:             now.Add(-time.Minute),
		NotAfter:              now.AddDate(0, 0, req.Days),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	key, err := newKey(tmpl, bits)
	if err != nil {
		return nil, err
	}
	tmpl.AuthorityKeyId = tmpl.SubjectKeyId
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, fmt.Errorf("signing: %w", err)
	}
	return result(der, key, nil, nil)
}

func (req Request) checkDays() error {
	if req.Days <= 0 {
		return errors.New("validity must be at least 1 day")
	}
	if req.Days > MaxDays {
		return fmt.Errorf("validity can be at most %d days", MaxDays)
	}
	return nil
}

func (req Request) keyBits(def int) (int, error) {
	switch req.KeyBits {
	case 0:
		return def, nil
	case 2048, 3072, 4096:
		return req.KeyBits, nil
	}
	return 0, errors.New("key size must be 2048, 3072 or 4096")
}

func (req Request) subject(cn string) (pkix.Name, error) {
	n := pkix.Name{CommonName: cn}
	c := strings.ToUpper(strings.TrimSpace(req.Country))
	if c != "" && len(c) != 2 {
		return n, errors.New("C (country) must be a two-letter code, such as TR")
	}
	set := func(dst *[]string, v string) {
		if v = strings.TrimSpace(v); v != "" {
			*dst = []string{v}
		}
	}
	set(&n.Organization, req.Organization)
	set(&n.OrganizationalUnit, req.OrganizationalUnit)
	set(&n.Country, c)
	set(&n.Province, req.Province)
	set(&n.Locality, req.Locality)
	return n, nil
}

// newKey makes the certificate's key, and gives the certificate its serial and the key's id.
func newKey(tmpl *x509.Certificate, bits int) (*rsa.PrivateKey, error) {
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		return nil, err
	}
	tmpl.SerialNumber = serial.Add(serial, big.NewInt(1))
	key, err := rsa.GenerateKey(rand.Reader, bits)
	if err != nil {
		return nil, err
	}
	pub, _ := x509.MarshalPKIXPublicKey(&key.PublicKey)
	ski := sha1.Sum(pub)
	tmpl.SubjectKeyId = ski[:]
	return key, nil
}

func result(der []byte, key *rsa.PrivateKey, sans, warnings []string) (*Result, error) {
	c, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	fp := sha256.Sum256(der)
	return &Result{
		Cert:        string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		Key:         string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})),
		Subject:     c.Subject.String(),
		Issuer:      c.Issuer.String(),
		Serial:      strings.ToUpper(c.SerialNumber.Text(16)),
		NotBefore:   c.NotBefore.Format(time.RFC3339),
		NotAfter:    c.NotAfter.Format(time.RFC3339),
		SANs:        sans,
		Fingerprint: colonHex(fp[:]),
		Warnings:    warnings,
	}, nil
}

// addSAN puts s in the right SAN list: an IP address, an e-mail address, a URI or a DNS name.
func addSAN(t *x509.Certificate, s string) error {
	if ip := net.ParseIP(strings.Trim(s, "[]")); ip != nil {
		t.IPAddresses = append(t.IPAddresses, ip)
		return nil
	}
	if strings.Contains(s, "://") {
		u, err := url.Parse(s)
		if err != nil {
			return fmt.Errorf("SAN %q is not a valid URI", s)
		}
		t.URIs = append(t.URIs, u)
		return nil
	}
	if strings.Contains(s, "@") {
		t.EmailAddresses = append(t.EmailAddresses, s)
		return nil
	}
	if strings.ContainsAny(s, " /\\") {
		return fmt.Errorf("SAN %q is not a valid DNS name", s)
	}
	t.DNSNames = append(t.DNSNames, s)
	return nil
}

// SplitSANs splits a SAN list written by hand: commas, spaces or new lines between the names; a
// "DNS:" or "IP:" prefix (as openssl writes them) is dropped.
func SplitSANs(s string) []string {
	f := strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' || r == '\n' || r == '\r' || r == ' ' || r == '\t' })
	return cleanList(f)
}

func cleanList(in []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, s := range in {
		s = strings.TrimSpace(s)
		for _, p := range []string{"DNS:", "IP:", "email:", "URI:"} {
			if len(s) > len(p) && strings.EqualFold(s[:len(p)], p) {
				s = strings.TrimSpace(s[len(p):])
				break
			}
		}
		if s == "" || seen[strings.ToLower(s)] {
			continue
		}
		seen[strings.ToLower(s)] = true
		out = append(out, s)
	}
	return out
}

// Subject is the subject of a certificate, to fill the form with (the root's O, OU, C, ST, L).
type Subject struct {
	CommonName         string `json:"cn"`
	Organization       string `json:"o"`
	OrganizationalUnit string `json:"ou"`
	Country            string `json:"c"`
	Province           string `json:"st"`
	Locality           string `json:"l"`
	NotAfter           string `json:"notAfter"`
	IsCA               bool   `json:"isCA"`
}

// ReadSubject reads the subject of the first certificate of a PEM text.
func ReadSubject(text string) (*Subject, error) {
	c, err := ParseCert(text)
	if err != nil {
		return nil, err
	}
	first := func(v []string) string {
		if len(v) == 0 {
			return ""
		}
		return v[0]
	}
	n := c.Subject
	return &Subject{
		CommonName:         n.CommonName,
		Organization:       first(n.Organization),
		OrganizationalUnit: first(n.OrganizationalUnit),
		Country:            first(n.Country),
		Province:           first(n.Province),
		Locality:           first(n.Locality),
		NotAfter:           c.NotAfter.Format(time.RFC3339),
		IsCA:               c.IsCA,
	}, nil
}

// ParseCert reads the first certificate of a PEM text.
func ParseCert(text string) (*x509.Certificate, error) {
	rest := []byte(strings.TrimSpace(text))
	if len(rest) == 0 {
		return nil, errors.New("empty")
	}
	for {
		var b *pem.Block
		b, rest = pem.Decode(rest)
		if b == nil {
			return nil, errors.New("no -----BEGIN CERTIFICATE----- block found")
		}
		if b.Type == "CERTIFICATE" {
			return x509.ParseCertificate(b.Bytes)
		}
	}
}

// ParseKey reads the first private key of a PEM text: RSA (PKCS#1), EC (SEC 1) or any PKCS#8 key.
func ParseKey(text string) (crypto.Signer, error) {
	rest := []byte(strings.TrimSpace(text))
	if len(rest) == 0 {
		return nil, errors.New("empty")
	}
	for {
		var b *pem.Block
		b, rest = pem.Decode(rest)
		if b == nil {
			return nil, errors.New("no private key block found (-----BEGIN ... PRIVATE KEY-----)")
		}
		if b.Headers["Proc-Type"] != "" || b.Type == "ENCRYPTED PRIVATE KEY" {
			return nil, errors.New("the key is password protected; give it without a password")
		}
		switch b.Type {
		case "RSA PRIVATE KEY":
			return x509.ParsePKCS1PrivateKey(b.Bytes)
		case "EC PRIVATE KEY":
			return x509.ParseECPrivateKey(b.Bytes)
		case "PRIVATE KEY":
			k, err := x509.ParsePKCS8PrivateKey(b.Bytes)
			if err != nil {
				return nil, err
			}
			s, ok := k.(crypto.Signer)
			if !ok {
				return nil, errors.New("unsupported key type")
			}
			return s, nil
		}
	}
}

func samePublic(a, b crypto.PublicKey) bool {
	switch k := a.(type) {
	case *rsa.PublicKey:
		return k.Equal(b)
	case *ecdsa.PublicKey:
		return k.Equal(b)
	case ed25519.PublicKey:
		return k.Equal(b)
	}
	return false
}

func colonHex(b []byte) string {
	h := strings.ToUpper(hex.EncodeToString(b))
	var buf bytes.Buffer
	for i := 0; i < len(h); i += 2 {
		if i > 0 {
			buf.WriteByte(':')
		}
		buf.WriteString(h[i : i+2])
	}
	return buf.String()
}
