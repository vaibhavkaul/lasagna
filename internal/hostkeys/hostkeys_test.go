package hostkeys

import (
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A made key pins under a host's name, replaces an older one, reads back
// from a hashed line too, and ssh's refusals turn into clear errors.
func TestPinAndCheck(t *testing.T) {
	priv, pub, err := Generate("sample")
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := pem.Decode([]byte(priv)); b == nil || !strings.HasPrefix(string(b.Bytes), "openssh-key-v1\x00") {
		t.Fatalf("private key: %q", priv)
	}
	fp, err := Fingerprint(pub + " a comment")
	if err != nil || !strings.HasPrefix(fp, "SHA256:") || strings.HasSuffix(fp, "=") {
		t.Fatalf("fingerprint %q %v", fp, err)
	}
	if _, err := Parse("ssh-rsa " + strings.Fields(pub)[1]); err == nil {
		t.Fatal("a key whose type doesn't match its data parsed")
	}

	file := filepath.Join(t.TempDir(), "known_hosts")
	// A hashed line, as `ssh-keygen -H` writes for [box.example]:2222.
	hashed := "|1|9rHonX3wSJ8A7LieC2hXwDCe+kw=|HmBO7CfZTIGlTpxTVdG0Hts5/Zw= " + pub
	os.WriteFile(file, []byte("other.example "+pub+"\n"+hashed+"\n"), 0o600)
	name := Name("box.example", 2222)
	if name != "[box.example]:2222" || Name("box.example", 22) != "box.example" {
		t.Fatalf("name %q", name)
	}
	if !Has(file, name) || Has(file, "box.example") || Strict(file, name, true) != "yes" || Strict(file, "new.example", true) != "accept-new" ||
		Strict(file, "new.example", false) != "yes" {
		t.Fatal("lookups")
	}
	_, pub2, _ := Generate("")
	if err := Pin(file, name, pub2); err != nil {
		t.Fatal(err)
	}
	if k := Keys(file, name); len(k) != 1 || k[0] != pub2 || !Has(file, "other.example") {
		t.Fatalf("after pin: %v", k)
	}
	if err := Remove(file, name); err != nil || Has(file, name) {
		t.Fatalf("remove: %v", err)
	}

	changed := "@@@@@@@@@@@\n@    WARNING: REMOTE HOST IDENTIFICATION HAS CHANGED!     @\nHost key verification failed.\n"
	if !errors.Is(Explain(errors.New("exit status 255"), changed), ErrChanged) ||
		Check("No ED25519 host key is known for i-0a and you have requested strict checking.") != ErrNotPinned ||
		Check("Permission denied (publickey).") != nil {
		t.Fatal("ssh's refusals")
	}
}
