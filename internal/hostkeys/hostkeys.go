// Package hostkeys keeps the SSH host keys Lasagna trusts for its boxes,
// in known_hosts files of its own (never the person's ~/.ssh). Every box's
// key is pinned before Lasagna connects with StrictHostKeyChecking yes:
// AWS machines get a host key made on this Mac, SSH hosts get the key the
// person confirmed when adding them, and a Daytona gateway's key is taken
// on first use and enforced from then on. A key that changes is never
// trusted again by itself.
package hostkeys

import (
	"bufio"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/vaibhavkaul/lasagna/internal/fsutil"
)

// mu serialises Lasagna's own writes to its known_hosts files.
var mu sync.Mutex

// Name is how ssh looks a host up in known_hosts: the host alone on port
// 22, [host]:port on any other.
func Name(host string, port int) string {
	if port == 0 || port == 22 {
		return host
	}
	return "[" + host + "]:" + strconv.Itoa(port)
}

// Parse checks a public key line ("type base64 [comment]") and returns
// it as "type base64", without the comment.
func Parse(key string) (string, error) {
	f := strings.Fields(key)
	if len(f) < 2 {
		return "", errors.New("not an SSH public key")
	}
	blob, err := base64.StdEncoding.DecodeString(f[1])
	if err != nil || len(blob) < 4 {
		return "", errors.New("not an SSH public key")
	}
	n := binary.BigEndian.Uint32(blob)
	if uint64(n)+4 > uint64(len(blob)) || string(blob[4:4+n]) != f[0] {
		return "", errors.New("the key's type doesn't match its data")
	}
	return f[0] + " " + f[1], nil
}

// Fingerprint is a public key's SHA256 fingerprint as ssh shows it
// (SHA256:...).
func Fingerprint(key string) (string, error) {
	k, err := Parse(key)
	if err != nil {
		return "", err
	}
	blob, _ := base64.StdEncoding.DecodeString(strings.Fields(k)[1])
	sum := sha256.Sum256(blob)
	return "SHA256:" + base64.RawStdEncoding.EncodeToString(sum[:]), nil
}

// entry is one known_hosts line: the names (or a hashed name) and the key.
type entry struct {
	names string
	key   string
}

func parseLine(line string) (entry, bool) {
	line = strings.TrimSpace(line)
	if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "@") {
		return entry{}, false
	}
	f := strings.Fields(line)
	if len(f) < 3 {
		return entry{}, false
	}
	return entry{names: f[0], key: f[1] + " " + f[2]}, true
}

// matches says whether a line's names include name, hashed or not.
func (e entry) matches(name string) bool {
	if strings.HasPrefix(e.names, "|1|") {
		parts := strings.Split(e.names, "|")
		if len(parts) != 4 {
			return false
		}
		salt, err1 := base64.StdEncoding.DecodeString(parts[2])
		want, err2 := base64.StdEncoding.DecodeString(parts[3])
		if err1 != nil || err2 != nil {
			return false
		}
		m := hmac.New(sha1.New, salt)
		m.Write([]byte(name))
		return hmac.Equal(m.Sum(nil), want)
	}
	for _, n := range strings.Split(e.names, ",") {
		if n == name {
			return true
		}
	}
	return false
}

func read(file string) []string {
	b, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	var lines []string
	sc := bufio.NewScanner(strings.NewReader(string(b)))
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		lines = append(lines, sc.Text())
	}
	return lines
}

// Keys lists the keys file holds for name.
func Keys(file, name string) []string {
	var out []string
	for _, l := range read(file) {
		if e, ok := parseLine(l); ok && e.matches(name) {
			out = append(out, e.key)
		}
	}
	return out
}

// Has says whether file pins any key for name.
func Has(file, name string) bool { return len(Keys(file, name)) > 0 }

// Pin makes key the only one file trusts for name, replacing any other.
// Only a person's explicit choice (or a key Lasagna made itself) should
// get here: replacing a key is what re-trusting a changed box means.
func Pin(file, name, key string) error {
	k, err := Parse(key)
	if err != nil {
		return err
	}
	if strings.ContainsAny(name, " \t\n,") || name == "" {
		return fmt.Errorf("can't pin a host key for %q", name)
	}
	return rewrite(file, name, name+" "+k)
}

// Remove drops every key file pins for name.
func Remove(file, name string) error { return rewrite(file, name, "") }

func rewrite(file, name, add string) error {
	mu.Lock()
	defer mu.Unlock()
	var keep []string
	dropped := false
	for _, l := range read(file) {
		if e, ok := parseLine(l); ok && e.matches(name) {
			dropped = true
			continue
		}
		keep = append(keep, l)
	}
	if add == "" && !dropped {
		return nil
	}
	if add != "" {
		keep = append(keep, add)
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	out := strings.Join(keep, "\n")
	if out != "" {
		out += "\n"
	}
	return fsutil.WriteFile(file, []byte(out), 0o600)
}

// Strict is the StrictHostKeyChecking value for a host: always yes, except
// a host that may be pinned on first use (a Daytona gateway, or an AWS
// machine made before Lasagna pinned keys at launch) while file has no key
// for it yet. accept-new still refuses a key that differs from a stored one.
func Strict(file, name string, firstUse bool) string {
	if firstUse && !Has(file, name) {
		return "accept-new"
	}
	return "yes"
}

// Generate makes an ed25519 host key: the private half in OpenSSH's own
// format (what sshd reads from /etc/ssh/ssh_host_ed25519_key) and the
// public half as a known_hosts key ("ssh-ed25519 base64").
func Generate(comment string) (private, public string, err error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", "", err
	}
	str := func(b []byte, s []byte) []byte {
		b = binary.BigEndian.AppendUint32(b, uint32(len(s)))
		return append(b, s...)
	}
	blob := str(str(nil, []byte("ssh-ed25519")), pub)
	var check [4]byte
	if _, err := rand.Read(check[:]); err != nil {
		return "", "", err
	}
	sec := append(check[:], check[:]...)
	sec = str(sec, []byte("ssh-ed25519"))
	sec = str(sec, pub)
	sec = str(sec, priv)
	sec = str(sec, []byte(comment))
	for i := byte(1); len(sec)%8 != 0; i++ {
		sec = append(sec, i)
	}
	body := []byte("openssh-key-v1\x00")
	body = str(body, []byte("none"))
	body = str(body, []byte("none"))
	body = str(body, nil)
	body = binary.BigEndian.AppendUint32(body, 1)
	body = str(body, blob)
	body = str(body, sec)
	private = string(pem.EncodeToMemory(&pem.Block{Type: "OPENSSH PRIVATE KEY", Bytes: body}))
	return private, "ssh-ed25519 " + base64.StdEncoding.EncodeToString(blob), nil
}

// ErrChanged is a box whose host key isn't the one Lasagna pinned.
var ErrChanged = errors.New("this box's identity changed: its SSH host key isn't the one Lasagna pinned for it, so Lasagna won't connect. " +
	"Someone may be in the way, or the box was rebuilt. Lasagna never trusts a changed key by itself: if you rebuilt it on purpose, remove it from Lasagna and add it again")

// ErrNotPinned is a box Lasagna has no host key for.
var ErrNotPinned = errors.New("Lasagna has no pinned SSH host key for this box, so it won't connect: remove it from Lasagna and add it again to confirm its key")

// Check reads ssh's output for a host key refusal and returns ErrChanged
// or ErrNotPinned, or nil when the output shows neither.
func Check(out string) error {
	switch {
	case strings.Contains(out, "REMOTE HOST IDENTIFICATION HAS CHANGED"),
		strings.Contains(out, "has changed and you have requested strict checking"):
		return ErrChanged
	case strings.Contains(out, "you have requested strict checking"),
		strings.Contains(out, "Host key verification failed"):
		return ErrNotPinned
	}
	return nil
}

// Explain is err with a host key refusal in out put first, so the person
// reads that rather than ssh's exit status.
func Explain(err error, out string) error {
	if err == nil {
		return nil
	}
	if hk := Check(out); hk != nil {
		return fmt.Errorf("%w (%v)", hk, err)
	}
	return err
}
