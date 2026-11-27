// Package store provides the SQLite persistence layer for Taskmaster Points.
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	_ "modernc.org/sqlite"
)

// ValidationError means the request was well-formed but violated a domain rule.
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

// ConflictError means the write would duplicate an existing record.
type ConflictError struct{ Msg string }

func (e *ConflictError) Error() string { return e.Msg }

// ErrNotFound is returned when a referenced row does not exist.
var ErrNotFound = errors.New("not found")

func invalid(msg string) error { return &ValidationError{Msg: msg} }

func conflict(msg string) error { return &ConflictError{Msg: msg} }

// Person is an individual competitor.
type Person struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// Team is a named group of people.
type Team struct {
	ID        int64   `json:"id"`
	Name      string  `json:"name"`
	MemberIDs []int64 `json:"memberIds"`
}

// Task is a scored task belonging to one episode.
type Task struct {
	ID        int64  `json:"id"`
	EpisodeID int64  `json:"episodeId"`
	Title     string `json:"title"`
}

// Episode is one show episode. PlayedOn is YYYY-MM-DD or nil.
type Episode struct {
	ID       int64   `json:"id"`
	Number   int64   `json:"number"`
	Name     string  `json:"name"`
	PlayedOn *string `json:"playedOn"`
	Tasks    []Task  `json:"tasks"`
}

// Score is a points award to exactly one person or one team.
type Score struct {
	ID        int64  `json:"id"`
	EpisodeID int64  `json:"episodeId"`
	TaskID    *int64 `json:"taskId"`
	PersonID  *int64 `json:"personId"`
	TeamID    *int64 `json:"teamId"`
	Points    int64  `json:"points"`
}

// ScoreInput is a validated-on-write score entry.
type ScoreInput struct {
	EpisodeID int64
	TaskID    *int64
	PersonID  *int64
	TeamID    *int64
	Points    int64
}

// LeaderboardPerson is one individual leaderboard row.
type LeaderboardPerson struct {
	PersonID int64  `json:"personId"`
	Name     string `json:"name"`
	Points   int64  `json:"points"`
}

// LeaderboardTeam is one team leaderboard row.
type LeaderboardTeam struct {
	TeamID int64  `json:"teamId"`
	Name   string `json:"name"`
	Points int64  `json:"points"`
}

// Leaderboard holds both rankings.
type Leaderboard struct {
	Individuals []LeaderboardPerson `json:"individuals"`
	Teams       []LeaderboardTeam   `json:"teams"`
}

// SeriesRow is cumulative individual points up to and including one episode.
type SeriesRow struct {
	EpisodeID int64            `json:"episodeId"`
	Number    int64            `json:"number"`
	Name      string           `json:"name"`
	Points    map[string]int64 `json:"points"`
}

// State is the complete public application state.
type State struct {
	People      []Person    `json:"people"`
	Teams       []Team      `json:"teams"`
	Episodes    []Episode   `json:"episodes"`
	Scores      []Score     `json:"scores"`
	Leaderboard Leaderboard `json:"leaderboard"`
	Series      []SeriesRow `json:"series"`
}

// Store wraps a SQLite database.
type Store struct {
	db *sql.DB
}

// Open opens (and migrates) the SQLite database at path.
func Open(path string) (*Store, error) {
	q := "_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)"
	dsn := "file:" + path + "?" + q
	if strings.HasPrefix(path, "file:") {
		dsn = path
		if !strings.Contains(dsn, "?") {
			dsn += "?" + q
		}
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(4)
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, fmt.Errorf("ping sqlite: %w", err)
	}
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// Close releases the database handle.
func (s *Store) Close() error { return s.db.Close() }

const schema = `
CREATE TABLE IF NOT EXISTS person (
	id   INTEGER PRIMARY KEY AUTOINCREMENT,
	name TEXT NOT NULL UNIQUE CHECK (length(trim(name)) BETWEEN 1 AND 100)
);

CREATE TABLE IF NOT EXISTS team (
	id   INTEGER PRIMARY KEY AUTOINCREMENT,
	name TEXT NOT NULL UNIQUE CHECK (length(trim(name)) BETWEEN 1 AND 100)
);

CREATE TABLE IF NOT EXISTS team_member (
	team_id   INTEGER NOT NULL REFERENCES team(id)   ON DELETE CASCADE,
	person_id INTEGER NOT NULL REFERENCES person(id) ON DELETE CASCADE,
	PRIMARY KEY (team_id, person_id)
);
CREATE INDEX IF NOT EXISTS idx_team_member_person ON team_member(person_id);

CREATE TABLE IF NOT EXISTS episode (
	id        INTEGER PRIMARY KEY AUTOINCREMENT,
	number    INTEGER NOT NULL,
	name      TEXT NOT NULL CHECK (length(trim(name)) BETWEEN 1 AND 200),
	played_on TEXT
);

CREATE TABLE IF NOT EXISTS task (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	episode_id INTEGER NOT NULL REFERENCES episode(id) ON DELETE CASCADE,
	title      TEXT NOT NULL CHECK (length(trim(title)) BETWEEN 1 AND 200)
);
CREATE INDEX IF NOT EXISTS idx_task_episode ON task(episode_id);

CREATE TABLE IF NOT EXISTS score (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	episode_id INTEGER NOT NULL REFERENCES episode(id) ON DELETE CASCADE,
	task_id    INTEGER REFERENCES task(id) ON DELETE CASCADE,
	person_id  INTEGER REFERENCES person(id) ON DELETE CASCADE,
	team_id    INTEGER REFERENCES team(id) ON DELETE CASCADE,
	points     INTEGER NOT NULL,
	CHECK ((person_id IS NULL) <> (team_id IS NULL))
);
CREATE INDEX IF NOT EXISTS idx_score_episode ON score(episode_id);
CREATE INDEX IF NOT EXISTS idx_score_person ON score(person_id);
CREATE INDEX IF NOT EXISTS idx_score_team ON score(team_id);
`

func (s *Store) migrate() error {
	if _, err := s.db.Exec(schema); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	return nil
}

// validateName trims and validates a person/team name.
func validateName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", invalid("name is required")
	}
	if utf8.RuneCountInString(name) > 100 {
		return "", invalid("name must be at most 100 characters")
	}
	return name, nil
}

// ---------- People ----------

// ListPeople returns people ordered by id.
func (s *Store) ListPeople(ctx context.Context) ([]Person, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name FROM person ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Person{}
	for rows.Next() {
		var p Person
		if err := rows.Scan(&p.ID, &p.Name); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// CreatePerson inserts a person.
func (s *Store) CreatePerson(ctx context.Context, rawName string) (Person, error) {
	name, err := validateName(rawName)
	if err != nil {
		return Person{}, err
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO person(name) VALUES(?)`, name)
	if err != nil {
		if isUnique(err) {
			return Person{}, conflict("a person with that name already exists")
		}
		return Person{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Person{}, err
	}
	return Person{ID: id, Name: name}, nil
}

// UpdatePerson renames a person.
func (s *Store) UpdatePerson(ctx context.Context, id int64, rawName string) (Person, error) {
	name, err := validateName(rawName)
	if err != nil {
		return Person{}, err
	}
	res, err := s.db.ExecContext(ctx, `UPDATE person SET name = ? WHERE id = ?`, name, id)
	if err != nil {
		if isUnique(err) {
			return Person{}, conflict("a person with that name already exists")
		}
		return Person{}, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return Person{}, ErrNotFound
	}
	return Person{ID: id, Name: name}, nil
}

// DeletePerson deletes a person and cascades memberships and scores.
func (s *Store) DeletePerson(ctx context.Context, id int64) error {
	return s.deleteOne(ctx, `DELETE FROM person WHERE id = ?`, id)
}

// ---------- Teams ----------

// ListTeams returns teams with member ids, ordered by id.
func (s *Store) ListTeams(ctx context.Context) ([]Team, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name FROM team ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	teams := []Team{}
	byID := map[int64]int{}
	for rows.Next() {
		var t Team
		if err := rows.Scan(&t.ID, &t.Name); err != nil {
			return nil, err
		}
		t.MemberIDs = []int64{}
		byID[t.ID] = len(teams)
		teams = append(teams, t)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	mrows, err := s.db.QueryContext(ctx, `SELECT team_id, person_id FROM team_member ORDER BY person_id`)
	if err != nil {
		return nil, err
	}
	defer mrows.Close()
	for mrows.Next() {
		var tid, pid int64
		if err := mrows.Scan(&tid, &pid); err != nil {
			return nil, err
		}
		if i, ok := byID[tid]; ok {
			teams[i].MemberIDs = append(teams[i].MemberIDs, pid)
		}
	}
	return teams, mrows.Err()
}

// CreateTeam inserts a team with its members atomically.
func (s *Store) CreateTeam(ctx context.Context, rawName string, memberIDs []int64) (Team, error) {
	name, err := validateName(rawName)
	if err != nil {
		return Team{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Team{}, err
	}
	defer tx.Rollback()

	res, err := tx.ExecContext(ctx, `INSERT INTO team(name) VALUES(?)`, name)
	if err != nil {
		if isUnique(err) {
			return Team{}, conflict("a team with that name already exists")
		}
		return Team{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Team{}, err
	}
	members, err := setMembers(ctx, tx, id, memberIDs)
	if err != nil {
		return Team{}, err
	}
	if err := tx.Commit(); err != nil {
		return Team{}, err
	}
	return Team{ID: id, Name: name, MemberIDs: members}, nil
}

// UpdateTeam renames a team and/or replaces its member list.
func (s *Store) UpdateTeam(ctx context.Context, id int64, rawName *string, memberIDs *[]int64) (Team, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Team{}, err
	}
	defer tx.Rollback()

	var name string
	if err := tx.QueryRowContext(ctx, `SELECT name FROM team WHERE id = ?`, id).Scan(&name); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Team{}, ErrNotFound
		}
		return Team{}, err
	}
	if rawName != nil {
		name, err = validateName(*rawName)
		if err != nil {
			return Team{}, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE team SET name = ? WHERE id = ?`, name, id); err != nil {
			if isUnique(err) {
				return Team{}, conflict("a team with that name already exists")
			}
			return Team{}, err
		}
	}
	var members []int64
	if memberIDs != nil {
		if members, err = setMembers(ctx, tx, id, *memberIDs); err != nil {
			return Team{}, err
		}
	} else {
		if members, err = teamMembers(ctx, tx, id); err != nil {
			return Team{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Team{}, err
	}
	return Team{ID: id, Name: name, MemberIDs: members}, nil
}

// DeleteTeam deletes a team and cascades memberships and scores.
func (s *Store) DeleteTeam(ctx context.Context, id int64) error {
	return s.deleteOne(ctx, `DELETE FROM team WHERE id = ?`, id)
}

type queryExecer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// setMembers replaces a team's members, validating that every person exists.
func setMembers(ctx context.Context, q queryExecer, teamID int64, memberIDs []int64) ([]int64, error) {
	if _, err := q.ExecContext(ctx, `DELETE FROM team_member WHERE team_id = ?`, teamID); err != nil {
		return nil, err
	}
	seen := map[int64]bool{}
	members := []int64{}
	for _, pid := range memberIDs {
		if seen[pid] {
			continue
		}
		seen[pid] = true
		var one int64
		err := q.QueryRowContext(ctx, `SELECT id FROM person WHERE id = ?`, pid).Scan(&one)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, invalid(fmt.Sprintf("person %d not found", pid))
		}
		if err != nil {
			return nil, err
		}
		if _, err := q.ExecContext(ctx, `INSERT INTO team_member(team_id, person_id) VALUES(?, ?)`, teamID, pid); err != nil {
			return nil, err
		}
		members = append(members, pid)
	}
	sort.Slice(members, func(i, j int) bool { return members[i] < members[j] })
	return members, nil
}

func teamMembers(ctx context.Context, q queryExecer, teamID int64) ([]int64, error) {
	rows, err := q.QueryContext(ctx, `SELECT person_id FROM team_member WHERE team_id = ? ORDER BY person_id`, teamID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []int64{}
	for rows.Next() {
		var pid int64
		if err := rows.Scan(&pid); err != nil {
			return nil, err
		}
		out = append(out, pid)
	}
	return out, rows.Err()
}

// ---------- Episodes ----------

func validDate(s string) bool {
	_, err := time.Parse("2006-01-02", s)
	return err == nil
}

// ListEpisodes returns episodes (with tasks) ordered by number then id.
func (s *Store) ListEpisodes(ctx context.Context) ([]Episode, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, number, name, played_on FROM episode ORDER BY number, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	episodes := []Episode{}
	byID := map[int64]int{}
	for rows.Next() {
		var e Episode
		var played sql.NullString
		if err := rows.Scan(&e.ID, &e.Number, &e.Name, &played); err != nil {
			return nil, err
		}
		if played.Valid {
			v := played.String
			e.PlayedOn = &v
		}
		e.Tasks = []Task{}
		byID[e.ID] = len(episodes)
		episodes = append(episodes, e)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	trows, err := s.db.QueryContext(ctx, `SELECT id, episode_id, title FROM task ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer trows.Close()
	for trows.Next() {
		var t Task
		if err := trows.Scan(&t.ID, &t.EpisodeID, &t.Title); err != nil {
			return nil, err
		}
		if i, ok := byID[t.EpisodeID]; ok {
			episodes[i].Tasks = append(episodes[i].Tasks, t)
		}
	}
	return episodes, trows.Err()
}

// CreateEpisode inserts an episode. A nil number auto-assigns max(number)+1.
func (s *Store) CreateEpisode(ctx context.Context, number *int64, rawName string, playedOn *string) (Episode, error) {
	name := strings.TrimSpace(rawName)
	if name == "" {
		return Episode{}, invalid("name is required")
	}
	if utf8.RuneCountInString(name) > 200 {
		return Episode{}, invalid("name must be at most 200 characters")
	}
	var played sql.NullString
	if playedOn != nil && *playedOn != "" {
		if !validDate(*playedOn) {
			return Episode{}, invalid("playedOn must be YYYY-MM-DD")
		}
		played = sql.NullString{String: *playedOn, Valid: true}
	}
	var num int64
	if number != nil {
		num = *number
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Episode{}, err
	}
	defer tx.Rollback()
	if number == nil {
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(number), 0) + 1 FROM episode`).Scan(&num); err != nil {
			return Episode{}, err
		}
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO episode(number, name, played_on) VALUES(?, ?, ?)`, num, name, played)
	if err != nil {
		return Episode{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Episode{}, err
	}
	if err := tx.Commit(); err != nil {
		return Episode{}, err
	}
	var po *string
	if played.Valid {
		v := played.String
		po = &v
	}
	return Episode{ID: id, Number: num, Name: name, PlayedOn: po, Tasks: []Task{}}, nil
}

// UpdateEpisode patches number, name and/or playedOn. playedOn nil+set clears it.
func (s *Store) UpdateEpisode(ctx context.Context, id int64, number *int64, rawName *string, playedOn *NullableString) (Episode, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Episode{}, err
	}
	defer tx.Rollback()

	var ep Episode
	var played sql.NullString
	err = tx.QueryRowContext(ctx, `SELECT id, number, name, played_on FROM episode WHERE id = ?`, id).
		Scan(&ep.ID, &ep.Number, &ep.Name, &played)
	if errors.Is(err, sql.ErrNoRows) {
		return Episode{}, ErrNotFound
	}
	if err != nil {
		return Episode{}, err
	}
	if number != nil {
		ep.Number = *number
		if _, err := tx.ExecContext(ctx, `UPDATE episode SET number = ? WHERE id = ?`, ep.Number, id); err != nil {
			return Episode{}, err
		}
	}
	if rawName != nil {
		name := strings.TrimSpace(*rawName)
		if name == "" {
			return Episode{}, invalid("name is required")
		}
		if utf8.RuneCountInString(name) > 200 {
			return Episode{}, invalid("name must be at most 200 characters")
		}
		ep.Name = name
		if _, err := tx.ExecContext(ctx, `UPDATE episode SET name = ? WHERE id = ?`, name, id); err != nil {
			return Episode{}, err
		}
	}
	if playedOn != nil && playedOn.Set {
		if playedOn.Value != nil && *playedOn.Value != "" {
			if !validDate(*playedOn.Value) {
				return Episode{}, invalid("playedOn must be YYYY-MM-DD")
			}
			played = sql.NullString{String: *playedOn.Value, Valid: true}
		} else {
			played = sql.NullString{}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE episode SET played_on = ? WHERE id = ?`, played, id); err != nil {
			return Episode{}, err
		}
	}
	ep.PlayedOn = nil
	if played.Valid {
		v := played.String
		ep.PlayedOn = &v
	}
	ep.Tasks = []Task{}
	trows, err := tx.QueryContext(ctx, `SELECT id, episode_id, title FROM task WHERE episode_id = ? ORDER BY id`, id)
	if err != nil {
		return Episode{}, err
	}
	for trows.Next() {
		var t Task
		if err := trows.Scan(&t.ID, &t.EpisodeID, &t.Title); err != nil {
			trows.Close()
			return Episode{}, err
		}
		ep.Tasks = append(ep.Tasks, t)
	}
	trows.Close()
	if err := trows.Err(); err != nil {
		return Episode{}, err
	}
	if err := tx.Commit(); err != nil {
		return Episode{}, err
	}
	return ep, nil
}

// DeleteEpisode deletes an episode and cascades tasks and scores.
func (s *Store) DeleteEpisode(ctx context.Context, id int64) error {
	return s.deleteOne(ctx, `DELETE FROM episode WHERE id = ?`, id)
}

// ---------- Tasks ----------

// CreateTask inserts a task belonging to an existing episode.
func (s *Store) CreateTask(ctx context.Context, episodeID int64, rawTitle string) (Task, error) {
	title := strings.TrimSpace(rawTitle)
	if title == "" {
		return Task{}, invalid("title is required")
	}
	if utf8.RuneCountInString(title) > 200 {
		return Task{}, invalid("title must be at most 200 characters")
	}
	var one int64
	err := s.db.QueryRowContext(ctx, `SELECT id FROM episode WHERE id = ?`, episodeID).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return Task{}, invalid("episode not found")
	}
	if err != nil {
		return Task{}, err
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO task(episode_id, title) VALUES(?, ?)`, episodeID, title)
	if err != nil {
		return Task{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Task{}, err
	}
	return Task{ID: id, EpisodeID: episodeID, Title: title}, nil
}

// DeleteTask deletes a task and cascades its scores.
func (s *Store) DeleteTask(ctx context.Context, id int64) error {
	return s.deleteOne(ctx, `DELETE FROM task WHERE id = ?`, id)
}

// ---------- Scores ----------

func validateScore(ctx context.Context, q queryExecer, in ScoreInput) error {
	if (in.PersonID == nil) == (in.TeamID == nil) {
		return invalid("exactly one of personId or teamId is required")
	}
	var one int64
	err := q.QueryRowContext(ctx, `SELECT id FROM episode WHERE id = ?`, in.EpisodeID).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return invalid("episode not found")
	}
	if err != nil {
		return err
	}
	if in.TaskID != nil {
		var epID int64
		err := q.QueryRowContext(ctx, `SELECT episode_id FROM task WHERE id = ?`, *in.TaskID).Scan(&epID)
		if errors.Is(err, sql.ErrNoRows) {
			return invalid("task not found")
		}
		if err != nil {
			return err
		}
		if epID != in.EpisodeID {
			return invalid("task does not belong to episode")
		}
	}
	if in.PersonID != nil {
		err := q.QueryRowContext(ctx, `SELECT id FROM person WHERE id = ?`, *in.PersonID).Scan(&one)
		if errors.Is(err, sql.ErrNoRows) {
			return invalid("person not found")
		}
		if err != nil {
			return err
		}
	}
	if in.TeamID != nil {
		err := q.QueryRowContext(ctx, `SELECT id FROM team WHERE id = ?`, *in.TeamID).Scan(&one)
		if errors.Is(err, sql.ErrNoRows) {
			return invalid("team not found")
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func insertScores(ctx context.Context, q queryExecer, inputs []ScoreInput) (int, error) {
	for _, in := range inputs {
		if err := validateScore(ctx, q, in); err != nil {
			return 0, err
		}
	}
	for _, in := range inputs {
		if _, err := q.ExecContext(ctx,
			`INSERT INTO score(episode_id, task_id, person_id, team_id, points) VALUES(?, ?, ?, ?, ?)`,
			in.EpisodeID, in.TaskID, in.PersonID, in.TeamID, in.Points); err != nil {
			return 0, err
		}
	}
	return len(inputs), nil
}

// CreateScores appends scores atomically.
func (s *Store) CreateScores(ctx context.Context, inputs []ScoreInput) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	n, err := insertScores(ctx, tx, inputs)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return n, nil
}

// ReplaceEpisodeScores atomically replaces every score for one episode.
func (s *Store) ReplaceEpisodeScores(ctx context.Context, episodeID int64, inputs []ScoreInput) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	var one int64
	err = tx.QueryRowContext(ctx, `SELECT id FROM episode WHERE id = ?`, episodeID).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, invalid("episode not found")
	}
	if err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM score WHERE episode_id = ?`, episodeID); err != nil {
		return 0, err
	}
	n, err := insertScores(ctx, tx, inputs)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return n, nil
}

// DeleteScore deletes one score.
func (s *Store) DeleteScore(ctx context.Context, id int64) error {
	return s.deleteOne(ctx, `DELETE FROM score WHERE id = ?`, id)
}

func (s *Store) deleteOne(ctx context.Context, query string, id int64) error {
	res, err := s.db.ExecContext(ctx, query, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func isUnique(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}

// ---------- State ----------

// State loads the whole application state, including computed rankings.
func (s *Store) State(ctx context.Context) (State, error) {
	people, err := s.ListPeople(ctx)
	if err != nil {
		return State{}, err
	}
	teams, err := s.ListTeams(ctx)
	if err != nil {
		return State{}, err
	}
	episodes, err := s.ListEpisodes(ctx)
	if err != nil {
		return State{}, err
	}
	scores, err := s.ListScores(ctx)
	if err != nil {
		return State{}, err
	}
	if people == nil {
		people = []Person{}
	}
	if teams == nil {
		teams = []Team{}
	}
	if episodes == nil {
		episodes = []Episode{}
	}
	if scores == nil {
		scores = []Score{}
	}
	st := State{People: people, Teams: teams, Episodes: episodes, Scores: scores}
	st.Leaderboard, st.Series = ComputeRankings(st)
	return st, nil
}

// ListScores returns every score ordered by id.
func (s *Store) ListScores(ctx context.Context) ([]Score, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, episode_id, task_id, person_id, team_id, points FROM score ORDER BY id`)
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

// ComputeRankings derives the leaderboards and cumulative series from a state.
//
// Team scores award their points to every member on the individual board and in
// the cumulative series; the team board only counts team scores.
func ComputeRankings(st State) (Leaderboard, []SeriesRow) {
	members := map[int64][]int64{} // team id -> person ids
	for _, t := range st.Teams {
		members[t.ID] = t.MemberIDs
	}
	personPoints := map[int64]int64{}
	for _, p := range st.People {
		personPoints[p.ID] = 0
	}
	teamPoints := map[int64]int64{}
	for _, t := range st.Teams {
		teamPoints[t.ID] = 0
	}
	for _, sc := range st.Scores {
		switch {
		case sc.PersonID != nil:
			personPoints[*sc.PersonID] += sc.Points
		case sc.TeamID != nil:
			teamPoints[*sc.TeamID] += sc.Points
			for _, pid := range members[*sc.TeamID] {
				personPoints[pid] += sc.Points
			}
		}
	}

	lb := Leaderboard{Individuals: []LeaderboardPerson{}, Teams: []LeaderboardTeam{}}
	for _, p := range st.People {
		lb.Individuals = append(lb.Individuals, LeaderboardPerson{PersonID: p.ID, Name: p.Name, Points: personPoints[p.ID]})
	}
	sort.SliceStable(lb.Individuals, func(i, j int) bool {
		a, b := lb.Individuals[i], lb.Individuals[j]
		if a.Points != b.Points {
			return a.Points > b.Points
		}
		return a.Name < b.Name
	})
	for _, t := range st.Teams {
		lb.Teams = append(lb.Teams, LeaderboardTeam{TeamID: t.ID, Name: t.Name, Points: teamPoints[t.ID]})
	}
	sort.SliceStable(lb.Teams, func(i, j int) bool {
		a, b := lb.Teams[i], lb.Teams[j]
		if a.Points != b.Points {
			return a.Points > b.Points
		}
		return a.Name < b.Name
	})

	// Series: episodes in number/id order; cumulative points through each episode.
	episodes := append([]Episode(nil), st.Episodes...)
	sort.SliceStable(episodes, func(i, j int) bool {
		if episodes[i].Number != episodes[j].Number {
			return episodes[i].Number < episodes[j].Number
		}
		return episodes[i].ID < episodes[j].ID
	})
	byEpisode := map[int64][]Score{}
	for _, sc := range st.Scores {
		byEpisode[sc.EpisodeID] = append(byEpisode[sc.EpisodeID], sc)
	}
	cumulative := map[int64]int64{}
	for _, p := range st.People {
		cumulative[p.ID] = 0
	}
	series := []SeriesRow{}
	for _, ep := range episodes {
		for _, sc := range byEpisode[ep.ID] {
			switch {
			case sc.PersonID != nil:
				cumulative[*sc.PersonID] += sc.Points
			case sc.TeamID != nil:
				for _, pid := range members[*sc.TeamID] {
					cumulative[pid] += sc.Points
				}
			}
		}
		points := make(map[string]int64, len(cumulative))
		for pid, v := range cumulative {
			points[fmt.Sprintf("%d", pid)] = v
		}
		series = append(series, SeriesRow{EpisodeID: ep.ID, Number: ep.Number, Name: ep.Name, Points: points})
	}
	return lb, series
}

// NullableString distinguishes an absent JSON field from an explicit null.
type NullableString struct {
	Set   bool
	Value *string
}

// UnmarshalJSON implements json.Unmarshaler.
func (n *NullableString) UnmarshalJSON(b []byte) error {
	n.Set = true
	if string(b) == "null" {
		n.Value = nil
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	n.Value = &s
	return nil
}
