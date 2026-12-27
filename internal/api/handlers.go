package api

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"taskmaster/internal/store"
)

// maxPhotoBytes is the largest accepted photo upload (2 MiB).
const maxPhotoBytes = 2 << 20

// ---------- state ----------

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	st, err := s.st.State(r.Context())
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// ---------- people ----------

// personReq is the JSON body for creating or updating a person.
type personReq struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

// handleListPeople returns every person, including email and photo URL.
func (s *Server) handleListPeople(w http.ResponseWriter, r *http.Request) {
	people, err := s.st.ListPeople(r.Context())
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, people)
}

func (s *Server) handleCreatePerson(w http.ResponseWriter, r *http.Request) {
	var body personReq
	if !decodeJSON(w, r, &body) {
		return
	}
	p, err := s.st.CreatePerson(r.Context(), body.Name, body.Email)
	if err != nil {
		s.auditStoreFailure(r, "person.create", "person", "", err, map[string]any{"name": body.Name})
		respondError(w, err)
		return
	}
	s.audit(r, auditEvent{
		Action: "person.create", EntityType: "person", EntityID: idString(p.ID),
		Summary:  fmt.Sprintf("admin created person #%d (%s)", p.ID, p.Name),
		Metadata: map[string]any{"name": p.Name, "email": p.Email},
	})
	writeJSON(w, http.StatusCreated, p)
}

func (s *Server) handleUpdatePerson(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var body personReq
	if !decodeJSON(w, r, &body) {
		return
	}
	p, err := s.st.UpdatePerson(r.Context(), id, body.Name, body.Email)
	if err != nil {
		s.auditStoreFailure(r, "person.update", "person", idString(id), err, map[string]any{"name": body.Name})
		respondError(w, err)
		return
	}
	s.audit(r, auditEvent{
		Action: "person.update", EntityType: "person", EntityID: idString(p.ID),
		Summary:  fmt.Sprintf("admin updated person #%d (%s)", p.ID, p.Name),
		Metadata: map[string]any{"name": p.Name, "email": p.Email},
	})
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) handleDeletePerson(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.st.DeletePerson(r.Context(), id); err != nil {
		s.auditStoreFailure(r, "person.delete", "person", idString(id), err, nil)
		respondError(w, err)
		return
	}
	s.audit(r, auditEvent{
		Action: "person.delete", EntityType: "person", EntityID: idString(id),
		Summary: fmt.Sprintf("admin deleted person #%d", id),
	})
	w.WriteHeader(http.StatusNoContent)
}

// ---------- teams ----------

type teamBody struct {
	Name      string  `json:"name"`
	MemberIDs []int64 `json:"memberIds"`
}

// handleListTeams returns every team with its member ids and photo URL.
func (s *Server) handleListTeams(w http.ResponseWriter, r *http.Request) {
	teams, err := s.st.ListTeams(r.Context())
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, teams)
}

func (s *Server) handleCreateTeam(w http.ResponseWriter, r *http.Request) {
	var body teamBody
	if !decodeJSON(w, r, &body) {
		return
	}
	t, err := s.st.CreateTeam(r.Context(), body.Name, body.MemberIDs)
	if err != nil {
		s.auditStoreFailure(r, "team.create", "team", "", err, map[string]any{"name": body.Name})
		respondError(w, err)
		return
	}
	s.audit(r, auditEvent{
		Action: "team.create", EntityType: "team", EntityID: idString(t.ID),
		Summary:  fmt.Sprintf("admin created team #%d (%s) with %d member(s)", t.ID, t.Name, len(t.MemberIDs)),
		Metadata: map[string]any{"name": t.Name, "memberIds": t.MemberIDs},
	})
	writeJSON(w, http.StatusCreated, t)
}

func (s *Server) handleUpdateTeam(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var body struct {
		Name      *string  `json:"name"`
		MemberIDs *[]int64 `json:"memberIds"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	t, err := s.st.UpdateTeam(r.Context(), id, body.Name, body.MemberIDs)
	if err != nil {
		s.auditStoreFailure(r, "team.update", "team", idString(id), err, nil)
		respondError(w, err)
		return
	}
	s.audit(r, auditEvent{
		Action: "team.update", EntityType: "team", EntityID: idString(t.ID),
		Summary:  fmt.Sprintf("admin updated team #%d (%s)", t.ID, t.Name),
		Metadata: map[string]any{"name": t.Name, "memberIds": t.MemberIDs},
	})
	writeJSON(w, http.StatusOK, t)
}

func (s *Server) handleDeleteTeam(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.st.DeleteTeam(r.Context(), id); err != nil {
		s.auditStoreFailure(r, "team.delete", "team", idString(id), err, nil)
		respondError(w, err)
		return
	}
	s.audit(r, auditEvent{
		Action: "team.delete", EntityType: "team", EntityID: idString(id),
		Summary: fmt.Sprintf("admin deleted team #%d", id),
	})
	w.WriteHeader(http.StatusNoContent)
}

// ---------- episodes ----------

func (s *Server) handleCreateEpisode(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Number   *int64  `json:"number"`
		Name     string  `json:"name"`
		PlayedOn *string `json:"playedOn"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	ep, err := s.st.CreateEpisode(r.Context(), body.Number, body.Name, body.PlayedOn)
	if err != nil {
		s.auditStoreFailure(r, "episode.create", "episode", "", err, map[string]any{"name": body.Name})
		respondError(w, err)
		return
	}
	s.audit(r, auditEvent{
		Action: "episode.create", EntityType: "episode", EntityID: idString(ep.ID),
		Summary:  fmt.Sprintf("admin created episode #%d (%s)", ep.Number, ep.Name),
		Metadata: map[string]any{"number": ep.Number, "name": ep.Name, "playedOn": ep.PlayedOn},
	})
	writeJSON(w, http.StatusCreated, ep)
}

func (s *Server) handleUpdateEpisode(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var body struct {
		Number   *int64               `json:"number"`
		Name     *string              `json:"name"`
		PlayedOn store.NullableString `json:"playedOn"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	ep, err := s.st.UpdateEpisode(r.Context(), id, body.Number, body.Name, &body.PlayedOn)
	if err != nil {
		s.auditStoreFailure(r, "episode.update", "episode", idString(id), err, nil)
		respondError(w, err)
		return
	}
	s.audit(r, auditEvent{
		Action: "episode.update", EntityType: "episode", EntityID: idString(ep.ID),
		Summary:  fmt.Sprintf("admin updated episode #%d (%s)", ep.Number, ep.Name),
		Metadata: map[string]any{"number": ep.Number, "name": ep.Name, "playedOn": ep.PlayedOn},
	})
	writeJSON(w, http.StatusOK, ep)
}

func (s *Server) handleDeleteEpisode(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.st.DeleteEpisode(r.Context(), id); err != nil {
		s.auditStoreFailure(r, "episode.delete", "episode", idString(id), err, nil)
		respondError(w, err)
		return
	}
	s.audit(r, auditEvent{
		Action: "episode.delete", EntityType: "episode", EntityID: idString(id),
		Summary: fmt.Sprintf("admin deleted episode #%d", id),
	})
	w.WriteHeader(http.StatusNoContent)
}

// ---------- tasks ----------

func (s *Server) handleCreateTask(w http.ResponseWriter, r *http.Request) {
	var body struct {
		EpisodeID int64  `json:"episodeId"`
		Title     string `json:"title"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	t, err := s.st.CreateTask(r.Context(), body.EpisodeID, body.Title)
	if err != nil {
		s.auditStoreFailure(r, "task.create", "task", "", err, map[string]any{"episodeId": body.EpisodeID, "title": body.Title})
		respondError(w, err)
		return
	}
	s.audit(r, auditEvent{
		Action: "task.create", EntityType: "task", EntityID: idString(t.ID),
		Summary:  fmt.Sprintf("admin created task #%d (%s) in episode #%d", t.ID, t.Title, t.EpisodeID),
		Metadata: map[string]any{"episodeId": t.EpisodeID, "title": t.Title},
	})
	writeJSON(w, http.StatusCreated, t)
}

func (s *Server) handleDeleteTask(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.st.DeleteTask(r.Context(), id); err != nil {
		s.auditStoreFailure(r, "task.delete", "task", idString(id), err, nil)
		respondError(w, err)
		return
	}
	s.audit(r, auditEvent{
		Action: "task.delete", EntityType: "task", EntityID: idString(id),
		Summary: fmt.Sprintf("admin deleted task #%d", id),
	})
	w.WriteHeader(http.StatusNoContent)
}

// ---------- scores ----------

type scoreEntry struct {
	EpisodeID int64  `json:"episodeId"`
	TaskID    *int64 `json:"taskId"`
	PersonID  *int64 `json:"personId"`
	TeamID    *int64 `json:"teamId"`
	Points    int64  `json:"points"`
}

func toInputs(entries []scoreEntry) []store.ScoreInput {
	out := make([]store.ScoreInput, len(entries))
	for i, e := range entries {
		out[i] = store.ScoreInput{
			EpisodeID: e.EpisodeID,
			TaskID:    e.TaskID,
			PersonID:  e.PersonID,
			TeamID:    e.TeamID,
			Points:    e.Points,
		}
	}
	return out
}

func (s *Server) handleCreateScores(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Entries []scoreEntry `json:"entries"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	n, err := s.st.CreateScores(r.Context(), toInputs(body.Entries))
	if err != nil {
		s.auditStoreFailure(r, "score.create", "score", "", err, scoreEntriesMetadata(body.Entries, 0))
		respondError(w, err)
		return
	}
	s.audit(r, auditEvent{
		Action: "score.create", EntityType: "score",
		Summary:  fmt.Sprintf("admin created %d score(s)", n),
		Metadata: scoreEntriesMetadata(body.Entries, n),
	})
	writeJSON(w, http.StatusCreated, map[string]int{"created": n})
}

func (s *Server) handleReplaceEpisodeScores(w http.ResponseWriter, r *http.Request) {
	var body struct {
		EpisodeID int64        `json:"episodeId"`
		Entries   []scoreEntry `json:"entries"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	entries := body.Entries
	for i := range entries {
		if entries[i].EpisodeID == 0 {
			entries[i].EpisodeID = body.EpisodeID
		} else if entries[i].EpisodeID != body.EpisodeID {
			s.audit(r, auditEvent{Action: "score.replace_episode", EntityType: "episode", EntityID: idString(body.EpisodeID), Summary: "admin failed to replace episode scores: episode mismatch", Outcome: "failure"})
			writeError(w, http.StatusBadRequest, "entry episodeId does not match episode")
			return
		}
	}
	n, err := s.st.ReplaceEpisodeScores(r.Context(), body.EpisodeID, toInputs(entries))
	if err != nil {
		s.auditStoreFailure(r, "score.replace_episode", "episode", idString(body.EpisodeID), err, scoreEntriesMetadata(entries, 0))
		respondError(w, err)
		return
	}
	s.audit(r, auditEvent{
		Action: "score.replace_episode", EntityType: "episode", EntityID: idString(body.EpisodeID),
		Summary:  fmt.Sprintf("admin replaced episode #%d scores (%d entry)", body.EpisodeID, n),
		Metadata: scoreEntriesMetadata(entries, n),
	})
	writeJSON(w, http.StatusOK, map[string]int{"created": n})
}

// handleReplaceEpisodeScoresByID replaces the score scopes present in the
// payload for the episode named in the path, leaving other task scores intact.
func (s *Server) handleReplaceEpisodeScoresByID(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var body struct {
		Entries []scoreEntry `json:"entries"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	entries := body.Entries
	for i := range entries {
		if entries[i].EpisodeID == 0 {
			entries[i].EpisodeID = id
		} else if entries[i].EpisodeID != id {
			s.audit(r, auditEvent{Action: "score.replace_episode", EntityType: "episode", EntityID: idString(id), Summary: "admin failed to replace episode scores: episode mismatch", Outcome: "failure"})
			writeError(w, http.StatusBadRequest, "entry episodeId does not match episode")
			return
		}
	}
	n, err := s.st.ReplaceEpisodeScores(r.Context(), id, toInputs(entries))
	if err != nil {
		s.auditStoreFailure(r, "score.replace_episode", "episode", idString(id), err, scoreEntriesMetadata(entries, 0))
		respondError(w, err)
		return
	}
	s.audit(r, auditEvent{
		Action: "score.replace_episode", EntityType: "episode", EntityID: idString(id),
		Summary:  fmt.Sprintf("admin replaced episode #%d scores (%d entry)", id, n),
		Metadata: scoreEntriesMetadata(entries, n),
	})
	writeJSON(w, http.StatusOK, map[string]int{"created": n})
}

// handleReplaceTaskScores replaces every score for the task named in the path,
// without touching scores for other tasks or episode-level scores.
func (s *Server) handleReplaceTaskScores(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var body struct {
		Entries []scoreEntry `json:"entries"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	n, err := s.st.ReplaceTaskScores(r.Context(), id, toInputs(body.Entries))
	if err != nil {
		s.auditStoreFailure(r, "score.replace_task", "task", idString(id), err, scoreEntriesMetadata(body.Entries, 0))
		respondError(w, err)
		return
	}
	s.audit(r, auditEvent{
		Action: "score.replace_task", EntityType: "task", EntityID: idString(id),
		Summary:  fmt.Sprintf("admin replaced task #%d scores (%d entry)", id, n),
		Metadata: scoreEntriesMetadata(body.Entries, n),
	})
	writeJSON(w, http.StatusOK, map[string]int{"created": n})
}

func (s *Server) handleDeleteScore(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.st.DeleteScore(r.Context(), id); err != nil {
		s.auditStoreFailure(r, "score.delete", "score", idString(id), err, nil)
		respondError(w, err)
		return
	}
	s.audit(r, auditEvent{
		Action: "score.delete", EntityType: "score", EntityID: idString(id),
		Summary: fmt.Sprintf("admin deleted score #%d", id),
	})
	w.WriteHeader(http.StatusNoContent)
}

// ---------- CSV import ----------

type skippedLine struct {
	Line   int    `json:"line"`
	Reason string `json:"reason"`
}

// importColumns holds the resolved header positions.
type importColumns struct {
	episode   int    // -1 when absent
	episodeBy string // "number", "name" or "auto"
	task      int
	person    int
	team      int
	points    int
}

func normHeader(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

func resolveColumns(header []string) (importColumns, string) {
	c := importColumns{episode: -1, task: -1, person: -1, team: -1, points: -1}
	for i, raw := range header {
		switch normHeader(raw) {
		case "episode number":
			c.episode, c.episodeBy = i, "number"
		case "episode name":
			c.episode, c.episodeBy = i, "name"
		case "episode":
			if c.episode < 0 {
				c.episode, c.episodeBy = i, "auto"
			}
		case "task", "task title":
			c.task = i
		case "person", "person name", "contestant":
			c.person = i
		case "team", "team name":
			c.team = i
		case "points", "score":
			c.points = i
		}
	}
	if c.points < 0 {
		return c, "csv is missing a points column"
	}
	if c.episode < 0 {
		return c, "csv is missing an episode column"
	}
	if c.person < 0 && c.team < 0 {
		return c, "csv is missing a person or team column"
	}
	return c, ""
}

func field(row []string, idx int) string {
	if idx < 0 || idx >= len(row) {
		return ""
	}
	return strings.TrimSpace(row[idx])
}

func (s *Server) handleImportScores(w http.ResponseWriter, r *http.Request) {
	var body struct {
		CSV string `json:"csv"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	st, err := s.st.State(r.Context())
	if err != nil {
		internalError(w, err)
		return
	}
	peopleByLower := map[string]int64{}
	for _, p := range st.People {
		if _, ok := peopleByLower[strings.ToLower(p.Name)]; !ok {
			peopleByLower[strings.ToLower(p.Name)] = p.ID
		}
	}
	teamsByLower := map[string]int64{}
	for _, t := range st.Teams {
		if _, ok := teamsByLower[strings.ToLower(t.Name)]; !ok {
			teamsByLower[strings.ToLower(t.Name)] = t.ID
		}
	}
	episodesByNumber := map[int64]int64{}
	episodesByName := map[string]int64{}
	for _, e := range st.Episodes {
		episodesByNumber[e.Number] = e.ID
		if _, ok := episodesByName[strings.ToLower(e.Name)]; !ok {
			episodesByName[strings.ToLower(e.Name)] = e.ID
		}
	}
	tasksByEpisode := map[int64]map[string]int64{}
	for _, e := range st.Episodes {
		m := map[string]int64{}
		for _, t := range e.Tasks {
			if _, ok := m[strings.ToLower(t.Title)]; !ok {
				m[strings.ToLower(t.Title)] = t.ID
			}
		}
		tasksByEpisode[e.ID] = m
	}

	input := strings.TrimPrefix(body.CSV, "\ufeff")
	reader := csv.NewReader(strings.NewReader(input))
	reader.FieldsPerRecord = -1
	reader.TrimLeadingSpace = true

	header, err := reader.Read()
	if err == io.EOF {
		s.audit(r, auditEvent{Action: "score.import", EntityType: "score", Summary: "admin failed to import scores: csv header row is required", Outcome: "failure"})
		writeError(w, http.StatusBadRequest, "csv header row is required")
		return
	}
	if err != nil {
		s.audit(r, auditEvent{Action: "score.import", EntityType: "score", Summary: "admin failed to import scores: invalid csv", Outcome: "failure"})
		writeError(w, http.StatusBadRequest, "invalid csv: "+err.Error())
		return
	}
	cols, problem := resolveColumns(header)
	if problem != "" {
		s.audit(r, auditEvent{Action: "score.import", EntityType: "score", Summary: "admin failed to import scores: " + problem, Outcome: "failure"})
		writeError(w, http.StatusBadRequest, problem)
		return
	}

	skipped := []skippedLine{}
	valid := []store.ScoreInput{}
	type csvScoreKey struct {
		episodeID int64
		taskID    int64
		personID  int64
		teamID    int64
	}
	seenKeys := map[csvScoreKey]bool{}
	for {
		row, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			skipped = append(skipped, skippedLine{Line: recordLine(reader, input), Reason: "invalid csv row"})
			continue
		}
		line := recordLine(reader, input)
		if len(row) != len(header) {
			skipped = append(skipped, skippedLine{Line: line, Reason: "wrong number of fields"})
			continue
		}

		episodeValue := field(row, cols.episode)
		if episodeValue == "" {
			skipped = append(skipped, skippedLine{Line: line, Reason: "missing episode"})
			continue
		}
		var episodeID int64
		var found bool
		switch cols.episodeBy {
		case "number":
			if n, err := strconv.ParseInt(episodeValue, 10, 64); err == nil {
				episodeID, found = episodesByNumber[n]
			}
		case "name":
			episodeID, found = lookupName(episodesByName, episodeValue)
		default:
			if n, err := strconv.ParseInt(episodeValue, 10, 64); err == nil {
				episodeID, found = episodesByNumber[n]
			}
			if !found {
				episodeID, found = lookupName(episodesByName, episodeValue)
			}
		}
		if !found {
			skipped = append(skipped, skippedLine{Line: line, Reason: "unknown episode"})
			continue
		}

		var taskID *int64
		if cols.task >= 0 {
			taskValue := field(row, cols.task)
			if taskValue != "" {
				id, ok := lookupName(tasksByEpisode[episodeID], taskValue)
				if !ok {
					skipped = append(skipped, skippedLine{Line: line, Reason: "unknown task"})
					continue
				}
				taskID = &id
			}
		}

		personValue := field(row, cols.person)
		teamValue := field(row, cols.team)
		var personID, teamID *int64
		switch {
		case personValue != "" && teamValue != "":
			skipped = append(skipped, skippedLine{Line: line, Reason: "ambiguous person and team"})
			continue
		case personValue != "":
			id, ok := lookupName(peopleByLower, personValue)
			if !ok {
				skipped = append(skipped, skippedLine{Line: line, Reason: "unknown person"})
				continue
			}
			personID = &id
		case teamValue != "":
			id, ok := lookupName(teamsByLower, teamValue)
			if !ok {
				skipped = append(skipped, skippedLine{Line: line, Reason: "unknown team"})
				continue
			}
			teamID = &id
		default:
			skipped = append(skipped, skippedLine{Line: line, Reason: "missing person or team"})
			continue
		}

		pointsValue := field(row, cols.points)
		if pointsValue == "" {
			skipped = append(skipped, skippedLine{Line: line, Reason: "missing points"})
			continue
		}
		points, err := strconv.ParseInt(pointsValue, 10, 64)
		if err != nil {
			skipped = append(skipped, skippedLine{Line: line, Reason: "invalid points"})
			continue
		}

		key := csvScoreKey{episodeID: episodeID}
		if taskID != nil {
			key.taskID = *taskID
		}
		if personID != nil {
			key.personID = *personID
		}
		if teamID != nil {
			key.teamID = *teamID
		}
		if seenKeys[key] {
			skipped = append(skipped, skippedLine{Line: line, Reason: "duplicate score for the same task and subject"})
			continue
		}
		seenKeys[key] = true

		valid = append(valid, store.ScoreInput{
			EpisodeID: episodeID,
			TaskID:    taskID,
			PersonID:  personID,
			TeamID:    teamID,
			Points:    points,
		})
	}

	created, err := s.st.CreateScores(r.Context(), valid)
	if err != nil {
		s.auditStoreFailure(r, "score.import", "score", "", err, map[string]any{"created": 0, "skipped": len(skipped)})
		respondError(w, err)
		return
	}
	s.audit(r, auditEvent{
		Action: "score.import", EntityType: "score",
		Summary:  fmt.Sprintf("admin imported %d score(s) from CSV (%d skipped)", created, len(skipped)),
		Metadata: map[string]any{"created": created, "skipped": len(skipped)},
	})
	writeJSON(w, http.StatusOK, map[string]any{"created": created, "skipped": skipped})
}

func lookupName(index map[string]int64, name string) (int64, bool) {
	id, ok := index[strings.ToLower(name)]
	return id, ok
}

// recordLine reports the 1-based physical line where the last read record
// starts. FieldPos is preferred; InputOffset is a panic-safe fallback for
// malformed rows where no field was parsed.
func recordLine(r *csv.Reader, input string) int {
	line := 0
	func() {
		defer func() { _ = recover() }()
		line, _ = r.FieldPos(0)
	}()
	if line > 0 {
		return line
	}
	off := r.InputOffset()
	if off < 0 {
		off = 0
	}
	if off > int64(len(input)) {
		off = int64(len(input))
	}
	return 1 + strings.Count(input[:off], "\n")
}

// ---------- photos ----------

// handleGetPhoto serves stored person/team photos publicly with a short cache
// lifetime and a validator derived from id and size.
func (s *Server) handleGetPhoto(w http.ResponseWriter, r *http.Request) {
	kind := r.PathValue("kind")
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	var (
		mime string
		data []byte
	)
	switch kind {
	case "person":
		mime, data, err = s.st.GetPersonPhoto(id)
	case "team":
		mime, data, err = s.st.GetTeamPhoto(id)
	default:
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if err != nil {
		respondError(w, err)
		return
	}
	etag := fmt.Sprintf("%q", fmt.Sprintf("%s-%d-%d", kind, id, len(data)))
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "public, max-age=300")
	if inm := r.Header.Get("If-None-Match"); inm != "" && etagMatches(inm, etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", mime)
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(data); err != nil {
		return
	}
}

// etagMatches reports whether an If-None-Match header covers etag.
func etagMatches(header, etag string) bool {
	for _, candidate := range strings.Split(header, ",") {
		candidate = strings.TrimSpace(candidate)
		if candidate == "*" || candidate == etag || candidate == "W/"+etag {
			return true
		}
	}
	return false
}

// readPhotoUpload validates the multipart "photo" field and sniffs its type.
// It writes the error response itself and reports ok=false on failure.
func (s *Server) readPhotoUpload(w http.ResponseWriter, r *http.Request) (data []byte, mime string, ok bool) {
	const formOverhead = 1 << 20
	r.Body = http.MaxBytesReader(w, r.Body, maxPhotoBytes+formOverhead)
	if err := r.ParseMultipartForm(maxPhotoBytes); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeError(w, http.StatusRequestEntityTooLarge, "photo too large")
			return nil, "", false
		}
		writeError(w, http.StatusBadRequest, "invalid multipart form")
		return nil, "", false
	}
	defer r.MultipartForm.RemoveAll()

	file, _, err := r.FormFile("photo")
	if err != nil {
		writeError(w, http.StatusBadRequest, "photo file is required")
		return nil, "", false
	}
	defer file.Close()

	data, err = io.ReadAll(io.LimitReader(file, maxPhotoBytes+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid multipart form")
		return nil, "", false
	}
	if len(data) > maxPhotoBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "photo too large")
		return nil, "", false
	}
	mime = http.DetectContentType(data)
	switch mime {
	case "image/jpeg", "image/png", "image/gif", "image/webp":
	default:
		writeError(w, http.StatusBadRequest, "unsupported image type")
		return nil, "", false
	}
	return data, mime, true
}

func (s *Server) handleUploadPersonPhoto(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	data, mime, ok := s.readPhotoUpload(w, r)
	if !ok {
		s.audit(r, auditEvent{Action: "person.photo.upload", EntityType: "person", EntityID: idString(id), Summary: fmt.Sprintf("admin failed to upload photo for person #%d", id), Outcome: "failure"})
		return
	}
	if err := s.st.SetPersonPhoto(id, mime, data); err != nil {
		s.auditStoreFailure(r, "person.photo.upload", "person", idString(id), err, nil)
		respondError(w, err)
		return
	}
	p, err := s.st.GetPerson(id)
	if err != nil {
		respondError(w, err)
		return
	}
	s.audit(r, auditEvent{
		Action: "person.photo.upload", EntityType: "person", EntityID: idString(id),
		Summary:  fmt.Sprintf("admin uploaded photo for person #%d (%s)", id, p.Name),
		Metadata: map[string]any{"mime": mime, "bytes": len(data)},
	})
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) handleUploadTeamPhoto(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	data, mime, ok := s.readPhotoUpload(w, r)
	if !ok {
		s.audit(r, auditEvent{Action: "team.photo.upload", EntityType: "team", EntityID: idString(id), Summary: fmt.Sprintf("admin failed to upload photo for team #%d", id), Outcome: "failure"})
		return
	}
	if err := s.st.SetTeamPhoto(id, mime, data); err != nil {
		s.auditStoreFailure(r, "team.photo.upload", "team", idString(id), err, nil)
		respondError(w, err)
		return
	}
	t, err := s.st.GetTeam(id)
	if err != nil {
		respondError(w, err)
		return
	}
	s.audit(r, auditEvent{
		Action: "team.photo.upload", EntityType: "team", EntityID: idString(id),
		Summary:  fmt.Sprintf("admin uploaded photo for team #%d (%s)", id, t.Name),
		Metadata: map[string]any{"mime": mime, "bytes": len(data)},
	})
	writeJSON(w, http.StatusOK, t)
}

func (s *Server) handleDeletePersonPhoto(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.st.ClearPersonPhoto(id); err != nil {
		s.auditStoreFailure(r, "person.photo.delete", "person", idString(id), err, nil)
		respondError(w, err)
		return
	}
	s.audit(r, auditEvent{
		Action: "person.photo.delete", EntityType: "person", EntityID: idString(id),
		Summary: fmt.Sprintf("admin deleted photo for person #%d", id),
	})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleDeleteTeamPhoto(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.st.ClearTeamPhoto(id); err != nil {
		s.auditStoreFailure(r, "team.photo.delete", "team", idString(id), err, nil)
		respondError(w, err)
		return
	}
	s.audit(r, auditEvent{
		Action: "team.photo.delete", EntityType: "team", EntityID: idString(id),
		Summary: fmt.Sprintf("admin deleted photo for team #%d", id),
	})
	w.WriteHeader(http.StatusNoContent)
}

// ---------- umami analytics ----------

func (s *Server) handleGetUmami(w http.ResponseWriter, r *http.Request) {
	u, err := s.st.GetUmamiSettings(r.Context())
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, u)
}

func (s *Server) handleUpdateUmami(w http.ResponseWriter, r *http.Request) {
	var body store.UmamiSettings
	if !decodeJSON(w, r, &body) {
		return
	}
	u, err := s.st.UpdateUmamiSettings(r.Context(), body)
	if err != nil {
		s.auditStoreFailure(r, "umami.update", "settings", "umami", err, nil)
		respondError(w, err)
		return
	}
	s.audit(r, auditEvent{
		Action: "umami.update", EntityType: "settings", EntityID: "umami",
		Summary:  fmt.Sprintf("admin updated Umami analytics settings (enabled=%t)", u.Enabled),
		Metadata: map[string]any{"enabled": u.Enabled, "trackerUrl": u.TrackerURL, "websiteId": u.WebsiteID, "enableAdminTracking": u.EnableAdminTracking},
	})
	writeJSON(w, http.StatusOK, u)
}
