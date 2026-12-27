package daemon

import (
	"reflect"
	"testing"
)

func TestParseWorkListeners(t *testing.T) {
	data := []byte("p123\ncnode\nf1\nn127.0.0.1:5172\nf2\nn[::1]:5172\nf3\nn*:3333\nf4\nn0.0.0.0:4444\nf5\nn[::]:5555\nf6\nn127.0.0.1:80\nf7\nn127.0.0.1:65536\nf8\nn192.168.1.1:8000\np124\ncpython\nf9\nn[::1]:6000\np999\ncother\nf10\nn127.0.0.1:7000\n")
	want := []workListener{
		{URL: "http://127.0.0.1:5172", Name: "node", Up: true, Detected: true, PID: 123},
		{URL: "http://[::1]:6000", Name: "python", Up: true, Detected: true, PID: 124},
	}
	if got := parseWorkListeners(data, []int{123, 124}); !reflect.DeepEqual(got, want) {
		t.Fatalf("listeners = %+v, want %+v", got, want)
	}
	if got := parseWorkListeners(data, nil); len(got) != 0 {
		t.Fatalf("unowned listeners = %+v", got)
	}
}
