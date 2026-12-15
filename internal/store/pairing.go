package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// pairingSchema keeps each work's pair (one at most) and the items of the
// pair's thread, with questions put to other teammates from the composer.
// An item is kept whole as JSON: only the work and the order are queried.
const pairingSchema = `
CREATE TABLE IF NOT EXISTS pairings (
	work_id    TEXT PRIMARY KEY,
	login      TEXT NOT NULL,
	chattiness TEXT NOT NULL DEFAULT 'normal',
	started_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS pair_items (
	id      INTEGER PRIMARY KEY AUTOINCREMENT,
	work_id TEXT NOT NULL,
	data    TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS pair_items_work ON pair_items (work_id);`

func (s *Store) openPairing() error {
	if _, err := s.db.Exec(pairingSchema); err != nil {
		return err
	}
	// auto_send is when auto-send was turned on (0 is off): it takes the
	// concerns and questions raised since.
	if err := addColumn(s.db, "pairings", "auto_send", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		return err
	}
	// An answer being written when the daemon stopped never comes.
	rows, err := s.db.Query(`SELECT id, data FROM pair_items WHERE data LIKE '%"thinking"%'`)
	if err != nil {
		return err
	}
	var stuck []api.PairItem
	for rows.Next() {
		var n int64
		var data string
		if err := rows.Scan(&n, &data); err != nil {
			rows.Close()
			return err
		}
		var it api.PairItem
		if json.Unmarshal([]byte(data), &it) == nil {
			it.ID = fmt.Sprintf("pi-%d", n)
			stuck = append(stuck, it)
		}
	}
	rows.Close()
	for _, it := range stuck {
		if it.State == api.PairThinking {
			it.State, it.Error = api.PairFailed, "Lasagna stopped while this was being written. Ask again."
		}
		if it.WhyState == api.PairThinking {
			it.WhyState = api.PairFailed
		}
		if err := s.UpdatePairItem(it); err != nil {
			return err
		}
	}
	return nil
}

// ErrNoPairItem means no pair item has that id.
var ErrNoPairItem = errors.New("no such pair item")

// SetPairing records a work's pair: a new one, or the same with a new
// chattiness. started is kept when the login stays the same.
func (s *Store) SetPairing(work, login, chattiness string, started int64) error {
	_, err := s.db.Exec(`INSERT INTO pairings (work_id, login, chattiness, started_at) VALUES (?, ?, ?, ?)
		ON CONFLICT (work_id) DO UPDATE SET chattiness = excluded.chattiness,
			started_at = CASE WHEN pairings.login = excluded.login THEN pairings.started_at ELSE excluded.started_at END,
			login = excluded.login`, work, login, chattiness, started)
	return err
}

// Pairing is a work's pair: its login, chattiness and when it started.
// ok is false when no one pairs on it.
func (s *Store) Pairing(work string) (login, chattiness string, started int64, ok bool, err error) {
	err = s.db.QueryRow(`SELECT login, chattiness, started_at FROM pairings WHERE work_id = ?`, work).Scan(&login, &chattiness, &started)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", 0, false, nil
	}
	return login, chattiness, started, err == nil, err
}

// Pairings are every work's pair login, by work id.
func (s *Store) Pairings() (map[string]string, error) {
	rows, err := s.db.Query(`SELECT work_id, login FROM pairings`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var w, l string
		if err := rows.Scan(&w, &l); err != nil {
			return nil, err
		}
		out[w] = l
	}
	return out, rows.Err()
}

// SetPairAutoSend turns a work's auto-send on (since, a time) or off (0).
func (s *Store) SetPairAutoSend(work string, since int64) error {
	_, err := s.db.Exec(`UPDATE pairings SET auto_send = ? WHERE work_id = ?`, since, work)
	return err
}

// PairAutoSends are the works with auto-send on, and since when.
func (s *Store) PairAutoSends() (map[string]int64, error) {
	rows, err := s.db.Query(`SELECT work_id, auto_send FROM pairings WHERE auto_send > 0`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var w string
		var since int64
		if err := rows.Scan(&w, &since); err != nil {
			return nil, err
		}
		out[w] = since
	}
	return out, rows.Err()
}

// EndPairing takes a work's pair off. Its thread stays.
func (s *Store) EndPairing(work string) error {
	_, err := s.db.Exec(`DELETE FROM pairings WHERE work_id = ?`, work)
	return err
}

// AddPairItem records an item and returns it with its id.
func (s *Store) AddPairItem(it api.PairItem) (api.PairItem, error) {
	res, err := s.db.Exec(`INSERT INTO pair_items (work_id, data) VALUES (?, '{}')`, it.Work)
	if err != nil {
		return it, err
	}
	n, _ := res.LastInsertId()
	it.ID = fmt.Sprintf("pi-%d", n)
	return it, s.UpdatePairItem(it)
}

func pairNumber(id string) (int64, error) {
	var n int64
	if _, err := fmt.Sscanf(id, "pi-%d", &n); err != nil {
		return 0, ErrNoPairItem
	}
	return n, nil
}

// UpdatePairItem writes an item as it is now.
func (s *Store) UpdatePairItem(it api.PairItem) error {
	n, err := pairNumber(it.ID)
	if err != nil {
		return err
	}
	it.Delivery = nil // read from the deliveries, not kept here
	_, err = s.db.Exec(`UPDATE pair_items SET data = ? WHERE id = ?`, jsonOf(it), n)
	return err
}

// PairItem returns one item.
func (s *Store) PairItem(id string) (api.PairItem, error) {
	n, err := pairNumber(id)
	if err != nil {
		return api.PairItem{}, err
	}
	var data string
	err = s.db.QueryRow(`SELECT data FROM pair_items WHERE id = ?`, n).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return api.PairItem{}, ErrNoPairItem
	}
	if err != nil {
		return api.PairItem{}, err
	}
	var it api.PairItem
	err = json.Unmarshal([]byte(data), &it)
	it.ID = id
	return it, err
}

// PairItems lists a work's items, oldest first.
func (s *Store) PairItems(work string) ([]api.PairItem, error) {
	rows, err := s.db.Query(`SELECT id, data FROM pair_items WHERE work_id = ? ORDER BY id`, work)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []api.PairItem{}
	for rows.Next() {
		var n int64
		var data string
		if err := rows.Scan(&n, &data); err != nil {
			return nil, err
		}
		var it api.PairItem
		if err := json.Unmarshal([]byte(data), &it); err != nil {
			continue
		}
		it.ID = fmt.Sprintf("pi-%d", n)
		out = append(out, it)
	}
	return out, rows.Err()
}
