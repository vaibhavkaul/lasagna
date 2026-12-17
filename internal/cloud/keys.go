package cloud

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/vaibhavkaul/lasagna/internal/fsutil"
)

// Keys keeps each provider's API key in Lasagna's home, one file per
// provider, readable by the person only. An environment variable, when
// set, wins. The macOS Keychain isn't used: Lasagna's binary is ad-hoc
// signed and changes with every release, which would ask for access again.
type Keys struct {
	// Dir is the folder holding the key files: <lasagna home>/providers.
	Dir string
	// Getenv is os.Getenv; tests replace it.
	Getenv func(string) string
}

// Key sources.
const (
	SourceFile = "file"
	SourceEnv  = "env"
)

// EnvVar is the environment variable that holds a provider's key.
func EnvVar(provider string) string {
	return strings.ToUpper(provider) + "_API_KEY"
}

func (k Keys) path(provider string) string {
	return filepath.Join(k.Dir, provider+".key")
}

func (k Keys) getenv(name string) string {
	if k.Getenv != nil {
		return k.Getenv(name)
	}
	return os.Getenv(name)
}

// Load is a provider's key and where it came from, or "" when it has none.
func (k Keys) Load(provider string) (key, source string) {
	if v := strings.TrimSpace(k.getenv(EnvVar(provider))); v != "" {
		return v, SourceEnv
	}
	b, err := os.ReadFile(k.path(provider))
	if err != nil {
		return "", ""
	}
	if v := strings.TrimSpace(string(b)); v != "" {
		return v, SourceFile
	}
	return "", ""
}

// ErrEmptyKey is a key with nothing in it.
var ErrEmptyKey = errors.New("the key is empty")

// Save writes a provider's key, readable by the person only: the folder
// 0700 and the file 0600, written whole or not at all.
func (k Keys) Save(provider, key string) error {
	key = strings.TrimSpace(key)
	if key == "" {
		return ErrEmptyKey
	}
	if err := os.MkdirAll(k.Dir, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(k.Dir, 0o700); err != nil {
		return err
	}
	return fsutil.WriteFile(k.path(provider), []byte(key+"\n"), 0o600)
}

// Remove deletes a provider's saved key. A key from the environment stays.
func (k Keys) Remove(provider string) error {
	err := os.Remove(k.path(provider))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
