package daemon

import (
	"github.com/vaibhavkaul/lasagna/internal/api"
	"testing"
)

func TestGitHubForWork(t *testing.T) {
	const pr = "https://github.com/Acme/quiz/pull/1/changes?tab=diff#file"
	for _, tt := range []struct{ input, summary, linked, pull string }{
		{pr, "", "", "1"}, {"quiz", "See [the PR](" + pr + ")", "", "1"}, {"quiz", "take over " + pr, "", "1"}, {"quiz", "", pr, "1"},
		{"https://github.com/Acme/quiz.git", "", "", ""},
	} {
		got, err := githubForWork(api.Work{Summary: tt.summary, LinkedPRs: []api.PR{{URL: tt.linked}}}, tt.input)
		if err != nil || got.name != "quiz" || got.origin != "https://github.com/Acme/quiz.git" || got.pull != tt.pull {
			t.Errorf("%+v => %+v %v", tt, got, err)
		}
	}
	for _, bad := range []string{"https://github.com.evil/a/b", "https://github.com@evil.com/a/b", "https://github.com:443/a/b", "https://github.com/a/b%2Fc", "https://github.com/a/../b", "https://github.com/a/b/pull/-2", "https://github.com/a/b/pull/1/files/../../..", "https://github.com/a/-option", "http://github.com/a/b", "file:///tmp/a", "/tmp/checkout", "../foo", "a/b"} {
		if _, err := githubForWork(api.Work{}, bad); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	if _, err := githubForWork(api.Work{Summary: pr + " https://github.com/someone/quiz"}, "quiz"); err == nil {
		t.Fatal("ambiguous repo inferred")
	}
	if got, err := githubForWork(api.Work{Summary: pr}, "other"); err != nil || got.origin != "" {
		t.Fatal("unrelated link inferred")
	}
}
