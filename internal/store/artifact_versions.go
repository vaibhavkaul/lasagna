package store

import (
	"crypto/sha256"
	"database/sql"
	"errors"
	"time"
)

const (
	maxArtifactVersions     = 10
	maxWorkArtifactVersions = 100
	maxWorkArtifactBytes    = 100 << 20
)

const artifactVersionsSchema = `
CREATE TABLE IF NOT EXISTS work_artifact_blobs (
	work_id TEXT NOT NULL REFERENCES works(id) ON DELETE CASCADE,
	hash    BLOB NOT NULL,
	data    BLOB NOT NULL,
	PRIMARY KEY (work_id, hash)
);
CREATE TABLE IF NOT EXISTS work_artifact_version_numbers (
	work_id  TEXT NOT NULL REFERENCES works(id) ON DELETE CASCADE,
	id       TEXT NOT NULL,
	revision INTEGER NOT NULL,
	PRIMARY KEY (work_id, id)
);
CREATE TABLE IF NOT EXISTS work_artifact_versions (
	seq            INTEGER PRIMARY KEY,
	work_id        TEXT NOT NULL REFERENCES works(id) ON DELETE CASCADE,
	id             TEXT NOT NULL,
	revision       INTEGER NOT NULL,
	path           TEXT NOT NULL,
	name           TEXT NOT NULL,
	title          TEXT NOT NULL,
	content_type   TEXT NOT NULL,
	size           INTEGER NOT NULL,
	saved_at       TEXT NOT NULL,
	source_session TEXT NOT NULL,
	original_hash  BLOB NOT NULL,
	preview_hash   BLOB,
	UNIQUE (work_id, id, revision),
	FOREIGN KEY (work_id, original_hash) REFERENCES work_artifact_blobs (work_id, hash),
	FOREIGN KEY (work_id, preview_hash) REFERENCES work_artifact_blobs (work_id, hash)
);
CREATE INDEX IF NOT EXISTS work_artifact_versions_order ON work_artifact_versions (work_id, seq DESC);
`

var ErrNoArtifactVersion = errors.New("no such artifact version")

// ArtifactVersion describes one saved revision. Path is the internal live file
// path so a saved artifact can still be found if a transcript changes.
type ArtifactVersion struct {
	ID, Path, Name, Title, ContentType string
	SavedAt, SourceSession             string
	Revision                           int
	Size                               int64
}

const artifactVersionColumns = `id, path, name, title, content_type, size, saved_at, source_session, revision`

func scanArtifactVersion(row interface{ Scan(...any) error }) (ArtifactVersion, error) {
	var v ArtifactVersion
	err := row.Scan(&v.ID, &v.Path, &v.Name, &v.Title, &v.ContentType, &v.Size, &v.SavedAt, &v.SourceSession, &v.Revision)
	return v, err
}

// SaveArtifactVersion stores an original and optional static preview, unless
// both match the latest revision. Any blobs shared by a work are stored once.
func (s *Store) SaveArtifactVersion(workID string, v ArtifactVersion, original, preview []byte) (ArtifactVersion, error) {
	if len(original)+len(preview) > maxWorkArtifactBytes {
		return ArtifactVersion{}, errors.New("artifact exceeds the saved version storage limit")
	}
	originalHash := sha256.Sum256(original)
	var previewHash []byte
	if preview != nil {
		sum := sha256.Sum256(preview)
		previewHash = sum[:]
	}
	err := s.tx(func(tx *sql.Tx) error {
		existing, err := scanArtifactVersion(tx.QueryRow(`SELECT `+artifactVersionColumns+` FROM work_artifact_versions
			WHERE work_id = ? AND id = ? AND revision = (
				SELECT MAX(revision) FROM work_artifact_versions WHERE work_id = ? AND id = ?
			) AND original_hash = ? AND preview_hash IS ?`, workID, v.ID, workID, v.ID, originalHash[:], previewHash))
		switch {
		case err == nil:
			v = existing
			return nil
		case !errors.Is(err, sql.ErrNoRows):
			return err
		}
		if err := tx.QueryRow(`INSERT INTO work_artifact_version_numbers (work_id, id, revision) VALUES (?, ?, 1)
			ON CONFLICT (work_id, id) DO UPDATE SET revision = revision + 1 RETURNING revision`, workID, v.ID).Scan(&v.Revision); err != nil {
			return err
		}
		const insertBlob = `INSERT INTO work_artifact_blobs (work_id, hash, data) VALUES (?, ?, COALESCE(?, zeroblob(0))) ON CONFLICT DO NOTHING`
		if _, err := tx.Exec(insertBlob, workID, originalHash[:], original); err != nil {
			return err
		}
		if preview != nil {
			if _, err := tx.Exec(insertBlob, workID, previewHash, preview); err != nil {
				return err
			}
		}
		v.Size = int64(len(original))
		v.SavedAt = time.Now().UTC().Format(time.RFC3339Nano)
		_, err = tx.Exec(`INSERT INTO work_artifact_versions (work_id, `+artifactVersionColumns+`, original_hash, preview_hash)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, workID, v.ID, v.Path, v.Name, v.Title, v.ContentType, v.Size,
			v.SavedAt, v.SourceSession, v.Revision, originalHash[:], previewHash)
		if err != nil {
			return err
		}
		return trimArtifactVersions(tx, workID, v.ID)
	})
	return v, err
}

func trimArtifactVersions(tx *sql.Tx, workID, id string) error {
	if _, err := tx.Exec(`DELETE FROM work_artifact_versions WHERE work_id = ? AND id = ? AND revision NOT IN (
		SELECT revision FROM work_artifact_versions WHERE work_id = ? AND id = ? ORDER BY revision DESC LIMIT ?
	)`, workID, id, workID, id, maxArtifactVersions); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM work_artifact_versions WHERE work_id = ? AND seq NOT IN (
		SELECT seq FROM work_artifact_versions WHERE work_id = ? ORDER BY seq DESC LIMIT ?
	)`, workID, workID, maxWorkArtifactVersions); err != nil {
		return err
	}
	// Going newest first, charge each blob to the newest revision that
	// needs it. This finds the longest newest-first prefix within the budget.
	if _, err := tx.Exec(`WITH refs AS (
		SELECT original_hash AS hash, seq FROM work_artifact_versions WHERE work_id = ?
		UNION ALL
		SELECT preview_hash AS hash, seq FROM work_artifact_versions WHERE work_id = ? AND preview_hash IS NOT NULL
	), last_use AS (
		SELECT hash, MAX(seq) AS seq FROM refs GROUP BY hash
	), sizes AS (
		SELECT seq, SUM(length(data)) AS size FROM last_use
		JOIN work_artifact_blobs USING (hash) WHERE work_id = ? GROUP BY seq
	), budget AS (
		SELECT seq, SUM(size) OVER (ORDER BY seq DESC) AS bytes FROM sizes
	)
	DELETE FROM work_artifact_versions WHERE work_id = ? AND seq <= (
		SELECT MAX(seq) FROM budget WHERE bytes > ?
	)`, workID, workID, workID, workID, maxWorkArtifactBytes); err != nil {
		return err
	}
	return deleteUnusedArtifactBlobs(tx, workID)
}

func deleteUnusedArtifactBlobs(tx *sql.Tx, workID string) error {
	_, err := tx.Exec(`DELETE FROM work_artifact_blobs AS b WHERE b.work_id = ? AND NOT EXISTS (
		SELECT 1 FROM work_artifact_versions AS v WHERE v.work_id = b.work_id AND (v.original_hash = b.hash OR v.preview_hash = b.hash)
	)`, workID)
	return err
}

// ArtifactVersions lists this artifact's retained versions, newest first.
func (s *Store) ArtifactVersions(workID, id string) ([]ArtifactVersion, error) {
	return s.listArtifactVersions(`SELECT `+artifactVersionColumns+` FROM work_artifact_versions
		WHERE work_id = ? AND id = ? ORDER BY revision DESC`, workID, id)
}

// WorkArtifactVersions lists retained metadata for a page of Chat cards.
// The per-work retention limit bounds the result to 100 rows.
func (s *Store) WorkArtifactVersions(workID string) ([]ArtifactVersion, error) {
	return s.listArtifactVersions(`SELECT `+artifactVersionColumns+` FROM work_artifact_versions WHERE work_id = ?`, workID)
}

// LatestArtifactVersions lists the newest revision of each saved artifact.
func (s *Store) LatestArtifactVersions(workID string) ([]ArtifactVersion, error) {
	return s.listArtifactVersions(`SELECT `+artifactVersionColumns+` FROM work_artifact_versions AS v
		WHERE work_id = ? AND revision = (
			SELECT MAX(revision) FROM work_artifact_versions WHERE work_id = v.work_id AND id = v.id
		) ORDER BY seq DESC`, workID)
}

func (s *Store) listArtifactVersions(query string, args ...any) ([]ArtifactVersion, error) {
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var versions []ArtifactVersion
	for rows.Next() {
		version, err := scanArtifactVersion(rows)
		if err != nil {
			return nil, err
		}
		versions = append(versions, version)
	}
	return versions, rows.Err()
}

// ArtifactVersionBytes reads an original or its stored static preview. A
// revision without a preview returns a nil preview.
func (s *Store) ArtifactVersionBytes(workID, id string, revision int, static bool) (string, []byte, error) {
	var name string
	var data []byte
	err := s.db.QueryRow(`SELECT v.name, b.data FROM work_artifact_versions AS v
		LEFT JOIN work_artifact_blobs AS b ON b.work_id = v.work_id AND b.hash = CASE WHEN ? THEN v.preview_hash ELSE v.original_hash END
		WHERE v.work_id = ? AND v.id = ? AND v.revision = ?`, static, workID, id, revision).Scan(&name, &data)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNoArtifactVersion
	}
	return name, data, err
}

// DeleteArtifactVersion removes one revision and any data it alone needed.
func (s *Store) DeleteArtifactVersion(workID, id string, revision int) error {
	return s.tx(func(tx *sql.Tx) error {
		result, err := tx.Exec(`DELETE FROM work_artifact_versions WHERE work_id = ? AND id = ? AND revision = ?`, workID, id, revision)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrNoArtifactVersion
		}
		return deleteUnusedArtifactBlobs(tx, workID)
	})
}
