package daemon

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/cloud"
)

// Sleeping and waking a Lasagna machine. The box can't keep itself awake
// (its own daemon would reset the idle timer forever), so this Mac decides:
// it keeps the box awake while any of its works is running or waiting on
// the person, lets it sleep SleepMinutes after the last one goes idle, and
// wakes it for a new work, an opened work, a message or approval, or
// anything else the main sends one of its works. A machine has no 24-hour
// cap: each keep-alive also restarts the provider's lifetime countdown.

const (
	// machineBackstopMinutes is the provider's own idle stop for a
	// machine: it only acts when this Mac has stopped looking (asleep, or
	// gone), and leaves agents a few hours.
	machineBackstopMinutes = 240
	// machineLifetime is the lifetime countdown, restarted while busy.
	machineLifetime = 86400
)

var (
	// lifeEvery is how often the lifecycle loop looks at the machines.
	lifeEvery = time.Minute
	// wakeGrace keeps a machine awake after a wake or a stage, before its
	// works have had a chance to start.
	wakeGrace = 5 * time.Minute
)

// machineBusy reports whether any of a joined machine's works is running
// or waiting on the person, as it last said. A work still starting while
// the machine's Claude isn't signed in isn't busy: its agent sits at
// Claude's login and would keep the box awake for nothing.
func (s *Server) machineBusy(name string) bool {
	blocked := s.claudeSignedOut(name)
	nodeWorksMu.Lock()
	defer nodeWorksMu.Unlock()
	for _, nw := range s.nodeWorksLocked() {
		if nw.name != name {
			continue
		}
		for _, w := range nw.works {
			switch {
			case w.Status == api.StatusStarting && (w.Agent == "" || w.Agent == "claude") && blocked && len(w.Approvals) == 0:
			case w.Status == api.StatusWorking, w.Status == api.StatusStarting, w.Status == api.StatusNeedsInput,
				w.Status == api.StatusRunning, len(w.Approvals) > 0:
				return true
			}
		}
	}
	return false
}

// claudeSignedOut says a machine's Claude isn't signed in: its node says
// Claude is logged out, or the machine's last sign-in probe found it
// signed out or its token refused.
func (s *Server) claudeSignedOut(name string) bool {
	if s.Store != nil {
		if n, err := s.Store.FindNode(name); err == nil {
			h := s.hub()
			h.mu.Lock()
			nc := h.conns[n.ID]
			h.mu.Unlock()
			if nc != nil {
				nc.mu.Lock()
				out := slices.Contains(nc.logins, api.ClaudeLoggedOut)
				nc.mu.Unlock()
				if out {
					return true
				}
			}
		}
	}
	id, ok := s.machineByNode(name)
	if !ok {
		return false
	}
	rec, _ := s.boxRecord(id)
	switch rec.Machine.SignIn.Claude.State {
	case api.SignInNone, api.SignInFailed:
		return true
	}
	return false
}

// KeepMachines runs the lifecycle loop until ctx ends; the daemon starts
// it.
func (s *Server) KeepMachines(ctx context.Context) {
	s.RestoreMachines()
	t := time.NewTicker(lifeEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		for _, id := range s.boxIDs() {
			s.lifeTick(id, time.Now())
		}
	}
}

// lifeTick is one look at one machine.
func (s *Server) lifeTick(id string, now time.Time) {
	rec, ok := s.boxRecord(id)
	if !ok || !rec.isMachine() || rec.Provider == cloud.SSHProviderName || rec.Pending != "" {
		return
	}
	p := s.provider(rec.Provider)
	if p == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), listTimeout)
	m, err := p.Get(ctx, id)
	cancel()
	if err != nil {
		return
	}
	mr := rec.Machine
	if m.State == cloud.Stopped && mr.Asleep {
		if why := s.changedWhileAsleep(mr); why != "" {
			debugf("machine %s: waking: %s", mr.Name, why)
			go func() { _ = s.WakeMachine(context.Background(), id) }()
		}
		return
	}
	if m.State != cloud.Running {
		if m.State == cloud.Stopped && !mr.Asleep {
			// Stopped by the provider's backstop, or by hand.
			s.stopTransport(id)
			s.markAsleep(id, mr.Name)
		}
		return
	}
	busy := s.machineBusy(mr.Name) || s.machineRunning(id) || s.boxBusy(id) > 0 ||
		now.Sub(time.Unix(mr.LastBusy, 0)) < wakeGrace
	if busy {
		kctx, kcancel := context.WithTimeout(context.Background(), listTimeout)
		_ = p.KeepAlive(kctx, id)
		if lc, ok := p.(cloud.Lifecycle); ok && now.Sub(time.Unix(mr.LifecycleAt, 0)) > 30*time.Minute {
			if lc.SetLifecycle(kctx, id, machineBackstopMinutes, machineLifetime) == nil {
				s.updateMachine(id, func(m *machineRecord) { m.LifecycleAt = now.Unix() })
			}
		}
		kcancel()
		if s.machineBusy(mr.Name) {
			s.updateMachine(id, func(m *machineRecord) { m.LastBusy, m.Asleep = now.Unix(), false })
		}
		return
	}
	if mr.Asleep {
		s.updateMachine(id, func(m *machineRecord) { m.Asleep = false })
	}
	if mr.SleepMinutes > 0 && now.Sub(time.Unix(mr.LastBusy, 0)) >= time.Duration(mr.SleepMinutes)*time.Minute {
		_ = s.SleepMachine(id)
	}
}

// SleepMachine stops a machine whose works are idle.
func (s *Server) SleepMachine(id string) error {
	rec, ok := s.boxRecord(id)
	if !ok || !rec.isMachine() {
		return badRequest("not a Lasagna machine")
	}
	p := s.provider(rec.Provider)
	if p == nil {
		return badRequest(rec.Provider + " isn't set up")
	}
	s.stopTransport(id)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := p.Stop(ctx, id); err != nil {
		return err
	}
	s.markAsleep(id, rec.Machine.Name)
	s.forgetMachines()
	return nil
}

// WakeMachine starts a sleeping machine and brings it back: its ssh
// login, its daemon (a Daytona box has no systemd, and the daemon dies on
// every stop), the tunnel or relay, and its connection to this daemon.
func (s *Server) WakeMachine(ctx context.Context, id string) error {
	rec, ok := s.boxRecord(id)
	if !ok || !rec.isMachine() {
		return badRequest("not a Lasagna machine")
	}
	p := s.machineProvider(rec.Provider)
	if p == nil {
		return badRequest(rec.Provider + " isn't set up")
	}
	if rec.Provider != cloud.SSHProviderName {
		wctx, cancel := context.WithTimeout(ctx, wakeTimeout+time.Minute)
		err := s.wakeBox(wctx, p, id, true)
		cancel()
		if err != nil {
			return err
		}
	}
	s.updateMachine(id, func(m *machineRecord) {
		m.Asleep, m.LastBusy, m.WokeAt = false, time.Now().Unix(), time.Now().Unix()
	})
	if _, on := s.machineNode(rec.Machine.Name); on && s.transportUp(id) {
		return nil
	}
	// sshd comes up a little after the box reads as running.
	for try := 0; ; try++ {
		out, err := s.boxSSH(ctx, p, id, cloud.DaemonScript(false), nil)
		if err == nil {
			break
		}
		if try >= 12 || ctx.Err() != nil {
			return fmt.Errorf("its daemon didn't start: %s", tail(out, 5))
		}
		select {
		case <-ctx.Done():
		case <-time.After(5 * time.Second):
		}
	}
	if err := s.startTransport(p, id, time.Minute); err != nil {
		return err
	}
	deadline := time.Now().Add(connectWait)
	for time.Now().Before(deadline) {
		if _, on := s.machineNode(rec.Machine.Name); on {
			s.forgetMachines()
			// Before returning, so a message that woke it finds its agent.
			s.resumeAfterWake(id)
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return fmt.Errorf("%s woke but its daemon didn't connect within %s", rec.Machine.Name, connectWait)
}

// wakeSettle is how long after a wake its agents may still be getting to
// their prompts: a message sent meanwhile goes in as a delivery.
var wakeSettle = 2 * time.Minute

// justWoke says a joined machine is a Lasagna machine that woke within
// wakeSettle.
func (s *Server) justWoke(name string) bool {
	id, ok := s.machineByNode(name)
	if !ok {
		return false
	}
	rec, _ := s.boxRecord(id)
	return rec.Machine.WokeAt > 0 && time.Since(time.Unix(rec.Machine.WokeAt, 0)) < wakeSettle
}

// machineByNode finds the Lasagna machine a joined node is, by name.
func (s *Server) machineByNode(name string) (string, bool) {
	for _, id := range s.boxIDs() {
		if rec, ok := s.boxRecord(id); ok && rec.isMachine() && rec.Machine.Name == name {
			return id, true
		}
	}
	return "", false
}

// wakeForNode wakes the machine a disconnected node is, when it is one,
// for something sent to one of its works, and reports whether the node is
// connected after.
func (s *Server) wakeForNode(ctx context.Context, name string) bool {
	id, ok := s.machineByNode(name)
	if !ok {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, wakeTimeout+2*time.Minute)
	defer cancel()
	if err := s.WakeMachine(ctx, id); err != nil {
		debugf("machine %s: waking for its work: %v", name, err)
		return false
	}
	_, on := s.machineNode(name)
	return on
}

// signOutMachine signs a machine out of GitHub and its provisioned agent and forgets its
// node, before it's deleted (or, for an SSH host, forgotten).
func (s *Server) signOutMachine(p cloud.Provider, id string) {
	rec, ok := s.boxRecord(id)
	if !ok || !rec.isMachine() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if m, err := p.Get(ctx, id); err == nil && m.State == cloud.Running {
		for _, agent := range rec.Machine.selectedAgents() {
			_, _ = s.boxSSH(ctx, p, id, cloud.MachineSignOutScript(agent), nil)
		}
	}
	s.stopTransport(id)
	if _, err := s.Store.FindNode(rec.Machine.Name); err == nil {
		_ = s.RemoveNode(rec.Machine.Name)
	}
}
