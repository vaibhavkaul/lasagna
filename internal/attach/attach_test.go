package attach_test

import (
	"bytes"
	"image"
	"image/png"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/attach"
)

func pngBytes(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestCheckAndFileName(t *testing.T) {
	img := pngBytes(t)
	if err := attach.Check(img); err != nil {
		t.Fatalf("a PNG was refused: %v", err)
	}
	if attach.Check([]byte("hello")) == nil {
		t.Fatal("text was accepted as an image")
	}
	if attach.Check(append(img, make([]byte, attach.MaxSize)...)) == nil {
		t.Fatal("an image over the size limit was accepted")
	}
	if got := attach.FileName(3, "My Shot!.jpeg", img); got != "3-My-Shot.png" {
		t.Fatalf("FileName = %q, want the bytes' extension and a safe name", got)
	}
	if got := attach.FileName(1, "", img); got != "1-screenshot.png" {
		t.Fatalf("FileName with no name = %q", got)
	}
}
