package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// ExportPerson is the portable shape of a person (no photo bytes).
type ExportPerson struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

// ExportTeam is the portable shape of a team.
type ExportTeam struct {
	ID        int64   `json:"id"`
	Name      string  `json:"name"`
	MemberIDs []int64 `json:"memberIds"`
}

// ExportEpisode is the portable shape of an episode.
type ExportEpisode struct {
	ID       int64   `json:"id"`
	Number   int64   `json:"number"`
	Name     string  `json:"name"`
	PlayedOn *string `json:"playedOn"`
}

// ExportTask is the portable shape of a task.
type ExportTask struct {
	ID        int64  `json:"id"`
	EpisodeID int64  `json:"episodeId"`
	Title     string `json:"title"`
}

// ExportSettings carries the settings allowed to travel in an export. Secrets
// and absolute state that must not leave the instance are deliberately absent.
type ExportSettings struct {
	Umami                   UmamiSettings   `json:"umami"`
	Ranking                 RankingSettings `json:"ranking"`
	AdminPasswordOverridden bool            `json:"adminPasswordOverridden"`
}

// Export is the full portable JSON document. It never contains the admin
// password or photo bytes.
type Export struct {
	ExportedAt time.Time       `json:"exportedAt"`
	App        string          `json:"app"`
	Version    string          `json:"version"`
	People     []ExportPerson  `json:"people"`
	Teams      []ExportTeam    `json:"teams"`
	Episodes   []ExportEpisode `json:"episodes"`
	Tasks      []ExportTask    `json:"tasks"`
	Scores     []Score         `json:"scores"`
	Settings   ExportSettings  `json:"settings"`
}

// ImportCounts reports how many rows a successful import restored.
type ImportCounts struct {
	People   int `json:"people"`
	Teams    int `json:"teams"`
	Episodes int `json:"episodes"`
	Tasks    int `json:"tasks"`
	Scores   int `json:"scores"`
}

// Internal snapshots retain photo bytes so an import can be undone without
// losing images. These are never part of a public export.
type snapshotPerson struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Email     string `json:"email"`
	PhotoMime string `json:"photoMime"`
	PhotoData []byte `json:"photoData"`
}

type snapshotTeam struct {
	ID        int64   `json:"id"`
	Name      string  `json:"name"`
	PhotoMime string  `json:"photoMime"`
	PhotoData []byte  `json:"photoData"`
	MemberIDs []int64 `json:"memberIds"`
}

type snapshotEpisode struct {
	ID       int64   `json:"id"`
	Number   int64   `json:"number"`
	Name     string  `json:"name"`
	PlayedOn *string `json:"playedOn"`
}

type snapshotTask struct {
	ID        int64  `json:"id"`
	EpisodeID int64  `json:"episodeId"`
	Title     string `json:"title"`
}

type importSnapshot struct {
	People   []snapshotPerson  `json:"people"`
	Teams    []snapshotTeam    `json:"teams"`
	Episodes []snapshotEpisode `json:"episodes"`
	Tasks    []snapshotTask    `json:"tasks"`
	Scores   []Score           `json:"scores"`
}

// Export builds the portable JSON document. version is supplied by the caller
// so the store package has no dependency on the API build version.
func (s *Store) Export(ctx context.Context, version string) (Export, error) {
	out := Export{
		ExportedAt: time.Now().UTC(),
		App:        "taskmaster",
		Version:    version,
		People:     []ExportPerson{},
		Teams:      []ExportTeam{},
		Episodes:   []ExportEpisode{},
		Tasks:      []ExportTask{},
		Scores:     []Score{},
	}

	prows, err := s.db.QueryContext(ctx, `SELECT id, name, email FROM person ORDER BY id`)
	if err != nil {
		return Export{}, err
	}
	for prows.Next() {
		var p ExportPerson
		if err := prows.Scan(&p.ID, &p.Name, &p.Email); err != nil {
			prows.Close()
			return Export{}, err
		}
		out.People = append(out.People, p)
	}
	if err := prows.Close(); err != nil {
		return Export{}, err
	}

	trows, err := s.db.QueryContext(ctx, `SELECT id, name FROM team ORDER BY id`)
	if err != nil {
		return Export{}, err
	}
	for trows.Next() {
		var t ExportTeam
		if err := trows.Scan(&t.ID, &t.Name); err != nil {
			trows.Close()
			return Export{}, err
		}
		t.MemberIDs = []int64{}
		out.Teams = append(out.Teams, t)
	}
	if err := trows.Close(); err != nil {
		return Export{}, err
	}
	mrows, err := s.db.QueryContext(ctx, `SELECT team_id, person_id FROM team_member ORDER BY person_id`)
	if err != nil {
		return Export{}, err
	}
	teamIndex := map[int64]int{}
	for i := range out.Teams {
		teamIndex[out.Teams[i].ID] = i
	}
	for mrows.Next() {
		var tid, pid int64
		if err := mrows.Scan(&tid, &pid); err != nil {
			mrows.Close()
			return Export{}, err
		}
		if i, ok := teamIndex[tid]; ok {
			out.Teams[i].MemberIDs = append(out.Teams[i].MemberIDs, pid)
		}
	}
	if err := mrows.Close(); err != nil {
		return Export{}, err
	}

	erows, err := s.db.QueryContext(ctx, `SELECT id, number, name, played_on FROM episode ORDER BY id`)
	if err != nil {
		return Export{}, err
	}
	for erows.Next() {
		var e ExportEpisode
		var played sql.NullString
		if err := erows.Scan(&e.ID, &e.Number, &e.Name, &played); err != nil {
			erows.Close()
			return Export{}, err
		}
		if played.Valid {
			v := played.String
			e.PlayedOn = &v
		}
		out.Episodes = append(out.Episodes, e)
	}
	if err := erows.Close(); err != nil {
		return Export{}, err
	}

	taskrows, err := s.db.QueryContext(ctx, `SELECT id, episode_id, title FROM task ORDER BY id`)
	if err != nil {
		return Export{}, err
	}
	for taskrows.Next() {
		var t ExportTask
		if err := taskrows.Scan(&t.ID, &t.EpisodeID, &t.Title); err != nil {
			taskrows.Close()
			return Export{}, err
		}
		out.Tasks = append(out.Tasks, t)
	}
	if err := taskrows.Close(); err != nil {
		return Export{}, err
	}

	scores, err := s.ListScores(ctx)
	if err != nil {
		return Export{}, err
	}
	out.Scores = scores

	umami, err := s.GetUmamiSettings(ctx)
	if err != nil {
		return Export{}, err
	}
	ranking, err := s.GetRankingSettings(ctx)
	if err != nil {
		return Export{}, err
	}
	override, err := s.GetAdminPasswordOverride(ctx)
	if err != nil {
		return Export{}, err
	}
	out.Settings = ExportSettings{
		Umami:                   umami,
		Ranking:                 ranking,
		AdminPasswordOverridden: override != "",
	}
	return out, nil
}

// validateImport checks referential integrity and identifiers before the
// database is touched.
func validateImport(data Export) error {
	people := map[int64]bool{}
	for _, p := range data.People {
		if p.ID <= 0 {
			return invalid("person id must be positive")
		}
		if people[p.ID] {
			return invalid(fmt.Sprintf("duplicate person id %d", p.ID))
		}
		if strings.TrimSpace(p.Name) == "" {
			return invalid("person name is required")
		}
		people[p.ID] = true
	}
	teams := map[int64]bool{}
	for _, t := range data.Teams {
		if t.ID <= 0 {
			return invalid("team id must be positive")
		}
		if teams[t.ID] {
			return invalid(fmt.Sprintf("duplicate team id %d", t.ID))
		}
		if strings.TrimSpace(t.Name) == "" {
			return invalid("team name is required")
		}
		for _, pid := range t.MemberIDs {
			if !people[pid] {
				return invalid(fmt.Sprintf("team %d references unknown person %d", t.ID, pid))
			}
		}
		teams[t.ID] = true
	}
	episodes := map[int64]bool{}
	for _, e := range data.Episodes {
		if e.ID <= 0 {
			return invalid("episode id must be positive")
		}
		if episodes[e.ID] {
			return invalid(fmt.Sprintf("duplicate episode id %d", e.ID))
		}
		if strings.TrimSpace(e.Name) == "" {
			return invalid("episode name is required")
		}
		if e.PlayedOn != nil && *e.PlayedOn != "" && !validDate(*e.PlayedOn) {
			return invalid(fmt.Sprintf("episode %d playedOn must be YYYY-MM-DD", e.ID))
		}
		episodes[e.ID] = true
	}
	tasks := map[int64]int64{} // task id -> episode id
	for _, t := range data.Tasks {
		if t.ID <= 0 {
			return invalid("task id must be positive")
		}
		if _, ok := tasks[t.ID]; ok {
			return invalid(fmt.Sprintf("duplicate task id %d", t.ID))
		}
		if !episodes[t.EpisodeID] {
			return invalid(fmt.Sprintf("task %d references unknown episode %d", t.ID, t.EpisodeID))
		}
		if strings.TrimSpace(t.Title) == "" {
			return invalid("task title is required")
		}
		tasks[t.ID] = t.EpisodeID
	}
	scoreIDs := map[int64]bool{}
	for _, sc := range data.Scores {
		if sc.ID <= 0 {
			return invalid("score id must be positive")
		}
		if scoreIDs[sc.ID] {
			return invalid(fmt.Sprintf("duplicate score id %d", sc.ID))
		}
		scoreIDs[sc.ID] = true
		if !episodes[sc.EpisodeID] {
			return invalid(fmt.Sprintf("score %d references unknown episode %d", sc.ID, sc.EpisodeID))
		}
		if sc.TaskID != nil {
			ep, ok := tasks[*sc.TaskID]
			if !ok {
				return invalid(fmt.Sprintf("score %d references unknown task %d", sc.ID, *sc.TaskID))
			}
			if ep != sc.EpisodeID {
				return invalid(fmt.Sprintf("score %d task %d belongs to another episode", sc.ID, *sc.TaskID))
			}
		}
		if (sc.PersonID == nil) == (sc.TeamID == nil) {
			return invalid(fmt.Sprintf("score %d must have exactly one of personId or teamId", sc.ID))
		}
		if sc.PersonID != nil && !people[*sc.PersonID] {
			return invalid(fmt.Sprintf("score %d references unknown person %d", sc.ID, *sc.PersonID))
		}
		if sc.TeamID != nil && !teams[*sc.TeamID] {
			return invalid(fmt.Sprintf("score %d references unknown team %d", sc.ID, *sc.TeamID))
		}
	}
	return nil
}

// Import replaces people/teams/episodes/tasks/scores with data inside one
// transaction, keeping settings intact. The whole document is validated first,
// so an invalid import leaves the database unchanged. A successful import is
// journaled so it can be undone.
func (s *Store) Import(ctx context.Context, data Export, mode string) (ImportCounts, error) {
	if mode != "replace" {
		return ImportCounts{}, invalid(`mode must be "replace"`)
	}
	if err := validateImport(data); err != nil {
		return ImportCounts{}, err
	}
	if err := checkWhitespaceNames(data); err != nil {
		return ImportCounts{}, err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return ImportCounts{}, err
	}
	defer tx.Rollback()

	prior, err := snapshotCurrent(ctx, tx)
	if err != nil {
		return ImportCounts{}, err
	}
	if err := wipeCore(ctx, tx); err != nil {
		return ImportCounts{}, err
	}
	if err := insertExportData(ctx, tx, data); err != nil {
		return ImportCounts{}, err
	}
	if err := recordJournalTx(ctx, tx, "import", 0,
		journalPayload{Import: &prior}, "import replace"); err != nil {
		return ImportCounts{}, err
	}
	if err := tx.Commit(); err != nil {
		return ImportCounts{}, err
	}
	return ImportCounts{
		People:   len(data.People),
		Teams:    len(data.Teams),
		Episodes: len(data.Episodes),
		Tasks:    len(data.Tasks),
		Scores:   len(data.Scores),
	}, nil
}

// checkWhitespaceNames rejects names that trim to empty, which SQLite CHECK
// constraints would reject with an opaque error.
func checkWhitespaceNames(data Export) error {
	bad := func(kind, name string) error {
		if strings.TrimSpace(name) == "" {
			return invalid(kind + " name is required")
		}
		return nil
	}
	for _, p := range data.People {
		if err := bad("person", p.Name); err != nil {
			return err
		}
	}
	for _, t := range data.Teams {
		if err := bad("team", t.Name); err != nil {
			return err
		}
	}
	for _, e := range data.Episodes {
		if err := bad("episode", e.Name); err != nil {
			return err
		}
	}
	for _, t := range data.Tasks {
		if err := bad("task", t.Title); err != nil {
			return err
		}
	}
	return nil
}

// snapshotCurrent captures every core table, including photos, for undo.
func snapshotCurrent(ctx context.Context, tx *sql.Tx) (importSnapshot, error) {
	snap := importSnapshot{
		People:   []snapshotPerson{},
		Teams:    []snapshotTeam{},
		Episodes: []snapshotEpisode{},
		Tasks:    []snapshotTask{},
		Scores:   []Score{},
	}
	prows, err := tx.QueryContext(ctx, `SELECT id, name, email, photo_mime, photo_data FROM person ORDER BY id`)
	if err != nil {
		return snap, err
	}
	for prows.Next() {
		var p snapshotPerson
		if err := prows.Scan(&p.ID, &p.Name, &p.Email, &p.PhotoMime, &p.PhotoData); err != nil {
			prows.Close()
			return snap, err
		}
		snap.People = append(snap.People, p)
	}
	if err := prows.Close(); err != nil {
		return snap, err
	}

	trows, err := tx.QueryContext(ctx, `SELECT id, name, photo_mime, photo_data FROM team ORDER BY id`)
	if err != nil {
		return snap, err
	}
	for trows.Next() {
		var t snapshotTeam
		if err := trows.Scan(&t.ID, &t.Name, &t.PhotoMime, &t.PhotoData); err != nil {
			trows.Close()
			return snap, err
		}
		t.MemberIDs = []int64{}
		snap.Teams = append(snap.Teams, t)
	}
	if err := trows.Close(); err != nil {
		return snap, err
	}
	teamIndex := map[int64]int{}
	for i := range snap.Teams {
		teamIndex[snap.Teams[i].ID] = i
	}
	mrows, err := tx.QueryContext(ctx, `SELECT team_id, person_id FROM team_member ORDER BY person_id`)
	if err != nil {
		return snap, err
	}
	for mrows.Next() {
		var tid, pid int64
		if err := mrows.Scan(&tid, &pid); err != nil {
			mrows.Close()
			return snap, err
		}
		if i, ok := teamIndex[tid]; ok {
			snap.Teams[i].MemberIDs = append(snap.Teams[i].MemberIDs, pid)
		}
	}
	if err := mrows.Close(); err != nil {
		return snap, err
	}

	erows, err := tx.QueryContext(ctx, `SELECT id, number, name, played_on FROM episode ORDER BY id`)
	if err != nil {
		return snap, err
	}
	for erows.Next() {
		var e snapshotEpisode
		var played sql.NullString
		if err := erows.Scan(&e.ID, &e.Number, &e.Name, &played); err != nil {
			erows.Close()
			return snap, err
		}
		if played.Valid {
			v := played.String
			e.PlayedOn = &v
		}
		snap.Episodes = append(snap.Episodes, e)
	}
	if err := erows.Close(); err != nil {
		return snap, err
	}

	taskrows, err := tx.QueryContext(ctx, `SELECT id, episode_id, title FROM task ORDER BY id`)
	if err != nil {
		return snap, err
	}
	for taskrows.Next() {
		var t snapshotTask
		if err := taskrows.Scan(&t.ID, &t.EpisodeID, &t.Title); err != nil {
			taskrows.Close()
			return snap, err
		}
		snap.Tasks = append(snap.Tasks, t)
	}
	if err := taskrows.Close(); err != nil {
		return snap, err
	}

	snap.Scores, err = scoresTx(ctx, tx, `SELECT id, episode_id, task_id, person_id, team_id, points FROM score ORDER BY id`)
	if err != nil {
		return snap, err
	}
	return snap, nil
}

// wipeCore deletes every mutable domain row, leaving settings and journal
// untouched. Children go first to satisfy foreign keys.
func wipeCore(ctx context.Context, tx *sql.Tx) error {
	for _, stmt := range []string{
		`DELETE FROM score`,
		`DELETE FROM task`,
		`DELETE FROM team_member`,
		`DELETE FROM team`,
		`DELETE FROM episode`,
		`DELETE FROM person`,
	} {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	return nil
}

// insertExportData restores a public Export document (photos intentionally not
// carried by exports).
func insertExportData(ctx context.Context, tx *sql.Tx, data Export) error {
	for _, p := range data.People {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO person(id, name, email) VALUES(?, ?, ?)`, p.ID, strings.TrimSpace(p.Name), strings.TrimSpace(p.Email)); err != nil {
			if isUnique(err) {
				return invalid("duplicate person name " + strings.TrimSpace(p.Name))
			}
			return err
		}
	}
	for _, t := range data.Teams {
		if _, err := tx.ExecContext(ctx, `INSERT INTO team(id, name) VALUES(?, ?)`, t.ID, strings.TrimSpace(t.Name)); err != nil {
			if isUnique(err) {
				return invalid("duplicate team name " + strings.TrimSpace(t.Name))
			}
			return err
		}
		for _, pid := range dedupeInt64(t.MemberIDs) {
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO team_member(team_id, person_id) VALUES(?, ?)`, t.ID, pid); err != nil {
				return err
			}
		}
	}
	for _, e := range data.Episodes {
		var played any
		if e.PlayedOn != nil && *e.PlayedOn != "" {
			played = *e.PlayedOn
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO episode(id, number, name, played_on) VALUES(?, ?, ?, ?)`,
			e.ID, e.Number, strings.TrimSpace(e.Name), played); err != nil {
			return err
		}
	}
	for _, t := range data.Tasks {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO task(id, episode_id, title) VALUES(?, ?, ?)`,
			t.ID, t.EpisodeID, strings.TrimSpace(t.Title)); err != nil {
			return err
		}
	}
	for _, sc := range data.Scores {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO score(id, episode_id, task_id, person_id, team_id, points) VALUES(?, ?, ?, ?, ?, ?)`,
			sc.ID, sc.EpisodeID, sc.TaskID, sc.PersonID, sc.TeamID, sc.Points); err != nil {
			return err
		}
	}
	return nil
}

// restoreSnapshot restores a journaled snapshot, including photo bytes.
func restoreSnapshot(ctx context.Context, tx *sql.Tx, snap importSnapshot) error {
	if err := wipeCore(ctx, tx); err != nil {
		return err
	}
	for _, p := range snap.People {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO person(id, name, email, photo_mime, photo_data) VALUES(?, ?, ?, ?, ?)`,
			p.ID, p.Name, p.Email, p.PhotoMime, p.PhotoData); err != nil {
			return err
		}
	}
	for _, t := range snap.Teams {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO team(id, name, photo_mime, photo_data) VALUES(?, ?, ?, ?)`,
			t.ID, t.Name, t.PhotoMime, t.PhotoData); err != nil {
			return err
		}
		for _, pid := range dedupeInt64(t.MemberIDs) {
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO team_member(team_id, person_id) VALUES(?, ?)`, t.ID, pid); err != nil {
				return err
			}
		}
	}
	for _, e := range snap.Episodes {
		var played any
		if e.PlayedOn != nil && *e.PlayedOn != "" {
			played = *e.PlayedOn
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO episode(id, number, name, played_on) VALUES(?, ?, ?, ?)`,
			e.ID, e.Number, e.Name, played); err != nil {
			return err
		}
	}
	for _, t := range snap.Tasks {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO task(id, episode_id, title) VALUES(?, ?, ?)`,
			t.ID, t.EpisodeID, t.Title); err != nil {
			return err
		}
	}
	if err := insertScoreSnapshot(ctx, tx, snap.Scores); err != nil {
		return err
	}
	return nil
}

func dedupeInt64(ids []int64) []int64 {
	seen := map[int64]bool{}
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}
