package daemon

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/store"
)

const (
	controlLifetime    = 5 * time.Minute
	controlHeartbeat   = 4 * time.Second
	controlStepTimeout = time.Minute
)

func controlForbidden(message string) error {
	return &statusErr{http.StatusForbidden, errors.New(message)}
}

var (
	errControlClosed  = controlForbidden("Enable agent control in this work's local Mac preview first.")
	errControlSession = controlForbidden("Agent control requires this work's current local agent session.")
	errControlTimeout = controlForbidden("The preview step timed out. Re-enable agent control to continue.")
)

// controlBroker keeps grants and pending steps in memory. A Mac grant can
// poll or answer a step, and a lead launch can request one for its own work.
type controlBroker struct {
	mu     sync.Mutex
	grants map[string]*controlGrant
}

type controlGrant struct {
	token     string
	owner     store.AgentControlIdentity
	expires   time.Time
	heartbeat time.Time
	timer     *time.Timer
	pending   *pendingControlStep
}

type pendingControlStep struct {
	step     api.ControlStep
	ctx      context.Context
	deadline time.Time
	done     chan struct{}
	result   api.ControlObservation
	err      error
}

func (s *Server) openControl(ctx context.Context, id string) (api.ControlGrant, error) {
	owner, err := s.controlIdentity(ctx, id)
	if err != nil {
		return api.ControlGrant{}, err
	}
	b := &s.control
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return api.ControlGrant{}, err
	}
	b.revokeLocked(id, errControlClosed)
	if b.grants == nil {
		b.grants = make(map[string]*controlGrant)
	}
	now := time.Now()
	g := &controlGrant{token: rand.Text(), owner: owner, expires: now.Add(controlLifetime), heartbeat: now}
	b.grants[id] = g
	g.timer = time.AfterFunc(controlHeartbeat, func() { b.expire(id, g) })
	return api.ControlGrant{Grant: g.token}, nil
}

func (s *Server) controlIdentity(ctx context.Context, id string) (store.AgentControlIdentity, error) {
	if isRemote(id) || id == "" {
		return store.AgentControlIdentity{}, errControlSession
	}
	owner, err := s.Store.AgentControlIdentity(ctx, id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return store.AgentControlIdentity{}, errControlSession
		}
		return store.AgentControlIdentity{}, err
	}
	switch owner.Status {
	case api.StatusIdle, api.StatusWorking, api.StatusNeedsInput, api.StatusRunning:
		if owner.Agent != "" && owner.Terminal != "" && owner.Conversation != "" && owner.Launch != "" {
			// A hook may change activity status during a step without replacing its agent.
			owner.Status = ""
			return owner, nil
		}
	}
	return store.AgentControlIdentity{}, errControlSession
}

func (b *controlBroker) finishLocked(g *controlGrant, result api.ControlObservation, err error) {
	if p := g.pending; p != nil {
		g.pending = nil
		p.result, p.err = result, err
		close(p.done)
	}
}

func (b *controlBroker) revokeLocked(id string, err error) {
	if g := b.grants[id]; g != nil {
		delete(b.grants, id)
		g.timer.Stop()
		b.finishLocked(g, api.ControlObservation{}, err)
	}
}

func (b *controlBroker) revoke(id string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.revokeLocked(id, errControlClosed)
}

func (b *controlBroker) expire(id string, g *controlGrant) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.grants[id] != g {
		return
	}
	remaining := time.Until(minTime(g.expires, g.heartbeat.Add(controlHeartbeat)))
	if remaining <= 0 {
		b.revokeLocked(id, errControlClosed)
		return
	}
	g.timer.Reset(remaining)
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func controlTokenMatches(want, got string) bool {
	return got != "" && subtle.ConstantTimeCompare([]byte(want), []byte(got)) == 1
}

// liveLocked verifies that the local session still owns the grant. The
// database is read before taking the lock so revocation never waits for it.
func (b *controlBroker) liveLocked(id string, g *controlGrant, owner store.AgentControlIdentity, identityErr error) error {
	now := time.Now()
	if !now.Before(g.expires) || !now.Before(g.heartbeat.Add(controlHeartbeat)) {
		b.revokeLocked(id, errControlClosed)
		return errControlClosed
	}
	if identityErr != nil {
		if !errors.Is(identityErr, context.Canceled) && !errors.Is(identityErr, context.DeadlineExceeded) {
			b.revokeLocked(id, errControlSession)
		}
		return identityErr
	}
	if owner != g.owner {
		b.revokeLocked(id, errControlSession)
		return errControlSession
	}
	if p := g.pending; p != nil {
		if !now.Before(p.deadline) {
			b.revokeLocked(id, errControlTimeout)
			return errControlTimeout
		}
		if err := p.ctx.Err(); err != nil {
			b.finishLocked(g, api.ControlObservation{}, err)
		}
	}
	return nil
}

func (s *Server) pollControl(ctx context.Context, id, token string) (api.ControlPoll, error) {
	owner, identityErr := s.controlIdentity(ctx, id)
	b := &s.control
	b.mu.Lock()
	defer b.mu.Unlock()
	g := b.grants[id]
	if g == nil || !controlTokenMatches(g.token, token) {
		return api.ControlPoll{}, errControlClosed
	}
	if err := b.liveLocked(id, g, owner, identityErr); err != nil {
		return api.ControlPoll{}, err
	}
	g.heartbeat = time.Now()
	if p := g.pending; p != nil {
		step := p.step
		return api.ControlPoll{Step: &step}, nil
	}
	return api.ControlPoll{}, nil
}

func (s *Server) resultControl(ctx context.Context, id string, result api.ControlResult) error {
	owner, identityErr := s.controlIdentity(ctx, id)
	b := &s.control
	b.mu.Lock()
	defer b.mu.Unlock()
	g := b.grants[id]
	if g == nil || !controlTokenMatches(g.token, result.Grant) {
		return errControlClosed
	}
	if err := b.liveLocked(id, g, owner, identityErr); err != nil {
		return err
	}
	p := g.pending
	if p == nil || !controlTokenMatches(p.step.ID, result.ID) {
		return conflict("That preview step is no longer pending.")
	}
	if p.step.Action != "observe" && len(result.Screenshot) != 0 {
		return badRequest("Only an observe step can return a screenshot.")
	}
	b.finishLocked(g, result.ControlObservation, nil)
	return nil
}

func (s *Server) closeControl(id, token string) error {
	b := &s.control
	b.mu.Lock()
	defer b.mu.Unlock()
	if g := b.grants[id]; g != nil {
		if !controlTokenMatches(g.token, token) {
			return errControlClosed
		}
		b.revokeLocked(id, errControlClosed)
	}
	return nil
}

func (s *Server) beginControlStep(ctx context.Context, id, launch string, action api.ControlAction) (*pendingControlStep, error) {
	owner, identityErr := s.controlIdentity(ctx, id)
	b := &s.control
	b.mu.Lock()
	defer b.mu.Unlock()
	g := b.grants[id]
	if g == nil {
		return nil, errControlClosed
	}
	if !controlTokenMatches(g.owner.Launch, launch) {
		return nil, errControlSession
	}
	if err := b.liveLocked(id, g, owner, identityErr); err != nil {
		return nil, err
	}
	if g.pending != nil {
		return nil, conflict("A preview step is already waiting for review.")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	p := &pendingControlStep{
		step: api.ControlStep{ID: rand.Text(), ControlAction: action},
		ctx:  ctx, deadline: time.Now().Add(controlStepTimeout), done: make(chan struct{}),
	}
	g.pending = p
	return p, nil
}

func (s *Server) waitControlStep(ctx context.Context, id string, p *pendingControlStep) (api.ControlObservation, error) {
	timer := time.NewTimer(time.Until(p.deadline))
	defer timer.Stop()
	select {
	case <-p.done:
		return p.result, p.err
	case <-timer.C:
		b := &s.control
		b.mu.Lock()
		if g := b.grants[id]; g != nil && g.pending == p {
			b.revokeLocked(id, errControlTimeout)
		}
		b.mu.Unlock()
		return p.result, p.err
	case <-ctx.Done():
		b := &s.control
		b.mu.Lock()
		if g := b.grants[id]; g != nil && g.pending == p {
			b.finishLocked(g, api.ControlObservation{}, ctx.Err())
		}
		b.mu.Unlock()
		return api.ControlObservation{}, ctx.Err()
	}
}
