package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/setup"
)

// Settings > Approvals: what Lasagna approves without asking. They live in
// the machine's config, under approvals:. Approvals of a joined machine's
// works already go through its main (the main's UIs answer them), so a
// joined machine uses its main's settings, sent over their connection like
// the main's workflows; a main from before them sends none, and the
// joined machine then uses its own.

// FeatureApprovals says a node takes its main's Approvals settings
// ("approvals.set").
const FeatureApprovals = "approvals"

// mainApprovalsFile is where a joined machine keeps the settings its main
// sent.
const mainApprovalsFile = "approvals-main.json"

// approvalSettingsOf is a config's settings, with every value spelled out.
func approvalSettingsOf(c setup.Approvals) api.ApprovalSettings {
	out := api.ApprovalSettings{PRs: c.PRs, Tickets: c.Tickets, Repos: cleanNames(c.Repos, false), Spaces: cleanNames(c.Spaces, true)}
	switch out.PRs {
	case api.AutoDrafts, api.AutoAll:
	default:
		out.PRs = api.AutoAsk
	}
	if out.Tickets != api.AutoAll {
		out.Tickets = api.AutoAsk
	}
	return out
}

// cleanNames trims names, keeps each once (upper case for Jira spaces) and
// sorts them; never nil.
func cleanNames(names []string, upper bool) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, n := range names {
		n = strings.TrimSpace(n)
		if upper {
			n = strings.ToUpper(n)
		}
		if n == "" || seen[strings.ToLower(n)] {
			continue
		}
		seen[strings.ToLower(n)] = true
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// mainApprovals is the settings this machine's main sent, if it joined one
// that sends them.
func (s *Server) mainApprovals() (api.ApprovalSettings, bool) {
	if s.config().Remote.Main == "" {
		return api.ApprovalSettings{}, false
	}
	b, err := os.ReadFile(filepath.Join(s.StateDir, mainApprovalsFile))
	if err != nil {
		return api.ApprovalSettings{}, false
	}
	var c setup.Approvals
	if json.Unmarshal(b, &c) != nil {
		return api.ApprovalSettings{}, false
	}
	a := approvalSettingsOf(c)
	a.FromMain = true
	return a, true
}

// ApprovalSettings is the settings this machine's works use.
func (s *Server) ApprovalSettings() api.ApprovalSettings {
	if a, ok := s.mainApprovals(); ok {
		return a
	}
	return approvalSettingsOf(s.config().Approvals)
}

// errMainApprovals refuses a change on a machine that uses its main's.
var errMainApprovals = errors.New("this machine uses its main's Approvals settings: change them on the main")

// SetApprovalSettings saves the settings in the machine's config and sends
// them to the joined machines.
func (s *Server) SetApprovalSettings(req api.ApprovalSettings) (api.ApprovalSettings, error) {
	if _, ok := s.mainApprovals(); ok {
		return api.ApprovalSettings{}, errMainApprovals
	}
	switch req.PRs {
	case "", api.AutoAsk, api.AutoDrafts, api.AutoAll:
	default:
		return api.ApprovalSettings{}, errors.New(`prs is "ask", "drafts" or "all"`)
	}
	switch req.Tickets {
	case "", api.AutoAsk, api.AutoAll:
	default:
		return api.ApprovalSettings{}, errors.New(`tickets is "ask" or "all"`)
	}
	cfg, err := setup.Load(s.StateDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return api.ApprovalSettings{}, err
	}
	a := approvalSettingsOf(setup.Approvals{PRs: req.PRs, Tickets: req.Tickets, Repos: req.Repos, Spaces: req.Spaces})
	cfg.Approvals = setup.Approvals{Repos: a.Repos, Spaces: a.Spaces}
	if a.PRs != api.AutoAsk {
		cfg.Approvals.PRs = a.PRs
	}
	if a.Tickets != api.AutoAsk {
		cfg.Approvals.Tickets = a.Tickets
	}
	if err := setup.Save(s.StateDir, cfg); err != nil {
		return api.ApprovalSettings{}, err
	}
	go s.pushApprovals()
	return a, nil
}

// autoApproves says whether an approval of kind may skip the user's yes:
// the work's own setting first, then Settings > Approvals with its repos
// (for a PR) or Jira spaces (for a ticket). scope is the repo or space.
func (s *Server) autoApproves(w api.Work, kind, scope string, draft bool) bool {
	switch w.AutoApprove {
	case api.AutoOff:
		return false
	case api.AutoOn:
		return true
	}
	set := s.ApprovalSettings()
	var limits []string
	switch kind {
	case api.ApprovalPR:
		if set.PRs != api.AutoAll && !(set.PRs == api.AutoDrafts && draft) {
			return false
		}
		limits = set.Repos
	case api.ApprovalTicket:
		if set.Tickets != api.AutoAll {
			return false
		}
		limits = set.Spaces
	default:
		return false
	}
	if len(limits) == 0 {
		return true
	}
	for _, l := range limits {
		if strings.EqualFold(l, scope) {
			return true
		}
	}
	return false
}

// SetAutoApprove sets a work's own Approvals setting: api.AutoOn, AutoOff
// or "" for Settings > Approvals.
func (s *Server) SetAutoApprove(id, v string) (api.Work, error) {
	switch v {
	case "", api.AutoOn, api.AutoOff:
	default:
		return api.Work{}, errors.New(`auto_approve is "on", "off" or ""`)
	}
	s.changing.Lock()
	defer s.changing.Unlock()
	if err := s.Store.SetAutoApprove(id, v); err != nil {
		return api.Work{}, err
	}
	w, err := s.Get(id)
	if err == nil {
		s.publish("updated", w)
	}
	return w, err
}

// pushApprovals sends the settings to every connected node that takes
// them.
func (s *Server) pushApprovals() {
	nodes, err := s.Nodes()
	if err != nil {
		return
	}
	for _, n := range nodes {
		if n.Connected && n.HasFeature(FeatureApprovals) {
			s.pushApprovalsTo(n)
		}
	}
}

// pushApprovalsTo sends this machine's settings to one node.
func (s *Server) pushApprovalsTo(n api.Node) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, _ = s.Call(ctx, n.ID, "approvals.set", s.config().Approvals)
}

// setMainApprovals keeps the settings the main sent.
func (s *Server) setMainApprovals(body json.RawMessage) error {
	var c setup.Approvals
	if err := json.Unmarshal(body, &c); err != nil {
		return err
	}
	b, _ := json.Marshal(c)
	return os.WriteFile(filepath.Join(s.StateDir, mainApprovalsFile), b, 0o600)
}

func (s *Server) approvalSettingsHandler(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.ApprovalSettings())
}

func (s *Server) setApprovalSettingsHandler(w http.ResponseWriter, r *http.Request) {
	var req api.ApprovalSettings
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	a, err := s.SetApprovalSettings(req)
	if errors.Is(err, errMainApprovals) {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	reply(w, http.StatusOK, a, err)
}
