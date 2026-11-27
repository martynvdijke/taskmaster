package store

import (
	"context"
	"path/filepath"
	"testing"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "store.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestPragmasEnabled(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	var fk int
	if err := s.db.QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&fk); err != nil {
		t.Fatalf("pragma foreign_keys: %v", err)
	}
	if fk != 1 {
		t.Errorf("foreign_keys = %d, want 1", fk)
	}
	var mode string
	if err := s.db.QueryRowContext(ctx, `PRAGMA journal_mode`).Scan(&mode); err != nil {
		t.Fatalf("pragma journal_mode: %v", err)
	}
	if mode != "wal" {
		t.Errorf("journal_mode = %q, want wal", mode)
	}
	var timeout int
	if err := s.db.QueryRowContext(ctx, `PRAGMA busy_timeout`).Scan(&timeout); err != nil {
		t.Fatalf("pragma busy_timeout: %v", err)
	}
	if timeout != 5000 {
		t.Errorf("busy_timeout = %d, want 5000", timeout)
	}
}

func TestScoreSubjectCheck(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	p, err := s.CreatePerson(ctx, "Alice")
	if err != nil {
		t.Fatal(err)
	}
	ep, err := s.CreateEpisode(ctx, nil, "One", nil)
	if err != nil {
		t.Fatal(err)
	}

	// Neither subject.
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO score(episode_id, task_id, person_id, team_id, points) VALUES(?, NULL, NULL, NULL, 1)`,
		ep.ID); err == nil {
		t.Error("score with no subject was accepted")
	}

	// Both subjects (team does not need to exist for the CHECK to fire).
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO score(episode_id, task_id, person_id, team_id, points) VALUES(?, NULL, ?, 999, 1)`,
		ep.ID, p.ID); err == nil {
		t.Error("score with both subjects was accepted")
	}
}

func TestCascadeDeletes(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	alice, err := s.CreatePerson(ctx, "Alice")
	if err != nil {
		t.Fatal(err)
	}
	bob, err := s.CreatePerson(ctx, "Bob")
	if err != nil {
		t.Fatal(err)
	}
	team, err := s.CreateTeam(ctx, "Reds", []int64{alice.ID, bob.ID})
	if err != nil {
		t.Fatal(err)
	}
	ep, err := s.CreateEpisode(ctx, nil, "One", nil)
	if err != nil {
		t.Fatal(err)
	}
	task, err := s.CreateTask(ctx, ep.ID, "Prize task")
	if err != nil {
		t.Fatal(err)
	}
	taskID := task.ID
	if _, err := s.CreateScores(ctx, []ScoreInput{
		{EpisodeID: ep.ID, PersonID: &alice.ID, Points: 1},
		{EpisodeID: ep.ID, TeamID: &team.ID, Points: 2},
		{EpisodeID: ep.ID, TaskID: &taskID, PersonID: &bob.ID, Points: 3},
	}); err != nil {
		t.Fatalf("create scores: %v", err)
	}

	count := func(query string, args ...any) int {
		t.Helper()
		var n int
		if err := s.db.QueryRowContext(ctx, query, args...).Scan(&n); err != nil {
			t.Fatalf("count: %v", err)
		}
		return n
	}

	// Deleting a person removes membership and their scores.
	if err := s.DeletePerson(ctx, alice.ID); err != nil {
		t.Fatal(err)
	}
	if n := count(`SELECT COUNT(*) FROM team_member WHERE person_id = ?`, alice.ID); n != 0 {
		t.Errorf("team_member rows after person delete = %d", n)
	}
	if n := count(`SELECT COUNT(*) FROM score WHERE person_id = ?`, alice.ID); n != 0 {
		t.Errorf("person scores after person delete = %d", n)
	}

	// Deleting the episode removes its tasks and scores.
	if err := s.DeleteEpisode(ctx, ep.ID); err != nil {
		t.Fatal(err)
	}
	if n := count(`SELECT COUNT(*) FROM task WHERE episode_id = ?`, ep.ID); n != 0 {
		t.Errorf("tasks after episode delete = %d", n)
	}
	if n := count(`SELECT COUNT(*) FROM score WHERE episode_id = ?`, ep.ID); n != 0 {
		t.Errorf("scores after episode delete = %d", n)
	}

	// Deleting a team removes its scores.
	ep2, err := s.CreateEpisode(ctx, nil, "Two", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateScores(ctx, []ScoreInput{{EpisodeID: ep2.ID, TeamID: &team.ID, Points: 4}}); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteTeam(ctx, team.ID); err != nil {
		t.Fatal(err)
	}
	if n := count(`SELECT COUNT(*) FROM score WHERE team_id = ?`, team.ID); n != 0 {
		t.Errorf("team scores after team delete = %d", n)
	}
	if n := count(`SELECT COUNT(*) FROM team_member WHERE team_id = ?`, team.ID); n != 0 {
		t.Errorf("team_member rows after team delete = %d", n)
	}
}

func TestEpisodeAutoNumberAndPatch(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	first, err := s.CreateEpisode(ctx, nil, "First", nil)
	if err != nil {
		t.Fatal(err)
	}
	if first.Number != 1 {
		t.Errorf("auto number = %d, want 1", first.Number)
	}
	second, err := s.CreateEpisode(ctx, nil, "Second", nil)
	if err != nil {
		t.Fatal(err)
	}
	if second.Number != 2 {
		t.Errorf("auto number = %d, want 2", second.Number)
	}

	date := "2026-01-05"
	updated, err := s.UpdateEpisode(ctx, second.ID, nil, nil, &NullableString{Set: true, Value: &date})
	if err != nil {
		t.Fatal(err)
	}
	if updated.PlayedOn == nil || *updated.PlayedOn != date {
		t.Errorf("playedOn = %v, want %s", updated.PlayedOn, date)
	}

	cleared, err := s.UpdateEpisode(ctx, second.ID, nil, nil, &NullableString{Set: true, Value: nil})
	if err != nil {
		t.Fatal(err)
	}
	if cleared.PlayedOn != nil {
		t.Errorf("playedOn = %v, want nil after clear", cleared.PlayedOn)
	}

	if _, err := s.UpdateEpisode(ctx, second.ID, nil, nil, &NullableString{Set: true, Value: strPtr("05/01/2026")}); err == nil {
		t.Error("invalid playedOn was accepted")
	}
}

func strPtr(s string) *string { return &s }
