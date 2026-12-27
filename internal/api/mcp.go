package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"

	"taskmaster/internal/store"
)

const (
	mcpServerName       = "taskmaster"
	mcpServerVersion    = "1.0.0"
	mcpLegacyProtocol   = "2025-11-25"
	mcpMaxRequestBody   = 4 << 20
	mcpDefaultListLimit = 100
	mcpMaxListLimit     = 500
)

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

var rpcNullID = json.RawMessage("null")

// requireMCPToken guards the MCP endpoint. It accepts only
// "Authorization: Bearer <TASKMASTER_MCP_TOKEN>" and is disabled entirely when
// the environment token is empty. Session cookies are deliberately ignored.
func (s *Server) requireMCPToken(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := r.Header.Get("Authorization")
		const prefix = "Bearer "
		token := ""
		if strings.HasPrefix(header, prefix) {
			token = strings.TrimSpace(strings.TrimPrefix(header, prefix))
		}
		if s.mcpToken == "" || token == "" ||
			subtle.ConstantTimeCompare([]byte(token), []byte(s.mcpToken)) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			w.Header().Set("Cache-Control", "no-store")
			writeJSON(w, http.StatusUnauthorized, rpcResponse{
				JSONRPC: "2.0",
				ID:      rpcNullID,
				Error:   &rpcError{Code: -32001, Message: "unauthorized"},
			})
			return
		}
		next.ServeHTTP(w, r)
	})
}

// handleMCP serves the Model Context Protocol server over Streamable HTTP at
// POST /api/mcp. Only JSON-RPC 2.0 requests and notifications are
// accepted; batch requests are rejected.
func (s *Server) handleMCP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeJSON(w, http.StatusMethodNotAllowed, rpcResponse{
			JSONRPC: "2.0",
			ID:      rpcNullID,
			Error:   &rpcError{Code: -32600, Message: "method not allowed; use POST"},
		})
		return
	}
	defer r.Body.Close()

	body, err := io.ReadAll(io.LimitReader(r.Body, mcpMaxRequestBody+1))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, rpcResponse{
			JSONRPC: "2.0",
			ID:      rpcNullID,
			Error:   &rpcError{Code: -32700, Message: "failed to read request body"},
		})
		return
	}
	if len(body) > mcpMaxRequestBody {
		writeJSON(w, http.StatusRequestEntityTooLarge, rpcResponse{
			JSONRPC: "2.0",
			ID:      rpcNullID,
			Error:   &rpcError{Code: -32600, Message: "request body too large"},
		})
		return
	}

	trimmed := strings.TrimSpace(string(body))
	if strings.HasPrefix(trimmed, "[") {
		writeJSON(w, http.StatusBadRequest, rpcResponse{
			JSONRPC: "2.0",
			ID:      rpcNullID,
			Error:   &rpcError{Code: -32600, Message: "JSON-RPC batch requests are not supported"},
		})
		return
	}

	var req rpcRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, rpcResponse{
			JSONRPC: "2.0",
			ID:      rpcNullID,
			Error:   &rpcError{Code: -32700, Message: "parse error"},
		})
		return
	}
	if req.JSONRPC != "2.0" || req.Method == "" {
		id := req.ID
		if len(id) == 0 {
			id = rpcNullID
		}
		writeJSON(w, http.StatusBadRequest, rpcResponse{
			JSONRPC: "2.0",
			ID:      id,
			Error:   &rpcError{Code: -32600, Message: "invalid JSON-RPC request"},
		})
		return
	}

	// JSON-RPC notifications have no id and expect no response body.
	if len(req.ID) == 0 {
		w.WriteHeader(http.StatusAccepted)
		return
	}

	w.Header().Set("MCP-Protocol-Version", mcpNegotiateProtocol(req))
	w.Header().Set("Cache-Control", "no-store")

	auditTool, auditArgs := mcpWriteToolCall(req)
	result, rpcErr := s.mcpDispatch(r.Context(), req)
	if auditTool != "" {
		success := rpcErr == nil
		if m, ok := result.(map[string]any); ok {
			if isErr, _ := m["isError"].(bool); isErr {
				success = false
			}
		}
		s.recordMCPAudit(r, auditTool, auditArgs, success)
	}
	if rpcErr != nil {
		writeJSON(w, http.StatusOK, rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: rpcErr})
		return
	}
	writeJSON(w, http.StatusOK, rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: result})
}

// mcpWriteToolCall reports the write tool and safe parsed arguments for a
// JSON-RPC tools/call request, or empty when the call is read-only.
func mcpWriteToolCall(req rpcRequest) (string, map[string]any) {
	if req.Method != "tools/call" {
		return "", nil
	}
	var params struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(req.Params, &params); err != nil {
		return "", nil
	}
	if !mcpWriteToolExists(params.Name) {
		return "", nil
	}
	args := map[string]any{}
	if len(params.Arguments) > 0 {
		_ = json.Unmarshal(params.Arguments, &args)
	}
	return params.Name, args
}

func mcpAuditAction(tool string) (action, entityType string) {
	switch tool {
	case "create_person":
		return "person.create", "person"
	case "update_person":
		return "person.update", "person"
	case "delete_person":
		return "person.delete", "person"
	case "create_team":
		return "team.create", "team"
	case "update_team":
		return "team.update", "team"
	case "delete_team":
		return "team.delete", "team"
	case "create_episode":
		return "episode.create", "episode"
	case "update_episode":
		return "episode.update", "episode"
	case "delete_episode":
		return "episode.delete", "episode"
	case "create_task":
		return "task.create", "task"
	case "delete_task":
		return "task.delete", "task"
	case "create_scores":
		return "score.create", "score"
	case "replace_episode_scores":
		return "score.replace_episode", "episode"
	case "replace_task_scores":
		return "score.replace_task", "task"
	case "delete_score":
		return "score.delete", "score"
	case "set_ranking_tiebreak":
		return "ranking.tiebreak.update", "settings"
	default:
		return "mcp." + tool, "mcp"
	}
}

func safeMCPAuditArgs(args map[string]any) map[string]any {
	out := map[string]any{}
	for _, key := range []string{
		"id", "name", "email", "title", "memberIds", "episodeId", "taskId",
		"personId", "teamId", "points", "entries", "tieBreak", "number", "playedOn",
	} {
		if v, ok := args[key]; ok {
			out[key] = v
		}
	}
	return out
}

func mcpEntityID(tool string, args map[string]any) string {
	var raw any
	switch tool {
	case "replace_episode_scores":
		raw = args["episodeId"]
	case "replace_task_scores":
		raw = args["taskId"]
	default:
		raw = args["id"]
		if raw == nil {
			raw = args["episodeId"]
		}
		if raw == nil {
			raw = args["taskId"]
		}
	}
	switch v := raw.(type) {
	case float64:
		return strconv.FormatInt(int64(v), 10)
	case string:
		return v
	}
	return ""
}

func (s *Server) recordMCPAudit(r *http.Request, tool string, args map[string]any, success bool) {
	action, entityType := mcpAuditAction(tool)
	entityID := mcpEntityID(tool, args)
	if entityType == "settings" {
		entityID = "ranking"
	}
	outcome := "success"
	summary := fmt.Sprintf("mcp-token performed %s via MCP", tool)
	if !success {
		outcome = "failure"
		summary = fmt.Sprintf("mcp-token failed %s via MCP", tool)
	}
	s.writeAudit(r, &auditEvent{
		Action: action, EntityType: entityType, EntityID: entityID,
		Summary: summary, Outcome: outcome,
		ActorType: "api_token", ActorID: "mcp", ActorUsername: "mcp-token", ActorRole: "api_token", AuthMethod: "api_token",
		Metadata: map[string]any{"tool": tool, "arguments": safeMCPAuditArgs(args)},
	}, "/api/mcp", http.StatusOK)
}

// mcpSupportedLegacyProtocols lists the pre-2026 MCP revisions the initialize
// handshake supports. Any other requested revision falls back to mcpLegacyProtocol.
var mcpSupportedLegacyProtocols = []string{
	"2024-11-05",
	"2025-03-26",
	"2025-06-18",
	"2025-11-25",
}

func mcpSupportedProtocol(version string) bool {
	for _, v := range mcpSupportedLegacyProtocols {
		if version == v {
			return true
		}
	}
	return false
}

func mcpNegotiateProtocol(req rpcRequest) string {
	if req.Method == "initialize" && len(req.Params) > 0 {
		var params struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		if json.Unmarshal(req.Params, &params) == nil && mcpSupportedProtocol(params.ProtocolVersion) {
			return params.ProtocolVersion
		}
	}
	return mcpLegacyProtocol
}

func (s *Server) mcpDispatch(ctx context.Context, req rpcRequest) (any, *rpcError) {
	switch req.Method {
	case "initialize":
		version := mcpLegacyProtocol
		var params struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		if len(req.Params) > 0 && json.Unmarshal(req.Params, &params) == nil && mcpSupportedProtocol(params.ProtocolVersion) {
			version = params.ProtocolVersion
		}
		return map[string]any{
			"protocolVersion": version,
			"capabilities": map[string]any{
				"tools": map[string]any{"listChanged": false},
			},
			"serverInfo": map[string]any{
				"name":    mcpServerName,
				"version": mcpServerVersion,
			},
			"instructions": "Read and write access to the Taskmaster Points scoreboard: people, teams, episodes, tasks, scores, individual and team leaderboards and the cumulative per-episode series. Use get_state for the full public state, get_rankings for leaderboards, and list_episodes, list_tasks, list_people or list_teams to browse. Write tools mutate the same store as the admin UI with its normal validation and cascades (people, teams, episodes, task creation, scores, ranking tie-break); login, passwords, backups, undo, import/export, analytics and photo uploads are intentionally unavailable.",
		}, nil

	case "ping":
		return map[string]any{}, nil

	case "tools/list":
		return map[string]any{"tools": mcpToolDefinitions()}, nil

	case "tools/call":
		var params struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil || params.Name == "" {
			return nil, &rpcError{Code: -32602, Message: "tools/call requires a tool name"}
		}
		if !mcpToolExists(params.Name) {
			return nil, &rpcError{Code: -32602, Message: fmt.Sprintf("unknown tool: %s", params.Name)}
		}
		result, err := s.mcpCallTool(ctx, params.Name, params.Arguments)
		if err != nil {
			return mcpToolErrorResult(err.Error()), nil
		}
		return mcpToolResult(result), nil

	case "notifications/initialized", "notifications/cancelled":
		return map[string]any{}, nil

	default:
		if strings.HasPrefix(req.Method, "notifications/") {
			return map[string]any{}, nil
		}
		return nil, &rpcError{Code: -32601, Message: fmt.Sprintf("method not found: %s", req.Method)}
	}
}

func mcpToolErrorResult(message string) map[string]any {
	return map[string]any{
		"content": []map[string]any{{"type": "text", "text": message}},
		"isError": true,
	}
}

func mcpToolResult(v any) map[string]any {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return mcpToolErrorResult("failed to encode tool result")
	}
	return map[string]any{
		"content":           []map[string]any{{"type": "text", "text": string(b)}},
		"structuredContent": v,
	}
}

func mcpInputSchema(props map[string]any) map[string]any {
	if props == nil {
		props = map[string]any{}
	}
	return map[string]any{
		"type":                 "object",
		"properties":           props,
		"additionalProperties": false,
	}
}

func mcpLimitSchema() map[string]any {
	return map[string]any{
		"type":        "integer",
		"minimum":     1,
		"maximum":     mcpMaxListLimit,
		"description": "Maximum number of items to return (default 100, max 500).",
	}
}

func mcpToolDefinitions() []map[string]any {
	defs := []map[string]any{
		{
			"name":        "get_state",
			"description": "Get the complete public Taskmaster Points state: people, teams, episodes with tasks, scores, individual and team leaderboards, and the cumulative series and distributions. Same payload as GET /api/state.",
			"inputSchema": mcpInputSchema(nil),
		},
		{
			"name":        "get_rankings",
			"description": "Get the computed individual and team leaderboards plus the cumulative per-episode individual series. Team scores count for each team member on the individual board and for the team total.",
			"inputSchema": mcpInputSchema(nil),
		},
		{
			"name":        "list_episodes",
			"description": "List episodes with their tasks, ordered as the store returns them. Optionally filter by episode number and cap the number of items.",
			"inputSchema": mcpInputSchema(map[string]any{
				"number": map[string]any{"type": "integer", "minimum": 1, "description": "Only return the episode with this number."},
				"limit":  mcpLimitSchema(),
			}),
		},
		{
			"name":        "list_tasks",
			"description": "List tasks across episodes with their episode id, number and name. Optionally filter by episode id, episode number or a case-insensitive title search.",
			"inputSchema": mcpInputSchema(map[string]any{
				"episode_id":     map[string]any{"type": "integer", "minimum": 1, "description": "Only return tasks from this episode id."},
				"episode_number": map[string]any{"type": "integer", "minimum": 1, "description": "Only return tasks from the episode with this number."},
				"search":         map[string]any{"type": "string", "description": "Case-insensitive substring filter on the task title."},
				"limit":          mcpLimitSchema(),
			}),
		},
		{
			"name":        "list_people",
			"description": "List people (individual competitors) ordered by id. Optionally filter by a case-insensitive name search and cap the number of items.",
			"inputSchema": mcpInputSchema(map[string]any{
				"search": map[string]any{"type": "string", "description": "Case-insensitive substring filter on the person's name."},
				"limit":  mcpLimitSchema(),
			}),
		},
		{
			"name":        "list_teams",
			"description": "List teams with their member person ids ordered by id. Optionally filter by a case-insensitive name search and cap the number of items.",
			"inputSchema": mcpInputSchema(map[string]any{
				"search": map[string]any{"type": "string", "description": "Case-insensitive substring filter on the team name."},
				"limit":  mcpLimitSchema(),
			}),
		},
	}
	return append(defs, mcpWriteToolDefinitions()...)
}

func mcpToolExists(name string) bool {
	for _, t := range mcpToolDefinitions() {
		if t["name"] == name {
			return true
		}
	}
	return false
}

func decodeMCPArgs(raw json.RawMessage, dst any) error {
	if len(raw) == 0 || strings.TrimSpace(string(raw)) == "null" {
		return nil
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return fmt.Errorf("invalid tool arguments: %v", err)
	}
	return nil
}

func clampMCPLimit(limit int) int {
	if limit <= 0 {
		return mcpDefaultListLimit
	}
	if limit > mcpMaxListLimit {
		return mcpMaxListLimit
	}
	return limit
}

func (s *Server) mcpCallTool(ctx context.Context, name string, rawArgs json.RawMessage) (any, error) {
	switch name {
	case "get_state":
		return s.toolGetState(ctx, rawArgs)
	case "get_rankings":
		return s.toolGetRankings(ctx, rawArgs)
	case "list_episodes":
		return s.toolListEpisodes(ctx, rawArgs)
	case "list_tasks":
		return s.toolListTasks(ctx, rawArgs)
	case "list_people":
		return s.toolListPeople(ctx, rawArgs)
	case "list_teams":
		return s.toolListTeams(ctx, rawArgs)
	case "create_person":
		return s.toolCreatePerson(ctx, rawArgs)
	case "update_person":
		return s.toolUpdatePerson(ctx, rawArgs)
	case "delete_person":
		return s.toolDeletePerson(ctx, rawArgs)
	case "create_team":
		return s.toolCreateTeam(ctx, rawArgs)
	case "update_team":
		return s.toolUpdateTeam(ctx, rawArgs)
	case "delete_team":
		return s.toolDeleteTeam(ctx, rawArgs)
	case "create_episode":
		return s.toolCreateEpisode(ctx, rawArgs)
	case "update_episode":
		return s.toolUpdateEpisode(ctx, rawArgs)
	case "delete_episode":
		return s.toolDeleteEpisode(ctx, rawArgs)
	case "create_task":
		return s.toolCreateTask(ctx, rawArgs)
	case "delete_task":
		return s.toolDeleteTask(ctx, rawArgs)
	case "create_scores":
		return s.toolCreateScores(ctx, rawArgs)
	case "replace_episode_scores":
		return s.toolReplaceEpisodeScores(ctx, rawArgs)
	case "replace_task_scores":
		return s.toolReplaceTaskScores(ctx, rawArgs)
	case "delete_score":
		return s.toolDeleteScore(ctx, rawArgs)
	case "set_ranking_tiebreak":
		return s.toolSetRankingTiebreak(ctx, rawArgs)
	default:
		return nil, fmt.Errorf("unknown tool: %s", name)
	}
}

func (s *Server) toolGetState(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct{}
	if err := decodeMCPArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	st, err := s.st.State(ctx)
	if err != nil {
		log.Printf("mcp: get_state: %v", err)
		return nil, fmt.Errorf("failed to load state")
	}
	return st, nil
}

func (s *Server) toolGetRankings(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct{}
	if err := decodeMCPArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	st, err := s.st.State(ctx)
	if err != nil {
		log.Printf("mcp: get_rankings: %v", err)
		return nil, fmt.Errorf("failed to load rankings")
	}
	return map[string]any{
		"leaderboard": st.Leaderboard,
		"series":      st.Series,
	}, nil
}

func (s *Server) toolListEpisodes(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		Number *int64 `json:"number"`
		Limit  int    `json:"limit"`
	}
	if err := decodeMCPArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	if args.Number != nil && *args.Number < 1 {
		return nil, fmt.Errorf("number must be at least 1")
	}
	episodes, err := s.st.ListEpisodes(ctx)
	if err != nil {
		log.Printf("mcp: list_episodes: %v", err)
		return nil, fmt.Errorf("failed to query episodes")
	}
	out := make([]store.Episode, 0, len(episodes))
	for _, ep := range episodes {
		if args.Number != nil && ep.Number != *args.Number {
			continue
		}
		out = append(out, ep)
	}
	total := len(out)
	limit := clampMCPLimit(args.Limit)
	if len(out) > limit {
		out = out[:limit]
	}
	return map[string]any{
		"episodes":      out,
		"count":         len(out),
		"total_matched": total,
	}, nil
}

type mcpTask struct {
	ID            int64  `json:"id"`
	EpisodeID     int64  `json:"episodeId"`
	EpisodeNumber int64  `json:"episodeNumber"`
	EpisodeName   string `json:"episodeName"`
	Title         string `json:"title"`
}

func (s *Server) toolListTasks(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		EpisodeID     int64  `json:"episode_id"`
		EpisodeNumber int64  `json:"episode_number"`
		Search        string `json:"search"`
		Limit         int    `json:"limit"`
	}
	if err := decodeMCPArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	if args.EpisodeID < 0 || args.EpisodeNumber < 0 {
		return nil, fmt.Errorf("episode_id and episode_number must be positive")
	}
	episodes, err := s.st.ListEpisodes(ctx)
	if err != nil {
		log.Printf("mcp: list_tasks: %v", err)
		return nil, fmt.Errorf("failed to query tasks")
	}
	search := strings.ToLower(strings.TrimSpace(args.Search))
	out := make([]mcpTask, 0)
	for _, ep := range episodes {
		if args.EpisodeID > 0 && ep.ID != args.EpisodeID {
			continue
		}
		if args.EpisodeNumber > 0 && ep.Number != args.EpisodeNumber {
			continue
		}
		for _, tk := range ep.Tasks {
			if search != "" && !strings.Contains(strings.ToLower(tk.Title), search) {
				continue
			}
			out = append(out, mcpTask{
				ID:            tk.ID,
				EpisodeID:     tk.EpisodeID,
				EpisodeNumber: ep.Number,
				EpisodeName:   ep.Name,
				Title:         tk.Title,
			})
		}
	}
	total := len(out)
	limit := clampMCPLimit(args.Limit)
	if len(out) > limit {
		out = out[:limit]
	}
	return map[string]any{
		"tasks":         out,
		"count":         len(out),
		"total_matched": total,
	}, nil
}

func (s *Server) toolListPeople(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		Search string `json:"search"`
		Limit  int    `json:"limit"`
	}
	if err := decodeMCPArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	people, err := s.st.ListPeople(ctx)
	if err != nil {
		log.Printf("mcp: list_people: %v", err)
		return nil, fmt.Errorf("failed to query people")
	}
	search := strings.ToLower(strings.TrimSpace(args.Search))
	out := make([]store.Person, 0, len(people))
	for _, p := range people {
		if search != "" && !strings.Contains(strings.ToLower(p.Name), search) {
			continue
		}
		out = append(out, p)
	}
	total := len(out)
	limit := clampMCPLimit(args.Limit)
	if len(out) > limit {
		out = out[:limit]
	}
	return map[string]any{
		"people":        out,
		"count":         len(out),
		"total_matched": total,
	}, nil
}

func (s *Server) toolListTeams(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		Search string `json:"search"`
		Limit  int    `json:"limit"`
	}
	if err := decodeMCPArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	teams, err := s.st.ListTeams(ctx)
	if err != nil {
		log.Printf("mcp: list_teams: %v", err)
		return nil, fmt.Errorf("failed to query teams")
	}
	search := strings.ToLower(strings.TrimSpace(args.Search))
	out := make([]store.Team, 0, len(teams))
	for _, t := range teams {
		if search != "" && !strings.Contains(strings.ToLower(t.Name), search) {
			continue
		}
		out = append(out, t)
	}
	total := len(out)
	limit := clampMCPLimit(args.Limit)
	if len(out) > limit {
		out = out[:limit]
	}
	return map[string]any{
		"teams":         out,
		"count":         len(out),
		"total_matched": total,
	}, nil
}
