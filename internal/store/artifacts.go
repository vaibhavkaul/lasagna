package store

import "database/sql"

const maxPresentedArtifacts = 100

// PresentedArtifact is a file or URL explicitly added to a work's artifacts.
type PresentedArtifact struct {
	ID, Path, URL, Title string
}

// PresentArtifact puts an artifact first in its work, retaining the latest presentations.
func (s *Store) PresentArtifact(workID string, file PresentedArtifact) error {
	return s.tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`INSERT INTO work_presented_artifacts (work_id, id, path, url, title, seq)
			VALUES (?, ?, ?, ?, ?, (SELECT COALESCE(MAX(seq), 0) + 1 FROM work_presented_artifacts WHERE work_id = ?))
			ON CONFLICT (work_id, id) DO UPDATE SET
				path = excluded.path, url = excluded.url, title = excluded.title, seq = excluded.seq`,
			workID, file.ID, file.Path, file.URL, file.Title, workID); err != nil {
			return err
		}
		_, err := tx.Exec(`DELETE FROM work_presented_artifacts WHERE work_id = ? AND seq < (
			SELECT seq FROM work_presented_artifacts WHERE work_id = ?
			ORDER BY seq DESC LIMIT 1 OFFSET ?)`, workID, workID, maxPresentedArtifacts-1)
		return err
	})
}

// PresentedArtifacts lists the explicitly presented artifacts for a work, newest first.
func (s *Store) PresentedArtifacts(workID string) ([]PresentedArtifact, error) {
	rows, err := s.db.Query(`SELECT id, path, url, title FROM work_presented_artifacts
		WHERE work_id = ? ORDER BY seq DESC`, workID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var files []PresentedArtifact
	for rows.Next() {
		var file PresentedArtifact
		if err := rows.Scan(&file.ID, &file.Path, &file.URL, &file.Title); err != nil {
			return nil, err
		}
		files = append(files, file)
	}
	return files, rows.Err()
}
