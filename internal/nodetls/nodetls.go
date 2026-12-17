// Package nodetls is the certificates a main and its nodes use for their
// connection. The main keeps a small certificate authority of its own
// (ECDSA P-256, made on first need under its state dir): it signs the
// main's server certificate and each node's client certificate. A node
// pins the authority by its fingerprint, which it gets with its invite
// over a channel it already trusts (ssh, or the command the person
// copied), so nothing else can pose as the main; the main asks every node
// for its certificate, so nothing else can pose as a node.
package nodetls

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// MainName is the common name of the main's server certificate. A node
// checks it, along with the server use, so another node's client
// certificate (signed by the same authority) can't pose as the main.
const MainName = "lasagna-main"

// Validity of what the authority signs.
var (
	// CAValidity is the authority's own lifetime.
	CAValidity = 20 * 365 * 24 * time.Hour
	// ServerValidity is the main's server certificate's; it is made again
	// in memory when it nears its end.
	ServerValidity = 90 * 24 * time.Hour
	// NodeValidity is a node's client certificate's; the node renews it
	// over its connection before then.
	NodeValidity = 30 * 24 * time.Hour
)

// CA is the main's certificate authority.
type CA struct {
	Cert *x509.Certificate
	Key  *ecdsa.PrivateKey
}

const (
	caCertFile = "ca.pem"
	caKeyFile  = "ca-key.pem"
)

// LoadOrCreateCA reads the authority from dir, making it (and dir, 0700)
// when there is none. Both files are 0600.
func LoadOrCreateCA(dir string) (*CA, error) {
	certPEM, cerr := os.ReadFile(filepath.Join(dir, caCertFile))
	keyPEM, kerr := os.ReadFile(filepath.Join(dir, caKeyFile))
	if cerr == nil && kerr == nil {
		cert, err := parseCert(certPEM)
		if err != nil {
			return nil, fmt.Errorf("reading the node certificate authority: %w", err)
		}
		key, err := ParseKey(keyPEM)
		if err != nil {
			return nil, fmt.Errorf("reading the node certificate authority's key: %w", err)
		}
		return &CA{Cert: cert, Key: key}, nil
	}
	if !errors.Is(cerr, os.ErrNotExist) && cerr != nil {
		return nil, cerr
	}
	if !errors.Is(kerr, os.ErrNotExist) && kerr != nil {
		return nil, kerr
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber:          newSerial(),
		Subject:               pkix.Name{CommonName: "Lasagna node authority", Organization: []string{"Lasagna"}},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(CAValidity),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLenZero:        true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	cert, _ := x509.ParseCertificate(der)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	_ = os.Chmod(dir, 0o700)
	kb, err := MarshalKey(key)
	if err != nil {
		return nil, err
	}
	// The key first: a cert without its key is treated as no authority.
	if err := writeFile(filepath.Join(dir, caKeyFile), kb); err != nil {
		return nil, err
	}
	if err := writeFile(filepath.Join(dir, caCertFile), pemBlock("CERTIFICATE", der)); err != nil {
		return nil, err
	}
	return &CA{Cert: cert, Key: key}, nil
}

// Fingerprint is the authority's pin: the SHA-256 of its certificate,
// base64url without padding (43 characters).
func (ca *CA) Fingerprint() string { return Fingerprint(ca.Cert) }

// Fingerprint is a certificate's pin.
func Fingerprint(c *x509.Certificate) string {
	h := sha256.Sum256(c.Raw)
	return base64.RawURLEncoding.EncodeToString(h[:])
}

// Pool is a pool holding just the authority.
func (ca *CA) Pool() *x509.CertPool {
	p := x509.NewCertPool()
	p.AddCert(ca.Cert)
	return p
}

// ServerCert is a fresh server certificate for the main's node listener,
// with the authority's certificate in its chain so a node can find it by
// its pin.
func (ca *CA) ServerCert() (tls.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber: newSerial(),
		Subject:      pkix.Name{CommonName: MainName},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(ServerValidity),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     []string{MainName, "localhost"},
		IPAddresses:  []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca.Cert, &key.PublicKey, ca.Key)
	if err != nil {
		return tls.Certificate{}, err
	}
	leaf, _ := x509.ParseCertificate(der)
	return tls.Certificate{Certificate: [][]byte{der, ca.Cert.Raw}, PrivateKey: key, Leaf: leaf}, nil
}

// SignNode checks a node's certificate request and signs a client
// certificate for it, named for its id. Only the request's key is used:
// its subject is the main's to choose. It returns the certificate (PEM)
// and its serial (hex).
func (ca *CA) SignNode(csrPEM []byte, nodeID string) ([]byte, string, error) {
	b, _ := pem.Decode(csrPEM)
	if b == nil || b.Type != "CERTIFICATE REQUEST" {
		return nil, "", errors.New("no certificate request")
	}
	csr, err := x509.ParseCertificateRequest(b.Bytes)
	if err != nil {
		return nil, "", err
	}
	if err := csr.CheckSignature(); err != nil {
		return nil, "", fmt.Errorf("the certificate request's signature: %w", err)
	}
	pub, ok := csr.PublicKey.(*ecdsa.PublicKey)
	if !ok || pub.Curve != elliptic.P256() {
		return nil, "", errors.New("the certificate request needs an ECDSA P-256 key")
	}
	now := time.Now()
	serial := newSerial()
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: nodeID},
		DNSNames:     []string{nodeID},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(NodeValidity),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca.Cert, pub, ca.Key)
	if err != nil {
		return nil, "", err
	}
	return pemBlock("CERTIFICATE", der), SerialHex(serial), nil
}

// Peer is the node a verified client certificate names: its id (the
// common name), serial and expiry.
func Peer(cs *tls.ConnectionState) (id, serial string, ok bool) {
	if cs == nil || len(cs.VerifiedChains) == 0 || len(cs.VerifiedChains[0]) == 0 {
		return "", "", false
	}
	leaf := cs.VerifiedChains[0][0]
	return leaf.Subject.CommonName, SerialHex(leaf.SerialNumber), leaf.Subject.CommonName != ""
}

// SerialHex is a serial number as the main records it.
func SerialHex(n *big.Int) string { return hex.EncodeToString(n.Bytes()) }

// ServerConfig is the node listener's TLS: TLS 1.3 only, the server
// certificate from cert, and a client certificate checked against the
// authority when one is sent (a joining node has none yet; every other
// request needs one, which the handlers check).
func ServerConfig(ca *CA, cert func() (*tls.Certificate, error)) *tls.Config {
	return &tls.Config{
		MinVersion:     tls.VersionTLS13,
		ClientAuth:     tls.VerifyClientCertIfGiven,
		ClientCAs:      ca.Pool(),
		GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) { return cert() },
	}
}

// ClientConfig is a node's TLS to its main: TLS 1.3 only, the main's
// server certificate checked against the authority pinned by fingerprint
// (and not its host name: the main is reached at an address the
// certificate can't know, such as a loopback forward), and the node's own
// certificate when it has one.
func ClientConfig(fingerprint string, cert *tls.Certificate) *tls.Config {
	cfg := &tls.Config{
		MinVersion: tls.VersionTLS13,
		// The chain is checked in VerifyConnection, against the pin.
		InsecureSkipVerify: true,
		VerifyConnection: func(cs tls.ConnectionState) error {
			return VerifyMain(cs.PeerCertificates, fingerprint)
		},
	}
	if cert != nil {
		c := *cert
		cfg.GetClientCertificate = func(*tls.CertificateRequestInfo) (*tls.Certificate, error) { return &c, nil }
	}
	return cfg
}

// ErrNotPinned is a main whose certificate doesn't come from the
// authority the node was given.
var ErrNotPinned = errors.New("the main's certificate isn't from the authority in this node's invite: something else answered at its address")

// VerifyMain checks a server's chain: it carries the authority with this
// fingerprint, which signed the first certificate for server use under
// MainName.
func VerifyMain(chain []*x509.Certificate, fingerprint string) error {
	if len(chain) == 0 || fingerprint == "" {
		return ErrNotPinned
	}
	roots := x509.NewCertPool()
	found := false
	for _, c := range chain[1:] {
		if c.IsCA && subtle.ConstantTimeCompare([]byte(Fingerprint(c)), []byte(fingerprint)) == 1 {
			roots.AddCert(c)
			found = true
		}
	}
	if !found {
		return ErrNotPinned
	}
	leaf := chain[0]
	if _, err := leaf.Verify(x509.VerifyOptions{Roots: roots, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}); err != nil {
		return fmt.Errorf("%w (%v)", ErrNotPinned, err)
	}
	if leaf.Subject.CommonName != MainName {
		return ErrNotPinned
	}
	return nil
}

// NewKey makes a node's key and a certificate request for it (both PEM).
func NewKey() (keyPEM, csrPEM []byte, err error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{CommonName: "lasagna-node"}}, key)
	if err != nil {
		return nil, nil, err
	}
	kb, err := MarshalKey(key)
	if err != nil {
		return nil, nil, err
	}
	return kb, pemBlock("CERTIFICATE REQUEST", der), nil
}

// Expiry is when a PEM certificate ends.
func Expiry(certPEM []byte) (time.Time, error) {
	c, err := parseCert(certPEM)
	if err != nil {
		return time.Time{}, err
	}
	return c.NotAfter, nil
}

// MarshalKey is a key as PEM.
func MarshalKey(key *ecdsa.PrivateKey) ([]byte, error) {
	der, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, err
	}
	return pemBlock("EC PRIVATE KEY", der), nil
}

// ParseKey reads a PEM key.
func ParseKey(b []byte) (*ecdsa.PrivateKey, error) {
	blk, _ := pem.Decode(b)
	if blk == nil {
		return nil, errors.New("no key")
	}
	return x509.ParseECPrivateKey(blk.Bytes)
}

func parseCert(b []byte) (*x509.Certificate, error) {
	blk, _ := pem.Decode(b)
	if blk == nil || blk.Type != "CERTIFICATE" {
		return nil, errors.New("no certificate")
	}
	return x509.ParseCertificate(blk.Bytes)
}

func pemBlock(kind string, der []byte) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: der})
}

func newSerial() *big.Int {
	n, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		panic(err)
	}
	return n.Add(n, big.NewInt(1))
}

// writeFile writes b readable by this user only, replacing what was there
// at once.
func writeFile(path string, b []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	_ = os.Chmod(tmp, 0o600)
	return os.Rename(tmp, path)
}

// WriteFile is writeFile, for a node's key and certificate.
func WriteFile(path string, b []byte) error { return writeFile(path, b) }

// SplitInvite splits an invite code as the main prints it, CODE.PIN, into
// the one-time code and the authority's pin. A code without a pin comes
// from a main older than encrypted node connections.
func SplitInvite(s string) (code, pin string) {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '.'); i >= 0 {
		return s[:i], s[i+1:]
	}
	return s, ""
}

// JoinInvite puts a one-time code and the authority's pin together.
func JoinInvite(code, pin string) string { return code + "." + pin }
