package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// deliveriesSchema is the ledger of messages Lasagna sends agents, and the
// cards each was sent for (a run, a take, a pair item), so a card finds
// its latest delivery.
const deliveriesSchema = `
CREATE TABLE IF NOT EXISTS deliveries (
	id           INTEGER PRIMARY KEY AUTOINCREMENT,
	work_id      TEXT NOT NULL,
	text         TEXT NOT NULL,
	source       TEXT NOT NULL DEFAULT '',
	refs         TEXT NOT NULL DEFAULT '[]',
	state        TEXT NOT NULL,
	attempts     INTEGER NOT NULL DEFAULT 0,
	error        TEXT NOT NULL DEFAULT '',
	created_at   INTEGER NOT NULL,
	updated_at   INTEGER NOT NULL DEFAULT 0,
	delivered_at INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS deliveries_work ON deliveries (work_id, state);
CREATE TABLE IF NOT EXISTS delivery_refs (
	ref         TEXT NOT NULL,
	delivery_id INTEGER NOT NULL,
	PRIMARY KEY (ref, delivery_id)
);`

// ErrNoDelivery means no delivery has that id.
var ErrNoDelivery = errors.New("no such delivery")

const deliveryCols = `id, work_id, text, source, refs, state, attempts, error, created_at, updated_at, delivered_at`

func scanDelivery(row interface{ Scan(...any) error }) (api.Delivery, error) {
	var d api.Delivery
	var id int64
	var refs string
	err := row.Scan(&id, &d.Work, &d.Text, &d.Source, &refs, &d.State, &d.Attempts, &d.Error, &d.Created, &d.Updated, &d.Delivered)
	if err != nil {
		return d, err
	}
	d.ID = fmt.Sprintf("dl-%d", id)
	_ = json.Unmarshal([]byte(refs), &d.Refs)
	return d, nil
}

func deliveryNumber(id string) (int64, error) {
	var n int64
	if _, err := fmt.Sscanf(id, "dl-%d", &n); err != nil {
		return 0, ErrNoDelivery
	}
	return n, nil
}

// AddDelivery records a delivery and its cards, and returns it with its id.
func (s *Store) AddDelivery(d api.Delivery) (api.Delivery, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return d, err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.Exec(`INSERT INTO deliveries (work_id, text, source, refs, state, attempts, error, created_at, updated_at, delivered_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, d.Work, d.Text, d.Source, jsonList(d.Refs), d.State, d.Attempts, d.Error, d.Created, d.Updated, d.Delivered)
	if err != nil {
		return d, err
	}
	n, _ := res.LastInsertId()
	for _, ref := range d.Refs {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO delivery_refs (ref, delivery_id) VALUES (?, ?)`, ref, n); err != nil {
			return d, err
		}
	}
	if err := tx.Commit(); err != nil {
		return d, err
	}
	d.ID = fmt.Sprintf("dl-%d", n)
	return d, nil
}

// UpdateDelivery writes a delivery's state, attempts, error and times.
func (s *Store) UpdateDelivery(d api.Delivery) error {
	n, err := deliveryNumber(d.ID)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`UPDATE deliveries SET state = ?, attempts = ?, error = ?, updated_at = ?, delivered_at = ? WHERE id = ?`,
		d.State, d.Attempts, d.Error, d.Updated, d.Delivered, n)
	return err
}

// Delivery returns one delivery.
func (s *Store) Delivery(id string) (api.Delivery, error) {
	n, err := deliveryNumber(id)
	if err != nil {
		return api.Delivery{}, err
	}
	d, err := scanDelivery(s.db.QueryRow(`SELECT `+deliveryCols+` FROM deliveries WHERE id = ?`, n))
	if errors.Is(err, sql.ErrNoRows) {
		return d, ErrNoDelivery
	}
	return d, err
}

// Deliveries lists a work's latest deliveries, newest first.
func (s *Store) Deliveries(work string, limit int) ([]api.Delivery, error) {
	return s.deliveries(`SELECT `+deliveryCols+` FROM deliveries WHERE work_id = ? ORDER BY id DESC LIMIT ?`, work, limit)
}

// NextDelivery is a work's oldest delivery still sending; ok is false when
// there is none.
func (s *Store) NextDelivery(work string) (api.Delivery, bool, error) {
	d, err := scanDelivery(s.db.QueryRow(`SELECT `+deliveryCols+` FROM deliveries WHERE work_id = ? AND state = ? ORDER BY id LIMIT 1`, work, api.DeliverySending))
	if errors.Is(err, sql.ErrNoRows) {
		return d, false, nil
	}
	return d, err == nil, err
}

// SendingWorks lists the works with a delivery still sending.
func (s *Store) SendingWorks() ([]string, error) {
	rows, err := s.db.Query(`SELECT DISTINCT work_id FROM deliveries WHERE state = ? ORDER BY work_id`, api.DeliverySending)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var w string
		if err := rows.Scan(&w); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// LatestDelivery is the newest delivery sent for a card (wr-, pr- or pi-
// id); ok is false when it never sent one.
func (s *Store) LatestDelivery(ref string) (api.Delivery, bool, error) {
	d, err := scanDelivery(s.db.QueryRow(`SELECT `+deliveryCols+` FROM deliveries WHERE id =
		(SELECT MAX(delivery_id) FROM delivery_refs WHERE ref = ?)`, ref))
	if errors.Is(err, sql.ErrNoRows) {
		return d, false, nil
	}
	return d, err == nil, err
}

func (s *Store) deliveries(q string, args ...any) ([]api.Delivery, error) {
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []api.Delivery{}
	for rows.Next() {
		d, err := scanDelivery(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}
