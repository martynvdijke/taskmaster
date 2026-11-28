package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// UndoResult identifies the journal entry that was reverted.
type UndoResult struct {
	Kind    string `json:"kind"`
	ScopeID int64  `json:"scopeId"`
	At      string `json:"at"`
}

// scoreUndo is the journal payload for score-scoped mutations. By* describe the
// rows the mutation touched; Scores is the prior snapshot restored on undo.
type scoreUndo struct {
	ByTask    []int64 `json:"byTask,omitempty"`
	ByEpisode []int64 `json:"byEpisode,omitempty"`
	ByID      []int64 `json:"byId,omitempty"`
	Scores    []Score `json:"scores"`
}

// journalPayload is the on-disk payload for every journal kind.
type journalPayload struct {
	Score  *scoreUndo      `json:"score,omitempty"`
	Import *importSnapshot `json:"import,omitempty"`
}

// recordJournalTx appends one journal entry inside the mutation transaction so
// a committed change always has its snapshot and a rolled-back change has none.
func recordJournalTx(ctx context.Context, tx *sql.Tx, kind string, scopeID int64, payload any, summary string) error {
	blob, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal journal payload: %w", err)
	}
	_, err = tx.ExecContext(ctx,
		`INSERT INTO mutation_journal(kind, scope_id, at, payload, undone, summary) VALUES(?, ?, ?, ?, 0, ?)`,
		kind, scopeID, time.Now().UTC().Format(time.RFC3339), string(blob), summary)
	if err != nil {
		return fmt.Errorf("record journal: %w", err)
	}
	return nil
}

// scoresTx reads a score snapshot through q.
func scoresTx(ctx context.Context, q queryExecer, query string, args ...any) ([]Score, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Score{}
	for rows.Next() {
		var sc Score
		var taskID, personID, teamID sql.NullInt64
		if err := rows.Scan(&sc.ID, &sc.EpisodeID, &taskID, &personID, &teamID, &sc.Points); err != nil {
			return nil, err
		}
		if taskID.Valid {
			v := taskID.Int64
			sc.TaskID = &v
		}
		if personID.Valid {
			v := personID.Int64
			sc.PersonID = &v
		}
		if teamID.Valid {
			v := teamID.Int64
			sc.TeamID = &v
		}
		out = append(out, sc)
	}
	return out, rows.Err()
}

// insertScoreSnapshot re-inserts journaled scores with their original ids.
func insertScoreSnapshot(ctx context.Context, tx *sql.Tx, scores []Score) error {
	for _, sc := range scores {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO score(id, episode_id, task_id, person_id, team_id, points) VALUES(?, ?, ?, ?, ?, ?)`,
			sc.ID, sc.EpisodeID, sc.TaskID, sc.PersonID, sc.TeamID, sc.Points); err != nil {
			return err
		}
	}
	return nil
}

// deleteScoresForUndo removes exactly the rows the original mutation replaced.
func deleteScoresForUndo(ctx context.Context, tx *sql.Tx, u scoreUndo) error {
	var clauses []string
	var args []any
	addIn := func(column string, ids []int64) {
		if len(ids) == 0 {
			return
		}
		placeholders := make([]string, len(ids))
		for i, id := range ids {
			placeholders[i] = "?"
			args = append(args, id)
		}
		clauses = append(clauses, column+" IN ("+strings.Join(placeholders, ",")+")")
	}
	addIn("task_id", u.ByTask)
	addIn("episode_id", u.ByEpisode)
	addIn("id", u.ByID)
	if len(clauses) == 0 {
		return nil
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM score WHERE `+strings.Join(clauses, " OR "), args...)
	return err
}

// Undo reverts the most recent journal entry. It returns ErrNothingToUndo when
// there is no entry or the newest entry was already undone.
func (s *Store) Undo(ctx context.Context) (UndoResult, error) {
	var (
		id, scopeID int64
		kind, at    string
		payload     string
		undone      int
	)
	err := s.db.QueryRowContext(ctx,
		`SELECT id, kind, scope_id, at, payload, undone FROM mutation_journal ORDER BY id DESC LIMIT 1`).
		Scan(&id, &kind, &scopeID, &at, &payload, &undone)
	if errors.Is(err, sql.ErrNoRows) {
		return UndoResult{}, ErrNothingToUndo
	}
	if err != nil {
		return UndoResult{}, err
	}
	if undone != 0 {
		return UndoResult{}, ErrNothingToUndo
	}

	var p journalPayload
	if err := json.Unmarshal([]byte(payload), &p); err != nil {
		return UndoResult{}, fmt.Errorf("decode journal payload: %w", err)
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return UndoResult{}, err
	}
	defer tx.Rollback()

	if p.Import != nil {
		if err := restoreSnapshot(ctx, tx, *p.Import); err != nil {
			return UndoResult{}, err
		}
	} else if p.Score != nil {
		if err := deleteScoresForUndo(ctx, tx, *p.Score); err != nil {
			return UndoResult{}, err
		}
		if err := insertScoreSnapshot(ctx, tx, p.Score.Scores); err != nil {
			return UndoResult{}, err
		}
	} else {
		return UndoResult{}, invalid("journal entry has no undo data")
	}

	if _, err := tx.ExecContext(ctx, `UPDATE mutation_journal SET undone = 1 WHERE id = ?`, id); err != nil {
		return UndoResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return UndoResult{}, err
	}
	return UndoResult{Kind: kind, ScopeID: scopeID, At: at}, nil
}
