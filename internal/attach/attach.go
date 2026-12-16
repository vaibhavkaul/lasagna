// Package attach is screenshots and other images added to a work: checking
// an upload really is an image, and the file name it is kept under.
package attach

import (
	"errors"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
)

// MaxSize is the largest image a work takes.
const MaxSize = 20 << 20

// Sniff returns the file extension for an image's bytes, and false when they
// are not a PNG, JPEG, GIF or WebP.
func Sniff(data []byte) (string, bool) {
	switch http.DetectContentType(data) {
	case "image/png":
		return ".png", true
	case "image/jpeg":
		return ".jpg", true
	case "image/gif":
		return ".gif", true
	case "image/webp":
		return ".webp", true
	}
	return "", false
}

// Check returns an error when data can't be attached: too big, or not an
// image of a kind Lasagna takes.
func Check(data []byte) error {
	if len(data) == 0 {
		return errors.New("the image is empty")
	}
	if len(data) > MaxSize {
		return errors.New("the image is over 20 MB")
	}
	if _, ok := Sniff(data); !ok {
		return errors.New("only PNG, JPEG, GIF and WebP images can be attached")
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
