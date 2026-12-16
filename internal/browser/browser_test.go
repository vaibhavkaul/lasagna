package browser

import (
	"reflect"
	"testing"
)

func stub(t *testing.T, os string, hasChrome bool) *[][]string {
	t.Helper()
	var ran [][]string
	oldOS, oldStart, oldChrome := goos, start, chrome
	t.Cleanup(func() { goos, start, chrome = oldOS, oldStart, oldChrome })
	goos = os
	chrome = func() bool { return hasChrome }
	start = func(name string, args ...string) error {
		ran = append(ran, append([]string{name}, args...))
		return nil
	}
	return &ran
}

func TestOpenPrefersChromeOnAMac(t *testing.T) {
	ran := stub(t, "darwin", true)
	if err := Open("http://mac:7433/?token=t"); err != nil {
		t.Fatal(err)
	}
	if want := [][]string{{"open", "-a", "Google Chrome", "http://mac:7433/?token=t"}}; !reflect.DeepEqual(*ran, want) {
		t.Fatalf("ran %q, want %q", *ran, want)
	}
	stub(t, "darwin", false)
	if got := OpenCommand("u"); !reflect.DeepEqual(got, []string{"open", "u"}) {
		t.Fatalf("without Chrome: %q", got)
	}
	stub(t, "linux", false)
	if got := OpenCommand("u"); !reflect.DeepEqual(got, []string{"xdg-open", "u"}) {
		t.Fatalf("on Linux: %q", got)
	}
}
