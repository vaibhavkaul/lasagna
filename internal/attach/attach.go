// Package attach validates work attachments and assigns safe filenames.
package attach

import (
	"errors"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxSize is the largest attachment a work takes.
const MaxSize = 20 << 20

// kinds are the images Lasagna takes, by content type, with their file
// extensions.
var kinds = map[string]string{
	"image/png":  ".png",
	"image/jpeg": ".jpg",
	"image/gif":  ".gif",
	"image/webp": ".webp",
}

// Sniff recognizes image and PDF uploads by bytes, independent of the name.
func Sniff(data []byte) (string, bool) {
	ct := http.DetectContentType(data)
	// PDFs may be attached but must stay out of the inline image allowlist.
	if ct == "application/pdf" {
		return ".pdf", true
	}
	ext, ok := kinds[ct]
	return ext, ok
}

// ContentType is the type to serve an attachment's bytes as: its image
// type when it is one Lasagna takes, else application/octet-stream, so a
// file that only claims to be an image is never shown as a page.
func ContentType(data []byte) string {
	t := http.DetectContentType(data)
	if _, ok := kinds[t]; ok {
		return t
	}
	return "application/octet-stream"
}

// maxNameLen caps an attachment's name, in bytes.
const maxNameLen = 120

// CleanName is the name an attachment is listed under: the base name only
// (no folders, from either kind of path separator), without control
// characters or leading dots, and at most maxNameLen bytes. It may be "".
func CleanName(name string) string {
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == utf8.RuneError {
			return -1
		}
		return r
	}, name)
	name = strings.TrimLeft(strings.TrimSpace(name), ".")
	for len(name) > maxNameLen {
		_, size := utf8.DecodeLastRuneInString(name)
		name = name[:len(name)-size]
	}
	return strings.TrimSpace(name)
}

// Check enforces size and format limits before storing an upload.
func Check(data []byte) error {
	if len(data) == 0 {
		return errors.New("the attachment is empty")
	}
	if len(data) > MaxSize {
		return errors.New("the attachment is over 20 MB")
	}
	if _, ok := Sniff(data); !ok {
		return errors.New("attach a PNG, JPEG, GIF, WebP or PDF file")
	}
	return nil
}

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// FileName is a safe file name for an attachment: n, then the name the user
// gave it, with the extension its bytes call for.
func FileName(n int, name string, data []byte) string {
	ext, _ := Sniff(data)
	base := strings.TrimSuffix(filepath.Base(name), filepath.Ext(name))
	base = strings.Trim(unsafeName.ReplaceAllString(base, "-"), "-.")
	if base == "" {
		base = "screenshot"
	}
	if len(base) > 40 {
		base = base[:40]
	}
	return itoa(n) + "-" + base + ext
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}
