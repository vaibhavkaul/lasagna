package daemon

import (
	"os"
	"reflect"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/api"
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

func TestListenerFolders(t *testing.T) {
	data := []byte("p41\nfcwd\nn/Users/dev/projects/orders-v2\np42\nfcwd\nn/Users/dev\np43\nfcwd\nn/\np44\nfcwd\nn/Users/dev/.private\np45\nfcwd\nn/Users/dev/projects/Checkout App\n")
	want := map[int]string{41: "orders-v2", 45: "Checkout App"}
	if got := listenerFolders(data, "/Users/dev"); !reflect.DeepEqual(got, want) {
		t.Fatalf("listener folders = %v, want %v", got, want)
	}
}

func TestLocalListenerDetails(t *testing.T) {
	data := []byte("p123\ncnode\nn127.0.0.1:5172\np124\ncpython\nn*:5173\n")
	listeners := parseLsof(data)
	if len(listeners) != 2 || listeners[0].PID != 123 || listeners[1].PID != 124 {
		t.Fatalf("missing listener ownership: %+v", listeners)
	}
	for i := range listeners {
		listeners[i].PID = os.Getpid()
	}
	registered := []api.WorkServer{
		{Name: "Orders API", URL: "http://127.0.0.1:5172/orders"},
		{Name: "Docs", URL: "https://example.org:5172"},
	}
	plain := mergeServers(registered, listeners, false)
	if len(plain) != 3 || plain[0].Command != "" || plain[2].Folder != "" {
		t.Fatalf("plain server listing: %+v", plain)
	}
	servers := mergeServers(registered, listeners, true)
	if len(servers) != 3 || servers[0].Name != "Orders API" || servers[0].URL != "http://127.0.0.1:5172/orders" ||
		servers[0].Command != "node" || servers[1].Command != "" || servers[1].Folder != "" ||
		servers[2].Command != "python" || !servers[2].Detected || servers[2].URL != "http://localhost:5173" {
		t.Fatalf("detailed server listing: %+v", servers)
	}
}

func TestServicePIDsExcludeAgentListenersButKeepTheirServers(t *testing.T) {
	table := []byte(`10 1 /some path/codex
11 10 lasagna
12 10 node
13 12 MainThread
14 1 muse-bin-1.5.5
15 14 python3
16 1 claude
17 1 agy
18 1 node
19 1 /usr/local/bin/node
`)
	got := servicePIDs([]int{10, 14, 16, 17, 19, 20}, table)
	if !reflect.DeepEqual(got, []int{19, 12, 15, 13}) {
		t.Fatalf("service PIDs = %v", got)
	}
}
