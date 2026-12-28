package daemon_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

func TestJoinedWorkListeners(t *testing.T) {
	c, addr, addr2, disconnect := twoAPIServers(t)
	defer disconnect()
	for _, tc := range []struct {
		work string
		addr string
	}{{"mini:w1", addr}, {"mini:w2", addr2}} {
		req, err := http.NewRequest(http.MethodGet, c.Base+"/works/"+url.PathEscape(tc.work)+"/servers/listeners", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+c.Token)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var list []struct {
			URL      string `json:"url"`
			Name     string `json:"name"`
			Up       bool   `json:"up"`
			Detected bool   `json:"detected"`
			PID      int    `json:"pid"`
		}
		err = json.NewDecoder(res.Body).Decode(&list)
		res.Body.Close()
		if res.StatusCode != http.StatusOK || err != nil {
			t.Fatalf("listeners %s: status %d, error %v", tc.work, res.StatusCode, err)
		}
		if len(list) != 1 || list[0].URL != "http://"+tc.addr || list[0].Name == "" || !list[0].Up || !list[0].Detected || list[0].PID <= 0 {
			t.Fatalf("listeners %s = %+v", tc.work, list)
		}
		// The existing servers route remains available through the same proxy.
		req, err = http.NewRequest(http.MethodGet, c.Base+"/works/"+url.PathEscape(tc.work)+"/servers", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+c.Token)
		res, err = http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var servers []api.WorkServer
		err = json.NewDecoder(res.Body).Decode(&servers)
		res.Body.Close()
		if res.StatusCode != http.StatusOK || err != nil || len(servers) == 0 {
			t.Fatalf("servers %s: status %d, list %+v, error %v", tc.work, res.StatusCode, servers, err)
		}
	}
}
