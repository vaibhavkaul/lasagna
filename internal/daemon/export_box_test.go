package daemon

import (
	"context"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// CheckGoneBoxes is checkGoneBoxes, the background check's look for boxes
// the provider no longer has, for tests.
func (s *Server) CheckGoneBoxes(ctx context.Context) { s.checkGoneBoxes(ctx) }

// UseProjectBox makes subtasks' build boxes with f, for tests.
func (s *Server) UseProjectBox(f func(ctx context.Context, req api.NewMachine) (api.CloudBox, error)) {
	s.projectBox = f
}

// AdvanceProjects is advanceProjects, for tests that don't wait on it.
func (s *Server) AdvanceProjects() { s.advanceProjects() }

// SweepOwnBoxes is sweepOwnBoxes, for tests that don't wait on it.
func (s *Server) SweepOwnBoxes() { s.sweepOwnBoxes() }

// FirstPrompt is firstPrompt, what a work's agent is started with, for tests.
func (s *Server) FirstPrompt(w api.Work) string { return s.firstPrompt(w) }
