package daemon

import (
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/cloud"
	"github.com/vaibhavkaul/lasagna/internal/helpers"
)

// UseProvider points every provider at f and makes a new machine's waits
// short, for tests; restore puts things back.
func UseProvider(f func(name, key string) cloud.Provider) (restore func()) {
	old, oldPoll := newProvider, pollEvery
	newProvider, pollEvery = f, 10*time.Millisecond
	return func() { newProvider, pollEvery = old, oldPoll }
}

// MarkRoutes is markRoutes, for tests.
func (s *Server) MarkRoutes(work string, items []api.ChatItem) []api.ChatItem {
	return s.markRoutes(work, items)
}

// UseNodeFeatures makes the features this daemon tells its main f, as an
// older node's would be (tests); restore puts them back.
func UseNodeFeatures(f []string) (restore func()) {
	old := nodeFeatures
	nodeFeatures = f
	return func() { nodeFeatures = old }
}

// WatchStartsAfter runs the start watchdog as if d had passed.
func (s *Server) WatchStartsAfter(d time.Duration) { s.watchStarts(time.Now().Add(d)) }

// UseHelperFinder makes the daemon find brigade and the other CLIs with
// f (tests); restore puts things back.
func UseHelperFinder(f func() helpers.Finder) (restore func()) {
	old := helperFinder
	helperFinder = f
	return func() { helperFinder = old }
}

// UseAWS points the AWS provider at f.
func UseAWS(f func(set api.AWSSettings) cloud.Provider) (restore func()) {
	old := newAWS
	newAWS = f
	return func() { newAWS = old }
}

// MachineInvite is the invite a cloud machine joins with, through its
// tunnel or relay (tests).
func (s *Server) MachineInvite(name string) string {
	code, err := s.newInvite(name, false)
	if err != nil {
		panic(err)
	}
	return code
}

// ListensOnNetwork reports whether the network listener is up (tests).
func (s *Server) ListensOnNetwork() bool {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	return s.web.srv != nil
}

// HashToken is how the store keeps a node token (tests).
func HashToken(t string) string { return hashToken(t) }

// UseNodeCertRenewal makes a node renew its certificate when less than
// before is left, looking every every (tests); restore puts them back.
func UseNodeCertRenewal(before, every time.Duration) (restore func()) {
	ob, oe := nodeCertRenewBefore, nodeCertCheckEvery
	nodeCertRenewBefore, nodeCertCheckEvery = before, every
	return func() { nodeCertRenewBefore, nodeCertCheckEvery = ob, oe }
}

// UseAgentMovePoll makes a move waiting for its agent's turn to end look
// every d (tests); restore puts it back.
func UseAgentMovePoll(d time.Duration) (restore func()) {
	old := agentMovePoll
	agentMovePoll = d
	return func() { agentMovePoll = old }
}

// RefreshPlanPRs is the projects' part of a refresh.
func (s *Server) RefreshPlanPRs() { s.refreshPlanPRs(nil) }
