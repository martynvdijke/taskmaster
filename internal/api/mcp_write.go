package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"strings"

	"taskmaster/internal/store"
)

// ---------- strict argument decoding ----------

// decodeMCPWriteArgs decodes write-tool arguments strictly: unknown properties
// are rejected and trailing JSON is refused. Missing/null arguments decode to
// the zero value so the individual tool validation produces a clear message.
func decodeMCPWriteArgs(raw json.RawMessage, dst any) error {
	if len(raw) == 0 || strings.TrimSpace(string(raw)) == "null" {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("invalid tool arguments: %v", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return fmt.Errorf("invalid tool arguments: unexpected trailing data")
	}
	return nil
}

// mcpMutateError converts a store error into a safe tool error without
// leaking database internals.
func mcpMutateError(action string, err error) error {
	var ve *store.ValidationError
	if errors.As(err, &ve) {
		return fmt.Errorf("%s", ve.Msg)
	}
	var ce *store.ConflictError
	if errors.As(err, &ce) {
		return fmt.Errorf("%s", ce.Msg)
	}
	if errors.Is(err, store.ErrNotFound) {
		return fmt.Errorf("not found")
	}
	log.Printf("mcp: %s: %v", action, err)
	return fmt.Errorf("failed to %s", action)
}

func mcpRequireID(field string, id int64) error {
	if id < 1 {
		return fmt.Errorf("%s must be at least 1", field)
	}
	return nil
}

// ---------- shared argument/result shapes ----------

type mcpScoreEntry struct {
	EpisodeID int64  `json:"episodeId"`
	TaskID    *int64 `json:"taskId"`
	PersonID  *int64 `json:"personId"`
	TeamID    *int64 `json:"teamId"`
	Points    int64  `json:"points"`
}

func (e mcpScoreEntry) input() store.ScoreInput {
	return store.ScoreInput{
		EpisodeID: e.EpisodeID,
		TaskID:    e.TaskID,
		PersonID:  e.PersonID,
		TeamID:    e.TeamID,
		Points:    e.Points,
	}
}

func mcpScoreInputs(entries []mcpScoreEntry) []store.ScoreInput {
	out := make([]store.ScoreInput, len(entries))
	for i, e := range entries {
		out[i] = e.input()
	}
	return out
}

func mcpDeletedResult(id int64) map[string]any {
	return map[string]any{"deleted": true, "id": id}
}

// ---------- tool definitions ----------

func mcpInputSchemaRequired(props map[string]any, required []string) map[string]any {
	schema := mcpInputSchema(props)
	if len(required) > 0 {
		schema["required"] = required
	}
	return schema
}

func mcpNullableIntSchema(description string) map[string]any {
	return map[string]any{
		"type":        []string{"integer", "null"},
		"description": description,
	}
}

func mcpScoreEntrySchema(requireEpisode bool) map[string]any {
	props := map[string]any{
		"episodeId": map[string]any{"type": "integer", "minimum": 1, "description": "Episode id. Required for create_scores; optional for replacement tools where the outer id is used when omitted or 0."},
		"taskId":    mcpNullableIntSchema("Optional task id. Omit or null for an episode-level score."),
		"personId":  mcpNullableIntSchema("Person id. Exactly one of personId or teamId is required."),
		"teamId":    mcpNullableIntSchema("Team id. Exactly one of personId or teamId is required."),
		"points":    map[string]any{"type": "integer", "description": "Points awarded (may be negative or zero)."},
	}
	required := []string{"points"}
	if requireEpisode {
		required = []string{"episodeId", "points"}
	}
	return map[string]any{
		"type":                 "object",
		"properties":           props,
		"required":             required,
		"additionalProperties": false,
	}
}

func mcpWriteToolDefinitions() []map[string]any {
	return []map[string]any{
		// People
		{
			"name":        "create_person",
			"description": "Create a person (competitor). Name is trimmed and must be 1-100 characters; duplicate names are rejected. Email is optional. Returns the created person.",
			"inputSchema": mcpInputSchemaRequired(map[string]any{
				"name":  map[string]any{"type": "string", "description": "Display name (1-100 characters after trimming)."},
				"email": map[string]any{"type": "string", "description": "Optional email address; empty string means no email."},
			}, []string{"name"}),
		},
		{
			"name":        "update_person",
			"description": "Rename a person and replace their email, matching the REST update semantics (pass an empty email to clear it). Returns the updated person.",
			"inputSchema": mcpInputSchemaRequired(map[string]any{
				"id":    map[string]any{"type": "integer", "minimum": 1, "description": "Person id."},
				"name":  map[string]any{"type": "string", "description": "New display name (1-100 characters after trimming)."},
				"email": map[string]any{"type": "string", "description": "Email address to store; empty string clears it."},
			}, []string{"id", "name"}),
		},
		{
			"name":        "delete_person",
			"description": "Delete a person. Cascades team memberships and that person's scores. Returns the deleted id.",
			"inputSchema": mcpInputSchemaRequired(map[string]any{
				"id": map[string]any{"type": "integer", "minimum": 1, "description": "Person id."},
			}, []string{"id"}),
		},
		// Teams
		{
			"name":        "create_team",
			"description": "Create a team with optional member person ids. Members are deduplicated and sorted; every person id must exist. Returns the created team.",
			"inputSchema": mcpInputSchemaRequired(map[string]any{
				"name":      map[string]any{"type": "string", "description": "Team name (1-100 characters after trimming)."},
				"memberIds": map[string]any{"type": "array", "items": map[string]any{"type": "integer", "minimum": 1}, "description": "Optional person ids that belong to the team."},
			}, []string{"name"}),
		},
		{
			"name":        "update_team",
			"description": "Rename a team and/or replace its member list. Omit name or memberIds to leave that field unchanged; pass memberIds as [] to remove all members. Returns the updated team.",
			"inputSchema": mcpInputSchemaRequired(map[string]any{
				"id":        map[string]any{"type": "integer", "minimum": 1, "description": "Team id."},
				"name":      map[string]any{"type": "string", "description": "New team name (1-100 characters after trimming)."},
				"memberIds": map[string]any{"type": "array", "items": map[string]any{"type": "integer", "minimum": 1}, "description": "Replacement member person ids; [] clears all members."},
			}, []string{"id"}),
		},
		{
			"name":        "delete_team",
			"description": "Delete a team. Cascades memberships and team scores. Returns the deleted id.",
			"inputSchema": mcpInputSchemaRequired(map[string]any{
				"id": map[string]any{"type": "integer", "minimum": 1, "description": "Team id."},
			}, []string{"id"}),
		},
		// Episodes
		{
			"name":        "create_episode",
			"description": "Create an episode. Omit number to auto-assign max(number)+1. playedOn is a YYYY-MM-DD date; omit, null or empty means not played yet. Returns the created episode.",
			"inputSchema": mcpInputSchemaRequired(map[string]any{
				"number":   map[string]any{"type": "integer", "description": "Optional episode number; auto-assigned when omitted."},
				"name":     map[string]any{"type": "string", "description": "Episode name (1-200 characters after trimming)."},
				"playedOn": map[string]any{"type": []string{"string", "null"}, "description": "Optional played date as YYYY-MM-DD; null/empty means unplayed."},
			}, []string{"name"}),
		},
		{
			"name":        "update_episode",
			"description": "Update an episode. Omit number or name to leave them unchanged. playedOn is tri-state: omit to keep the stored date, null or empty string to clear it, or pass YYYY-MM-DD to set it. Returns the updated episode with its tasks.",
			"inputSchema": mcpInputSchemaRequired(map[string]any{
				"id":       map[string]any{"type": "integer", "minimum": 1, "description": "Episode id."},
				"number":   map[string]any{"type": "integer", "description": "New episode number."},
				"name":     map[string]any{"type": "string", "description": "New episode name (1-200 characters after trimming)."},
				"playedOn": map[string]any{"type": []string{"string", "null"}, "description": "Tri-state date: omit to keep, null/empty to clear, or YYYY-MM-DD to set."},
			}, []string{"id"}),
		},
		{
			"name":        "delete_episode",
			"description": "Delete an episode. Cascades its tasks and all associated scores. Returns the deleted id.",
			"inputSchema": mcpInputSchemaRequired(map[string]any{
				"id": map[string]any{"type": "integer", "minimum": 1, "description": "Episode id."},
			}, []string{"id"}),
		},
		// Tasks
		{
			"name":        "create_task",
			"description": "Create a task in an existing episode. Title is trimmed and must be 1-200 characters. Returns the created task.",
			"inputSchema": mcpInputSchemaRequired(map[string]any{
				"episodeId": map[string]any{"type": "integer", "minimum": 1, "description": "Episode id the task belongs to."},
				"title":     map[string]any{"type": "string", "description": "Task title (1-200 characters after trimming)."},
			}, []string{"episodeId", "title"}),
		},
		{
			"name":        "delete_task",
			"description": "Delete a task. Cascades scores recorded for that task. Returns the deleted id.",
			"inputSchema": mcpInputSchemaRequired(map[string]any{
				"id": map[string]any{"type": "integer", "minimum": 1, "description": "Task id."},
			}, []string{"id"}),
		},
		// Scores
		{
			"name":        "create_scores",
			"description": "Append one or more scores atomically. Every entry names an episode and exactly one of personId/teamId, plus optional taskId belonging to that episode. Exact duplicate entries in one batch are rejected. Returns the number created. Journaled for undo.",
			"inputSchema": mcpInputSchemaRequired(map[string]any{
				"entries": map[string]any{
					"type":        "array",
					"items":       mcpScoreEntrySchema(true),
					"description": "Score entries to append.",
				},
			}, []string{"entries"}),
		},
		{
			"name":        "replace_episode_scores",
			"description": "Replace score scopes for one episode that are present in entries. Only the task scopes used by the payload (or the episode-level scope for entries without taskId) are replaced; scores for other tasks are preserved. An empty entries array removes every score for the episode. Each entry's episodeId may be omitted/0 (filled with episodeId) but must match if provided. Duplicate task/subject scopes are rejected. Journaled for undo.",
			"inputSchema": mcpInputSchemaRequired(map[string]any{
				"episodeId": map[string]any{"type": "integer", "minimum": 1, "description": "Episode id whose score scopes are replaced."},
				"entries": map[string]any{
					"type":        "array",
					"items":       mcpScoreEntrySchema(false),
					"description": "Replacement score entries; empty array clears all scores for the episode.",
				},
			}, []string{"episodeId", "entries"}),
		},
		{
			"name":        "replace_task_scores",
			"description": "Replace every score for one task, leaving episode-level scores and scores for other tasks untouched. Episode id and task id on entries are ignored in favour of the task's episode and taskId. An empty entries array removes all scores for the task. Duplicate task/subject scopes are rejected. Journaled for undo.",
			"inputSchema": mcpInputSchemaRequired(map[string]any{
				"taskId": map[string]any{"type": "integer", "minimum": 1, "description": "Task id whose scores are replaced."},
				"entries": map[string]any{
					"type":        "array",
					"items":       mcpScoreEntrySchema(false),
					"description": "Replacement score entries; empty array clears all scores for the task.",
				},
			}, []string{"taskId", "entries"}),
		},
		{
			"name":        "delete_score",
			"description": "Delete one score by id. Journaled for undo. Returns the deleted id.",
			"inputSchema": mcpInputSchemaRequired(map[string]any{
				"id": map[string]any{"type": "integer", "minimum": 1, "description": "Score id."},
			}, []string{"id"}),
		},
		// Ranking settings
		{
			"name":        "set_ranking_tiebreak",
			"description": "Set how leaderboard ties are broken: \"wins\" (more episode firsts) or \"name\" (alphabetical). Returns the stored ranking settings.",
			"inputSchema": mcpInputSchemaRequired(map[string]any{
				"tieBreak": map[string]any{"type": "string", "enum": []string{"wins", "name"}, "description": "Tie-break mode."},
			}, []string{"tieBreak"}),
		},
	}
}

// mcpWriteToolExists reports whether name is one of the write tools.
func mcpWriteToolExists(name string) bool {
	for _, t := range mcpWriteToolDefinitions() {
		if t["name"] == name {
			return true
		}
	}
	return false
}

// ---------- tool implementations ----------

func (s *Server) toolCreatePerson(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		Name  string `json:"name"`
		Email string `json:"email"`
	}
	if err := decodeMCPWriteArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	p, err := s.st.CreatePerson(ctx, args.Name, args.Email)
	if err != nil {
		return nil, mcpMutateError("create person", err)
	}
	return p, nil
}

func (s *Server) toolUpdatePerson(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		ID    int64  `json:"id"`
		Name  string `json:"name"`
		Email string `json:"email"`
	}
	if err := decodeMCPWriteArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	if err := mcpRequireID("id", args.ID); err != nil {
		return nil, err
	}
	p, err := s.st.UpdatePerson(ctx, args.ID, args.Name, args.Email)
	if err != nil {
		return nil, mcpMutateError("update person", err)
	}
	return p, nil
}

func (s *Server) toolDeletePerson(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		ID int64 `json:"id"`
	}
	if err := decodeMCPWriteArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	if err := mcpRequireID("id", args.ID); err != nil {
		return nil, err
	}
	if err := s.st.DeletePerson(ctx, args.ID); err != nil {
		return nil, mcpMutateError("delete person", err)
	}
	return mcpDeletedResult(args.ID), nil
}

func (s *Server) toolCreateTeam(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		Name      string  `json:"name"`
		MemberIDs []int64 `json:"memberIds"`
	}
	if err := decodeMCPWriteArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	t, err := s.st.CreateTeam(ctx, args.Name, args.MemberIDs)
	if err != nil {
		return nil, mcpMutateError("create team", err)
	}
	return t, nil
}

func (s *Server) toolUpdateTeam(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		ID        int64    `json:"id"`
		Name      *string  `json:"name"`
		MemberIDs *[]int64 `json:"memberIds"`
	}
	if err := decodeMCPWriteArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	if err := mcpRequireID("id", args.ID); err != nil {
		return nil, err
	}
	t, err := s.st.UpdateTeam(ctx, args.ID, args.Name, args.MemberIDs)
	if err != nil {
		return nil, mcpMutateError("update team", err)
	}
	return t, nil
}

func (s *Server) toolDeleteTeam(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		ID int64 `json:"id"`
	}
	if err := decodeMCPWriteArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	if err := mcpRequireID("id", args.ID); err != nil {
		return nil, err
	}
	if err := s.st.DeleteTeam(ctx, args.ID); err != nil {
		return nil, mcpMutateError("delete team", err)
	}
	return mcpDeletedResult(args.ID), nil
}

func (s *Server) toolCreateEpisode(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		Number   *int64  `json:"number"`
		Name     string  `json:"name"`
		PlayedOn *string `json:"playedOn"`
	}
	if err := decodeMCPWriteArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	ep, err := s.st.CreateEpisode(ctx, args.Number, args.Name, args.PlayedOn)
	if err != nil {
		return nil, mcpMutateError("create episode", err)
	}
	return ep, nil
}

func (s *Server) toolUpdateEpisode(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		ID       int64                `json:"id"`
		Number   *int64               `json:"number"`
		Name     *string              `json:"name"`
		PlayedOn store.NullableString `json:"playedOn"`
	}
	if err := decodeMCPWriteArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	if err := mcpRequireID("id", args.ID); err != nil {
		return nil, err
	}
	ep, err := s.st.UpdateEpisode(ctx, args.ID, args.Number, args.Name, &args.PlayedOn)
	if err != nil {
		return nil, mcpMutateError("update episode", err)
	}
	return ep, nil
}

func (s *Server) toolDeleteEpisode(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		ID int64 `json:"id"`
	}
	if err := decodeMCPWriteArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	if err := mcpRequireID("id", args.ID); err != nil {
		return nil, err
	}
	if err := s.st.DeleteEpisode(ctx, args.ID); err != nil {
		return nil, mcpMutateError("delete episode", err)
	}
	return mcpDeletedResult(args.ID), nil
}

func (s *Server) toolCreateTask(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		EpisodeID int64  `json:"episodeId"`
		Title     string `json:"title"`
	}
	if err := decodeMCPWriteArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	if err := mcpRequireID("episodeId", args.EpisodeID); err != nil {
		return nil, err
	}
	t, err := s.st.CreateTask(ctx, args.EpisodeID, args.Title)
	if err != nil {
		return nil, mcpMutateError("create task", err)
	}
	return t, nil
}

func (s *Server) toolDeleteTask(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		ID int64 `json:"id"`
	}
	if err := decodeMCPWriteArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	if err := mcpRequireID("id", args.ID); err != nil {
		return nil, err
	}
	if err := s.st.DeleteTask(ctx, args.ID); err != nil {
		return nil, mcpMutateError("delete task", err)
	}
	return mcpDeletedResult(args.ID), nil
}

func (s *Server) toolCreateScores(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		Entries *[]mcpScoreEntry `json:"entries"`
	}
	if err := decodeMCPWriteArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	if args.Entries == nil {
		return nil, fmt.Errorf("entries is required")
	}
	n, err := s.st.CreateScores(ctx, mcpScoreInputs(*args.Entries))
	if err != nil {
		return nil, mcpMutateError("create scores", err)
	}
	return map[string]int{"created": n}, nil
}

func (s *Server) toolReplaceEpisodeScores(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		EpisodeID int64            `json:"episodeId"`
		Entries   *[]mcpScoreEntry `json:"entries"`
	}
	if err := decodeMCPWriteArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	if err := mcpRequireID("episodeId", args.EpisodeID); err != nil {
		return nil, err
	}
	if args.Entries == nil {
		return nil, fmt.Errorf("entries is required")
	}
	entries := *args.Entries
	for i := range entries {
		if entries[i].EpisodeID == 0 {
			entries[i].EpisodeID = args.EpisodeID
		} else if entries[i].EpisodeID != args.EpisodeID {
			return nil, fmt.Errorf("entry episodeId does not match episode")
		}
	}
	n, err := s.st.ReplaceEpisodeScores(ctx, args.EpisodeID, mcpScoreInputs(entries))
	if err != nil {
		return nil, mcpMutateError("replace episode scores", err)
	}
	return map[string]int{"created": n}, nil
}

func (s *Server) toolReplaceTaskScores(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		TaskID  int64            `json:"taskId"`
		Entries *[]mcpScoreEntry `json:"entries"`
	}
	if err := decodeMCPWriteArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	if err := mcpRequireID("taskId", args.TaskID); err != nil {
		return nil, err
	}
	if args.Entries == nil {
		return nil, fmt.Errorf("entries is required")
	}
	n, err := s.st.ReplaceTaskScores(ctx, args.TaskID, mcpScoreInputs(*args.Entries))
	if err != nil {
		return nil, mcpMutateError("replace task scores", err)
	}
	return map[string]int{"created": n}, nil
}

func (s *Server) toolDeleteScore(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		ID int64 `json:"id"`
	}
	if err := decodeMCPWriteArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	if err := mcpRequireID("id", args.ID); err != nil {
		return nil, err
	}
	if err := s.st.DeleteScore(ctx, args.ID); err != nil {
		return nil, mcpMutateError("delete score", err)
	}
	return mcpDeletedResult(args.ID), nil
}

func (s *Server) toolSetRankingTiebreak(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		TieBreak string `json:"tieBreak"`
	}
	if err := decodeMCPWriteArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	ranking, err := s.st.SetRankingTieBreak(ctx, args.TieBreak)
	if err != nil {
		return nil, mcpMutateError("set ranking tiebreak", err)
	}
	return ranking, nil
}
