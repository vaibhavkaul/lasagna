package dialog

import (
	"strings"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// A guest is labeled as one, and as simulated, in the popup's list.
func TestTeammateLinesGuest(t *testing.T) {
	head, detail := TeammateLines(api.Teammate{Login: "mkovacs", Name: "Mira Kovacs", Source: api.SourceGuest,
		Repos: []string{"quill-db/quill"}, ReadComments: 382, Updated: 1, Strength: api.StrengthStrong})
	if !strings.Contains(head, "@mkovacs GUEST") || len(detail) == 0 || !strings.Contains(detail[0], "simulated from 382 public review comments") {
		t.Fatalf("head %q detail %q", head, detail)
	}
	if head, _ := TeammateLines(api.Teammate{Login: "dortiz"}); strings.Contains(head, "GUEST") {
		t.Fatalf("teammate labeled a guest: %q", head)
	}
}
