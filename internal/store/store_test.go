package store

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"strconv"
	"strings"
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

func TestPersonPhotoRoundTrip(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	p, err := s.CreatePerson(ctx, "Alice")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.GetPersonPhoto(p.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetPersonPhoto without photo = %v, want ErrNotFound", err)
	}

	data := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 1, 2, 3}
	if err := s.SetPersonPhoto(p.ID, "image/png", data); err != nil {
		t.Fatalf("SetPersonPhoto: %v", err)
	}
	mime, got, err := s.GetPersonPhoto(p.ID)
	if err != nil {
		t.Fatalf("GetPersonPhoto: %v", err)
	}
	if mime != "image/png" || !bytes.Equal(got, data) {
		t.Errorf("GetPersonPhoto = %q, %v; want image/png, %v", mime, got, data)
	}

	wantURL := "/api/photos/person/" + strconv.FormatInt(p.ID, 10)
	people, err := s.ListPeople(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(people) != 1 || people[0].PhotoURL != wantURL {
		t.Errorf("ListPeople photoUrl = %+v, want %s", people, wantURL)
	}
	one, err := s.GetPerson(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if one.PhotoURL != wantURL || one.Name != "Alice" {
		t.Errorf("GetPerson = %+v, want name Alice photoUrl %s", one, wantURL)
	}

	if err := s.ClearPersonPhoto(p.ID); err != nil {
		t.Fatalf("ClearPersonPhoto: %v", err)
	}
	if _, _, err := s.GetPersonPhoto(p.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetPersonPhoto after clear = %v, want ErrNotFound", err)
	}
	if err := s.ClearPersonPhoto(p.ID); err != nil {
		t.Errorf("second ClearPersonPhoto = %v, want nil (idempotent)", err)
	}
	one, err = s.GetPerson(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if one.PhotoURL != "" {
		t.Errorf("photoUrl after clear = %q, want empty", one.PhotoURL)
	}

	if err := s.SetPersonPhoto(9999, "image/png", data); !errors.Is(err, ErrNotFound) {
		t.Errorf("SetPersonPhoto unknown = %v, want ErrNotFound", err)
	}
	if _, _, err := s.GetPersonPhoto(9999); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetPersonPhoto unknown = %v, want ErrNotFound", err)
	}
	if err := s.ClearPersonPhoto(9999); !errors.Is(err, ErrNotFound) {
		t.Errorf("ClearPersonPhoto unknown = %v, want ErrNotFound", err)
	}
}

func TestTeamPhotoRoundTrip(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	alice, err := s.CreatePerson(ctx, "Alice")
	if err != nil {
		t.Fatal(err)
	}
	team, err := s.CreateTeam(ctx, "The Reds", []int64{alice.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.GetTeamPhoto(team.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetTeamPhoto without photo = %v, want ErrNotFound", err)
	}

	data := []byte{0xff, 0xd8, 0xff, 0xe0, 4, 5, 6}
	if err := s.SetTeamPhoto(team.ID, "image/jpeg", data); err != nil {
		t.Fatalf("SetTeamPhoto: %v", err)
	}
	mime, got, err := s.GetTeamPhoto(team.ID)
	if err != nil {
		t.Fatalf("GetTeamPhoto: %v", err)
	}
	if mime != "image/jpeg" || !bytes.Equal(got, data) {
		t.Errorf("GetTeamPhoto = %q, %v; want image/jpeg, %v", mime, got, data)
	}

	wantURL := "/api/photos/team/" + strconv.FormatInt(team.ID, 10)
	teams, err := s.ListTeams(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(teams) != 1 || teams[0].PhotoURL != wantURL || len(teams[0].MemberIDs) != 1 {
		t.Errorf("ListTeams = %+v, want photoUrl %s and one member", teams, wantURL)
	}
	one, err := s.GetTeam(team.ID)
	if err != nil {
		t.Fatal(err)
	}
	if one.PhotoURL != wantURL || one.Name != "The Reds" {
		t.Errorf("GetTeam = %+v, want name The Reds photoUrl %s", one, wantURL)
	}

	if err := s.ClearTeamPhoto(team.ID); err != nil {
		t.Fatalf("ClearTeamPhoto: %v", err)
	}
	if _, _, err := s.GetTeamPhoto(team.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetTeamPhoto after clear = %v, want ErrNotFound", err)
	}
	if err := s.ClearTeamPhoto(team.ID); err != nil {
		t.Errorf("second ClearTeamPhoto = %v, want nil (idempotent)", err)
	}
	if err := s.SetTeamPhoto(9999, "image/png", data); !errors.Is(err, ErrNotFound) {
		t.Errorf("SetTeamPhoto unknown = %v, want ErrNotFound", err)
	}
	if err := s.ClearTeamPhoto(9999); !errors.Is(err, ErrNotFound) {
		t.Errorf("ClearTeamPhoto unknown = %v, want ErrNotFound", err)
	}
}

func TestMigrateWithoutPhotoColumns(t *testing.T) {
	// Opening twice must tolerate the additive ALTER TABLE statements.
	path := filepath.Join(t.TempDir(), "repeat.db")
	ctx := context.Background()

	first, err := Open(path)
	if err != nil {
		t.Fatalf("first open: %v", err)
	}
	p, err := first.CreatePerson(ctx, "Alice")
	if err != nil {
		t.Fatal(err)
	}
	data := []byte{0x89, 'P', 'N', 'G'}
	if err := first.SetPersonPhoto(p.ID, "image/png", data); err != nil {
		t.Fatal(err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}

	second, err := Open(path)
	if err != nil {
		t.Fatalf("second open (repeat migration): %v", err)
	}
	defer second.Close()
	if _, got, err := second.GetPersonPhoto(p.ID); err != nil || !bytes.Equal(got, data) {
		t.Errorf("photo after reopen = %v, %v; want %v", got, err, data)
	}
}

func TestPersonEmail(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	p, err := s.CreatePerson(ctx, "Alice", "  alice@example.com  ")
	if err != nil {
		t.Fatalf("create with email: %v", err)
	}
	if p.Email != "alice@example.com" {
		t.Errorf("create email = %q, want trimmed", p.Email)
	}

	one, err := s.GetPerson(p.ID)
	if err != nil {
		t.Fatalf("GetPerson: %v", err)
	}
	if one.Email != "alice@example.com" {
		t.Errorf("GetPerson email = %q", one.Email)
	}
	people, err := s.ListPeople(ctx)
	if err != nil {
		t.Fatalf("ListPeople: %v", err)
	}
	if len(people) != 1 || people[0].Email != "alice@example.com" {
		t.Errorf("ListPeople = %+v", people)
	}

	// Update with a new email.
	updated, err := s.UpdatePerson(ctx, p.ID, "Alicia", "a@b.co")
	if err != nil {
		t.Fatalf("UpdatePerson with email: %v", err)
	}
	if updated.Email != "a@b.co" || updated.Name != "Alicia" {
		t.Errorf("updated = %+v", updated)
	}

	// Update without email preserves it.
	renamed, err := s.UpdatePerson(ctx, p.ID, "Alice")
	if err != nil {
		t.Fatalf("UpdatePerson without email: %v", err)
	}
	if renamed.Email != "a@b.co" {
		t.Errorf("email after emailless update = %q, want preserved", renamed.Email)
	}

	// Empty email is valid and clears it.
	cleared, err := s.UpdatePerson(ctx, p.ID, "Alice", "")
	if err != nil {
		t.Fatalf("UpdatePerson clearing email: %v", err)
	}
	if cleared.Email != "" {
		t.Errorf("email after clear = %q", cleared.Email)
	}

	// Optional email omitted entirely on create.
	noEmail, err := s.CreatePerson(ctx, "Bob")
	if err != nil {
		t.Fatalf("create without email: %v", err)
	}
	if noEmail.Email != "" {
		t.Errorf("default email = %q, want empty", noEmail.Email)
	}

	for _, bad := range []string{"no-at", "a@", "@example.com", "a b@example.com"} {
		if _, err := s.CreatePerson(ctx, "Bad "+bad, bad); err == nil {
			t.Errorf("create with invalid email %q succeeded", bad)
		}
	}
	if _, err := s.CreatePerson(ctx, "Long", strings.Repeat("x", 250)+"@example.com"); err == nil {
		t.Error("create with over-254-rune email succeeded")
	}
	// Exactly 254 runes is accepted (242 local + 12 for "@example.com").
	exact := strings.Repeat("x", 242) + "@example.com"
	if got, err := s.CreatePerson(ctx, "Exact", exact); err != nil || got.Email != exact {
		t.Errorf("254-rune email = %q, %v; want accepted", got.Email, err)
	}
	if _, err := s.UpdatePerson(ctx, p.ID, "Alice", "broken"); err == nil {
		t.Error("update with invalid email succeeded")
	}

	withEmail, err := s.CreatePersonWithEmail(ctx, "Carol", "carol@example.com")
	if err != nil || withEmail.Email != "carol@example.com" {
		t.Errorf("CreatePersonWithEmail = %+v, %v", withEmail, err)
	}
}

func TestTeamRankingsAndSeries(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	alice, _ := s.CreatePerson(ctx, "Alice")
	bob, _ := s.CreatePerson(ctx, "Bob")
	carol, _ := s.CreatePerson(ctx, "Carol")
	reds, err := s.CreateTeam(ctx, "Reds", []int64{alice.ID, bob.ID})
	if err != nil {
		t.Fatal(err)
	}
	blues, err := s.CreateTeam(ctx, "Blues", []int64{carol.ID})
	if err != nil {
		t.Fatal(err)
	}
	ep1, _ := s.CreateEpisode(ctx, nil, "One", nil)
	ep2, _ := s.CreateEpisode(ctx, nil, "Two", nil)

	if _, err := s.CreateScores(ctx, []ScoreInput{
		{EpisodeID: ep1.ID, PersonID: &alice.ID, Points: 5},
		{EpisodeID: ep1.ID, TeamID: &reds.ID, Points: 4},
		{EpisodeID: ep2.ID, PersonID: &alice.ID, Points: 2},
		{EpisodeID: ep2.ID, PersonID: &bob.ID, Points: 3},
		{EpisodeID: ep2.ID, TeamID: &blues.ID, Points: 10},
	}); err != nil {
		t.Fatal(err)
	}

	st, err := s.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Leaderboard.Teams) != 2 {
		t.Fatalf("teams = %d, want 2", len(st.Leaderboard.Teams))
	}
	first := st.Leaderboard.Teams[0]
	if first.TeamID != reds.ID || first.Rank != 1 {
		t.Errorf("first team = %+v, want Reds rank 1", first)
	}
	if first.Points != 4 || first.MemberPoints != 10 || first.TotalPoints != 14 {
		t.Errorf("Reds points/member/total = %d/%d/%d, want 4/10/14",
			first.Points, first.MemberPoints, first.TotalPoints)
	}
	second := st.Leaderboard.Teams[1]
	if second.TeamID != blues.ID || second.Rank != 2 || second.TotalPoints != 10 {
		t.Errorf("second team = %+v, want Blues rank 2 total 10", second)
	}

	k := func(id int64) string { return strconv.FormatInt(id, 10) }
	if len(st.TeamSeries) != 2 {
		t.Fatalf("teamSeries rows = %d, want 2", len(st.TeamSeries))
	}
	if got := st.TeamSeries[0].Points[k(reds.ID)]; got != 9 {
		t.Errorf("teamSeries ep1 Reds = %d, want 9", got)
	}
	if got := st.TeamSeries[1].Points[k(reds.ID)]; got != 14 {
		t.Errorf("teamSeries ep2 Reds = %d, want 14", got)
	}
	if got := st.TeamSeries[1].Points[k(blues.ID)]; got != 10 {
		t.Errorf("teamSeries ep2 Blues = %d, want 10", got)
	}

	if len(st.EpisodeDistribution) != 2 || len(st.TeamEpisodeDistribution) != 2 {
		t.Fatalf("distribution rows = %d/%d, want 2/2",
			len(st.EpisodeDistribution), len(st.TeamEpisodeDistribution))
	}
	ep1Dist := st.EpisodeDistribution[0]
	if ep1Dist.EpisodeNumber != 1 || ep1Dist.Points[k(alice.ID)] != 9 || ep1Dist.Points[k(bob.ID)] != 4 {
		t.Errorf("episodeDistribution ep1 = %+v", ep1Dist)
	}
	ep2Dist := st.EpisodeDistribution[1]
	if ep2Dist.Points[k(alice.ID)] != 2 || ep2Dist.Points[k(bob.ID)] != 3 || ep2Dist.Points[k(carol.ID)] != 10 {
		t.Errorf("episodeDistribution ep2 = %+v", ep2Dist)
	}
	teamEp1 := st.TeamEpisodeDistribution[0]
	if teamEp1.Points[k(reds.ID)] != 9 || teamEp1.Points[k(blues.ID)] != 0 {
		t.Errorf("teamEpisodeDistribution ep1 = %+v", teamEp1)
	}
	teamEp2 := st.TeamEpisodeDistribution[1]
	if teamEp2.Points[k(reds.ID)] != 5 || teamEp2.Points[k(blues.ID)] != 10 {
		t.Errorf("teamEpisodeDistribution ep2 = %+v", teamEp2)
	}

	// A state with only direct team scores keeps Points == TotalPoints.
	plain, err := s.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if plain.Leaderboard.Teams[0].TotalPoints < plain.Leaderboard.Teams[0].Points {
		t.Error("total points fell below direct points")
	}
}

func TestAdminPasswordOverrideStore(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	got, err := s.GetAdminPasswordOverride(ctx)
	if err != nil || got != "" {
		t.Fatalf("initial override = %q, %v; want empty", got, err)
	}
	if err := s.SetAdminPasswordOverride(ctx, "secret1"); err != nil {
		t.Fatalf("set: %v", err)
	}
	if got, _ := s.GetAdminPasswordOverride(ctx); got != "secret1" {
		t.Errorf("override = %q, want secret1", got)
	}
	if err := s.SetAdminPasswordOverride(ctx, "abc"); err == nil {
		t.Error("3-char password accepted")
	}
	if err := s.SetAdminPasswordOverride(ctx, ""); err != nil {
		t.Fatalf("clear: %v", err)
	}
	if got, _ := s.GetAdminPasswordOverride(ctx); got != "" {
		t.Errorf("override after clear = %q, want empty", got)
	}
}

func TestUmamiSettingsStore(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	u, err := s.GetUmamiSettings(ctx)
	if err != nil {
		t.Fatalf("get defaults: %v", err)
	}
	if !u.Enabled {
		t.Errorf("default enabled = false, want true")
	}
	if u.TrackerURL != "https://umami.vandijke.xyz" {
		t.Errorf("default tracker url = %q", u.TrackerURL)
	}
	if u.WebsiteID != "726a394e-0afb-4856-b6a1-af5ccb0532a9" {
		t.Errorf("default website id = %q", u.WebsiteID)
	}
	if u.EnableAdminTracking {
		t.Errorf("default admin tracking = true, want false")
	}

	updated, err := s.UpdateUmamiSettings(ctx, UmamiSettings{
		Enabled:             true,
		TrackerURL:          "  https://analytics.example/  ",
		WebsiteID:           "  site-1  ",
		EnableAdminTracking: true,
	})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if updated.TrackerURL != "https://analytics.example" {
		t.Errorf("tracker url = %q, want trimmed trailing slash", updated.TrackerURL)
	}
	if updated.WebsiteID != "site-1" || !updated.EnableAdminTracking {
		t.Errorf("updated = %+v", updated)
	}
	back, _ := s.GetUmamiSettings(ctx)
	if back != updated {
		t.Errorf("persisted = %+v, want %+v", back, updated)
	}
}

func TestReplaceEpisodeScoresScopedToTasks(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	alice, _ := s.CreatePerson(ctx, "Alice")
	bob, _ := s.CreatePerson(ctx, "Bob")
	ep, _ := s.CreateEpisode(ctx, nil, "One", nil)
	taskA, err := s.CreateTask(ctx, ep.ID, "Task A")
	if err != nil {
		t.Fatal(err)
	}
	taskB, err := s.CreateTask(ctx, ep.ID, "Task B")
	if err != nil {
		t.Fatal(err)
	}
	aID, bID := taskA.ID, taskB.ID

	if _, err := s.CreateScores(ctx, []ScoreInput{
		{EpisodeID: ep.ID, TaskID: &aID, PersonID: &alice.ID, Points: 5},
		{EpisodeID: ep.ID, TaskID: &bID, PersonID: &bob.ID, Points: 3},
		{EpisodeID: ep.ID, PersonID: &alice.ID, Points: 1},
	}); err != nil {
		t.Fatal(err)
	}

	// Replacing task A's scores must keep task B's and the episode-level score.
	if n, err := s.ReplaceEpisodeScores(ctx, ep.ID, []ScoreInput{
		{EpisodeID: ep.ID, TaskID: &aID, PersonID: &bob.ID, Points: 9},
	}); err != nil || n != 1 {
		t.Fatalf("replace task A = %d, %v", n, err)
	}
	scores, err := s.ListScores(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(scores) != 3 {
		t.Fatalf("scores after task A replace = %d, want 3: %+v", len(scores), scores)
	}
	find := func(taskID *int64, personID int64) (int64, bool) {
		for _, sc := range scores {
			if sc.PersonID != nil && *sc.PersonID == personID && ((sc.TaskID == nil && taskID == nil) || (sc.TaskID != nil && taskID != nil && *sc.TaskID == *taskID)) {
				return sc.Points, true
			}
		}
		return 0, false
	}
	if pts, ok := find(&aID, bob.ID); !ok || pts != 9 {
		t.Errorf("task A Bob = %d/%v, want 9", pts, ok)
	}
	if pts, ok := find(&bID, bob.ID); !ok || pts != 3 {
		t.Errorf("task B Bob changed: %d/%v, want 3", pts, ok)
	}
	if pts, ok := find(nil, alice.ID); !ok || pts != 1 {
		t.Errorf("episode-level Alice changed: %d/%v, want 1", pts, ok)
	}

	// Replacing task B only replaces task B.
	if n, err := s.ReplaceTaskScores(ctx, bID, []ScoreInput{
		{PersonID: &alice.ID, Points: 4},
	}); err != nil || n != 1 {
		t.Fatalf("replace task B = %d, %v", n, err)
	}
	scores, _ = s.ListScores(ctx)
	if len(scores) != 3 {
		t.Fatalf("scores after task B replace = %d, want 3", len(scores))
	}
	if pts, ok := find(&aID, bob.ID); !ok || pts != 9 {
		t.Errorf("task A Bob after B replace = %d/%v, want 9", pts, ok)
	}
	if pts, ok := find(&bID, alice.ID); !ok || pts != 4 {
		t.Errorf("task B Alice = %d/%v, want 4", pts, ok)
	}
	if _, ok := find(&bID, bob.ID); ok {
		t.Error("stale task B Bob score survived")
	}
	if pts, ok := find(nil, alice.ID); !ok || pts != 1 {
		t.Errorf("episode-level Alice after B replace = %d/%v, want 1", pts, ok)
	}

	// An empty payload still clears the whole episode.
	if n, err := s.ReplaceEpisodeScores(ctx, ep.ID, nil); err != nil || n != 0 {
		t.Fatalf("clear episode = %d, %v", n, err)
	}
	if scores, _ := s.ListScores(ctx); len(scores) != 0 {
		t.Errorf("scores after clear = %d, want 0", len(scores))
	}
}

func TestTaskSeriesAndDistribution(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	alice, _ := s.CreatePerson(ctx, "Alice")
	bob, _ := s.CreatePerson(ctx, "Bob")
	ep1, _ := s.CreateEpisode(ctx, nil, "One", nil)
	ep2, _ := s.CreateEpisode(ctx, nil, "Two", nil)
	taskA, err := s.CreateTask(ctx, ep1.ID, "Task A")
	if err != nil {
		t.Fatal(err)
	}
	taskB, err := s.CreateTask(ctx, ep1.ID, "Task B")
	if err != nil {
		t.Fatal(err)
	}
	taskC, err := s.CreateTask(ctx, ep2.ID, "Task C")
	if err != nil {
		t.Fatal(err)
	}
	aID, bID, cID := taskA.ID, taskB.ID, taskC.ID

	if _, err := s.CreateScores(ctx, []ScoreInput{
		{EpisodeID: ep1.ID, TaskID: &aID, PersonID: &alice.ID, Points: 5},
		{EpisodeID: ep1.ID, TaskID: &bID, PersonID: &bob.ID, Points: 3},
		{EpisodeID: ep2.ID, TaskID: &cID, PersonID: &alice.ID, Points: 2},
	}); err != nil {
		t.Fatal(err)
	}

	st, err := s.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	k := func(id int64) string { return strconv.FormatInt(id, 10) }
	if len(st.TaskEpisodeDistribution) != 2 {
		t.Fatalf("taskEpisodeDistribution rows = %d, want 2", len(st.TaskEpisodeDistribution))
	}
	ep1Task := st.TaskEpisodeDistribution[0]
	if ep1Task.Points[k(aID)] != 5 || ep1Task.Points[k(bID)] != 3 || ep1Task.Points[k(cID)] != 0 {
		t.Errorf("task distribution ep1 = %+v", ep1Task)
	}
	ep2d := st.TaskEpisodeDistribution[1]
	if ep2d.Points[k(aID)] != 0 || ep2d.Points[k(bID)] != 0 || ep2d.Points[k(cID)] != 2 {
		t.Errorf("task distribution ep2 = %+v", ep2d)
	}

	if len(st.TaskSeries) != 2 {
		t.Fatalf("taskSeries rows = %d, want 2", len(st.TaskSeries))
	}
	if got := st.TaskSeries[0].Points[k(aID)]; got != 5 {
		t.Errorf("taskSeries ep1 A = %d, want 5", got)
	}
	if got := st.TaskSeries[1].Points[k(aID)]; got != 5 {
		t.Errorf("taskSeries ep2 A = %d, want cumulative 5", got)
	}
	if got := st.TaskSeries[1].Points[k(cID)]; got != 2 {
		t.Errorf("taskSeries ep2 C = %d, want 2", got)
	}
}

func TestTaskSeriesIncludesIndividualAndTeamScores(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	alice, _ := s.CreatePerson(ctx, "Alice")
	bob, _ := s.CreatePerson(ctx, "Bob")
	reds, err := s.CreateTeam(ctx, "Reds", []int64{alice.ID, bob.ID})
	if err != nil {
		t.Fatal(err)
	}
	ep, _ := s.CreateEpisode(ctx, nil, "One", nil)
	taskA, _ := s.CreateTask(ctx, ep.ID, "Task A")
	taskB, _ := s.CreateTask(ctx, ep.ID, "Task B")
	aID, bID := taskA.ID, taskB.ID

	if _, err := s.CreateScores(ctx, []ScoreInput{
		{EpisodeID: ep.ID, TaskID: &aID, PersonID: &alice.ID, Points: 5},
		{EpisodeID: ep.ID, TaskID: &aID, TeamID: &reds.ID, Points: 4},
		{EpisodeID: ep.ID, TaskID: &bID, PersonID: &bob.ID, Points: 3},
	}); err != nil {
		t.Fatal(err)
	}

	st, err := s.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	k := func(id int64) string { return strconv.FormatInt(id, 10) }
	if len(st.TaskEpisodeDistribution) != 1 || len(st.TaskSeries) != 1 {
		t.Fatalf("task rows = %d/%d, want 1/1", len(st.TaskEpisodeDistribution), len(st.TaskSeries))
	}
	dist := st.TaskEpisodeDistribution[0]
	if dist.Points[k(aID)] != 9 {
		t.Errorf("task A total = %d, want 9 (individual 5 + team 4)", dist.Points[k(aID)])
	}
	if dist.Points[k(bID)] != 3 {
		t.Errorf("task B total = %d, want 3", dist.Points[k(bID)])
	}
	ser := st.TaskSeries[0]
	if ser.Points[k(aID)] != 9 || ser.Points[k(bID)] != 3 {
		t.Errorf("task series = %+v, want A=9 B=3", ser.Points)
	}

	// Person and team aggregations still include both score kinds.
	if got := st.EpisodeDistribution[0].Points[k(alice.ID)]; got != 9 {
		t.Errorf("alice episode points = %d, want 9", got)
	}
	if got := st.EpisodeDistribution[0].Points[k(bob.ID)]; got != 7 {
		t.Errorf("bob episode points = %d, want 7", got)
	}
	if got := st.TeamEpisodeDistribution[0].Points[k(reds.ID)]; got != 12 {
		t.Errorf("reds episode points = %d, want 12 (team 4 + members 8)", got)
	}
}

func TestReplaceTaskScoresUnknownTask(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	if _, err := s.ReplaceTaskScores(ctx, 9999, nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("ReplaceTaskScores unknown = %v, want ErrNotFound", err)
	}
}
