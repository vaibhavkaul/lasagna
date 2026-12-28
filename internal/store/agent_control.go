package store

import (
	"context"
	"database/sql"
	"errors"
)

// AgentControlIdentity is the local lead's current lifecycle and conversation.
// Launch is intentionally kept out of API work records.
type AgentControlIdentity struct {
	Status       string
	Agent        string
	Terminal     string
	Conversation string
	Launch       string
}

func (s *Store) AgentControlIdentity(ctx context.Context, id string) (AgentControlIdentity, error) {
	var identity AgentControlIdentity
	err := s.db.QueryRowContext(ctx, `SELECT status, agent, session, COALESCE(agent_session_id, ''), COALESCE(agent_launch_id, '')
		FROM works WHERE id = ?`, id).Scan(&identity.Status, &identity.Agent, &identity.Terminal, &identity.Conversation, &identity.Launch)
	if errors.Is(err, sql.ErrNoRows) {
		return AgentControlIdentity{}, ErrNotFound
	}
	return identity, err
}
