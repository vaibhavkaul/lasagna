package links

import (
	"encoding/json"
	"slices"
	"testing"
)

// A check that passed when it ran again isn't failing, and neither is one
// that waits for approvals.
func TestChecks(t *testing.T) {
	for _, tc := range []struct {
		checks, ci string
		failing    []string
	}{
		{`{"name":"policy","conclusion":"FAILURE","status":"COMPLETED","startedAt":"2026-01-01T10:00:00Z"},
		  {"name":"policy","conclusion":"SUCCESS","status":"COMPLETED","startedAt":"2026-01-01T11:00:00Z"},
		  {"name":"Requires 2 Approvals","conclusion":"FAILURE","status":"COMPLETED"}`, "passing", nil},
		// An old run done again fails later than the newest one passed.
		{`{"name":"policy","conclusion":"FAILURE","status":"COMPLETED","startedAt":"2026-01-01T11:00:00Z","detailsUrl":"https://github.com/acme/api/actions/runs/998/job/3"},
		  {"name":"policy","conclusion":"SUCCESS","status":"COMPLETED","startedAt":"2026-01-01T10:00:00Z","detailsUrl":"https://github.com/acme/api/actions/runs/1001/job/2"}`, "passing", nil},
		{`{"name":"policy","conclusion":"SUCCESS","status":"COMPLETED","startedAt":"2026-01-01T10:00:00Z"},
		  {"name":"policy","conclusion":"FAILURE","status":"COMPLETED","startedAt":"2026-01-01T11:00:00Z"}`, "failing", []string{"policy"}},
	} {
		var it prJSON
		if err := json.Unmarshal([]byte(`{"state":"OPEN","statusCheckRollup":[`+tc.checks+`]}`), &it); err != nil {
			t.Fatal(err)
		}
		if pr := it.pr(); pr.CI != tc.ci || !slices.Equal(pr.Failing, tc.failing) {
			t.Errorf("ci %q, failing %v; want %q, %v", pr.CI, pr.Failing, tc.ci, tc.failing)
		}
	}
}
