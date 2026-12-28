package daemon

import (
	"net/http"
	"net/url"
	"sync/atomic"
	"testing"
	"time"
)

func TestPreviewExpiresAcrossSleep(t *testing.T) {
	for _, name := range []string{"first request on wake", "idle preview"} {
		t.Run(name, func(t *testing.T) {
			var slept atomic.Bool
			start := time.Now()
			now := func() time.Time {
				if slept.Load() {
					return start.Add(previewLifetime)
				}
				return start
			}
			conn := &nodeConn{done: make(chan struct{})}
			defer close(conn.done)
			s := &Server{}
			preview, err := s.openPreview(conn, previewRPC{Live: true}, &url.URL{Path: "/"}, now)
			if err != nil {
				t.Fatal(err)
			}
			client := &http.Client{Timeout: 3 * time.Second}
			defer client.CloseIdleConnections()
			// Establish a keep-alive connection before jumping the wall clock.
			res, err := client.Head(preview.URL)
			if err != nil {
				t.Fatal(err)
			}
			res.Body.Close()
			if res.StatusCode != http.StatusNotFound {
				t.Fatalf("unauthenticated status %d", res.StatusCode)
			}
			slept.Store(true)
			if name == "first request on wake" {
				req, err := http.NewRequest(http.MethodGet, preview.URL, nil)
				if err != nil {
					t.Fatal(err)
				}
				req.AddCookie(&http.Cookie{Name: "lasagna_live", Value: preview.Key})
				// The listener can also close before the request arrives.
				if res, err := client.Do(req); err == nil {
					res.Body.Close()
					if res.StatusCode != http.StatusNotFound {
						t.Fatalf("expired request reached preview handler: %d", res.StatusCode)
					}
				}
			}
			deadline := time.Now().Add(3 * time.Second)
			for {
				conn.mu.Lock()
				released := conn.previews == 0
				conn.mu.Unlock()
				if released {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("expired preview still held a listener")
				}
				time.Sleep(10 * time.Millisecond)
			}
		})
	}
}
