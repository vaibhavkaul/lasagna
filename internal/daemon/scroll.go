package daemon

import (
	"strconv"
	"strings"

	"github.com/vaibhavkaul/lasagna/internal/tmux"
)

// Scrolling a work's agent pane works the way tmux's own wheel does in a
// terminal: scrolling up puts the pane in copy mode (with -e, so scrolling
// back to the bottom leaves it) and scrolls its history; the viewer's
// frames then show that part of the history; typing anything leaves copy
// mode first.
//
// tmux 3.4 added capture-pane -M (capture a mode's screen), but tmux 3.8
// still captures the live screen with it when the mode is copy mode, so
// frames read the scrolled-to lines from the history by their offset
// instead (-S/-E), which every tmux Lasagna supports does the same way.

// scrollPane scrolls a pane's history lines back (negative) or forward. Up
// enters copy mode first, which does nothing when it's in it already; down
// past the bottom leaves it. Scrolling down a pane that isn't scrolled back
// does nothing (tmux says it is "not in a mode"). It reports whether tmux
// took it.
func (s *Server) scrollPane(pane string, lines int) bool {
	var err error
	if lines < 0 {
		_, err = s.Tmux.Run("copy-mode", "-e", "-t", pane,
			";", "send-keys", "-t", pane, "-X", "-N", strconv.Itoa(-lines), "scroll-up")
	} else {
		_, err = s.Tmux.Run("send-keys", "-t", pane, "-X", "-N", strconv.Itoa(lines), "scroll-down")
	}
	return err == nil
}

// leaveMode takes a pane out of copy mode (or any other mode) if it is in
// one, in one tmux call, so what is typed next reaches the agent.
func (s *Server) leaveMode(pane string) {
	_, _ = s.Tmux.Run("if-shell", "-F", "-t", pane, "#{pane_in_mode}",
		"send-keys -t "+tmux.Quote(pane)+" -X cancel")
}

// captureView is capture for a viewer: while the pane is scrolled back, its
// lines are the ones it is scrolled to, and the cursor is hidden.
func (s *Server) captureView(pane string) (Screen, error) {
	sc, err := s.capture(pane)
	if err != nil || !sc.Scrolled {
		return sc, err
	}
	out, err := s.Tmux.Run("capture-pane", "-p", "-e", "-t", pane,
		"-S", strconv.Itoa(-sc.Back), "-E", strconv.Itoa(sc.Rows-1-sc.Back))
	if err != nil {
		return sc, nil // the live screen will do
	}
	sc.Text = strings.Split(strings.TrimRight(out, "\n"), "\n")
	sc.Cursor = false
	return sc, nil
}
