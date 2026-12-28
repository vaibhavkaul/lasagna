package store

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// areasSchema keeps the sidebar's areas and where each work is. A work
// with no place is in Unsorted. Places are keyed by work id, a joined
// machine's works ("<node>:<id>") included, and stay when a work is
// completed, so reopening it puts it back.
const areasSchema = `
CREATE TABLE IF NOT EXISTS areas (
	id        TEXT PRIMARY KEY,
	name      TEXT NOT NULL,
	color     TEXT NOT NULL,
	position  INTEGER NOT NULL DEFAULT 0,
	collapsed INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS work_places (
	work_id  TEXT PRIMARY KEY,
	area     TEXT NOT NULL DEFAULT '',
	position INTEGER NOT NULL DEFAULT 0
);`

// PrioritizeWork sets a work's priority (empty clears it), keeping its
// place.
func (s *Store) PrioritizeWork(id, priority string) error {
	_, err := s.db.Exec(`INSERT INTO work_places (work_id, priority) VALUES (?, ?)
		ON CONFLICT (work_id) DO UPDATE SET priority = excluded.priority`, id, priority)
	return err
}

// ErrNoArea means no area has that id.
var ErrNoArea = errors.New("no such area")

// Areas is every area, in order, and every work's place.
func (s *Store) Areas() (api.Areas, error) {
	out := api.Areas{Areas: []api.Area{}, Places: map[string]api.Place{}}
	rows, err := s.db.Query(`SELECT id, name, color, position, collapsed FROM areas ORDER BY position, id`)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var a api.Area
		if err := rows.Scan(&a.ID, &a.Name, &a.Color, &a.Position, &a.Collapsed); err != nil {
			rows.Close()
			return out, err
		}
		out.Areas = append(out.Areas, a)
	}
	rows.Close()
	rows, err = s.db.Query(`SELECT work_id, area, position, priority FROM work_places`)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var p api.Place
		if err := rows.Scan(&id, &p.Area, &p.Position, &p.Priority); err != nil {
			return out, err
		}
		out.Places[id] = p
	}
	return out, rows.Err()
}

// AddArea adds an area after the others.
func (s *Store) AddArea(name, color string) (api.Area, error) {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	a := api.Area{ID: "ar-" + hex.EncodeToString(b), Name: name, Color: color}
	err := s.db.QueryRow(`INSERT INTO areas (id, name, color, position) VALUES (?, ?, ?, (SELECT COALESCE(MAX(position), 0) + 1 FROM areas)) RETURNING position`,
		a.ID, a.Name, a.Color).Scan(&a.Position)
	return a, err
}

// UpdateArea saves an area's name, colour and whether it's collapsed.
func (s *Store) UpdateArea(a api.Area) error {
	res, err := s.db.Exec(`UPDATE areas SET name = ?, color = ?, collapsed = ? WHERE id = ?`, a.Name, a.Color, a.Collapsed, a.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNoArea
	}
	return nil
}

// DeleteArea removes an area; its works go to Unsorted.
func (s *Store) DeleteArea(id string) error {
	return s.tx(func(tx *sql.Tx) error {
		res, err := tx.Exec(`DELETE FROM areas WHERE id = ?`, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNoArea
		}
		_, err = tx.Exec(`UPDATE work_places SET area = '' WHERE area = ?`, id)
		return err
	})
}

// OrderAreas numbers the areas in the order given; ones left out keep
// their place after them.
func (s *Store) OrderAreas(ids []string) error {
	return s.tx(func(tx *sql.Tx) error {
		for i, id := range ids {
			if _, err := tx.Exec(`UPDATE areas SET position = ? WHERE id = ?`, i+1, id); err != nil {
				return err
			}
		}
		_, err := tx.Exec(`UPDATE areas SET position = position + ? WHERE id NOT IN (SELECT value FROM json_each(?))`, len(ids), jsonList(ids))
		return err
	})
}

// SetPlaces saves where works are.
func (s *Store) SetPlaces(places map[string]api.Place) error {
	return s.tx(func(tx *sql.Tx) error {
		for id, p := range places {
			if _, err := tx.Exec(`INSERT INTO work_places (work_id, area, position) VALUES (?, ?, ?)
				ON CONFLICT (work_id) DO UPDATE SET area = excluded.area, position = excluded.position`, id, p.Area, p.Position); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) tx(f func(*sql.Tx) error) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	if err := f(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}
