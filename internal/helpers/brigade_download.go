package helpers

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

// For machines without mise, use only the published binary for this host.
// The server, repository, filename and destination never come from the UI.
func downloadBrigade(ctx context.Context, home string, client *http.Client) error {
	if (runtime.GOOS != "darwin" && runtime.GOOS != "linux") || (runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64") {
		return fmt.Errorf("no Brigade binary for %s/%s", runtime.GOOS, runtime.GOARCH)
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	get := func(url string, limit int64) ([]byte, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return nil, err
		}
		res, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("Brigade download failed (%s)", res.Status)
		}
		data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
		if int64(len(data)) > limit {
			return nil, fmt.Errorf("Brigade download exceeds size limit")
		}
		return data, err
	}
	meta, err := get("https://api.github.com/repos/sddamico/brigade/releases/latest", 2<<20)
	if err != nil {
		return err
	}
	var rel struct {
		Tag               string `json:"tag_name"`
		Draft, Prerelease bool
		Assets            []struct{ Name, Digest string }
	}
	if json.Unmarshal(meta, &rel) != nil || rel.Draft || rel.Prerelease || !regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+$`).MatchString(rel.Tag) {
		return fmt.Errorf("invalid Brigade release metadata")
	}
	name := "brigade-" + rel.Tag + "-" + target() + ".tar.gz"
	var digest string
	for _, a := range rel.Assets {
		if a.Name == name {
			digest = a.Digest
		}
	}
	if !strings.HasPrefix(digest, "sha256:") {
		return fmt.Errorf("missing Brigade binary or checksum for %s", target())
	}
	data, err := get("https://"+BrigadeRepo+"/releases/download/"+rel.Tag+"/"+name, 32<<20)
	if err != nil {
		return err
	}
	if digest != fmt.Sprintf("sha256:%x", sha256.Sum256(data)) {
		return fmt.Errorf("Brigade checksum mismatch")
	}
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return err
	}
	defer gz.Close()
	archive := tar.NewReader(io.LimitReader(gz, 96<<20))
	for {
		header, err := archive.Next()
		if err == io.EOF {
			return fmt.Errorf("Brigade binary missing from release")
		}
		if err != nil {
			return err
		}
		if header.Name != Brigade {
			continue
		}
		if header.Typeflag != tar.TypeReg || header.Size <= 0 || header.Size > 64<<20 {
			return fmt.Errorf("invalid Brigade executable")
		}
		dir := filepath.Join(home, ".local", "bin")
		if err := os.MkdirAll(dir, 0755); err != nil {
			return err
		}
		tmp, err := os.CreateTemp(dir, ".brigade-*")
		if err != nil {
			return err
		}
		defer os.Remove(tmp.Name())
		_, err = io.Copy(tmp, archive)
		if err == nil {
			err = tmp.Chmod(0755)
		}
		if closeErr := tmp.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			return err
		}
		// Publish atomically without replacing an existing file or symlink.
		return os.Link(tmp.Name(), filepath.Join(dir, Brigade))
	}
}
