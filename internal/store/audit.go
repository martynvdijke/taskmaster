package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// AuditEntry is one append-only account/operation audit record.
type AuditEntry struct {
	ID            int64           `json:"id"`
	CreatedAt     string          `json:"createdAt"`
	ActorType     string          `json:"actorType"`
	ActorID       string          `json:"actorId"`
	ActorUsername string          `json:"actorUsername"`
	ActorRole     string          `json:"actorRole"`
	AuthMethod    string          `json:"authMethod"`
	IP            string          `json:"ip"`
	UserAgent     string          `json:"userAgent"`
	Action        string          `json:"action"`
	EntityType    string          `json:"entityType"`
	EntityID      string          `json:"entityId"`
	Summary       string          `json:"summary"`
	Metadata      json.RawMessage `json:"metadata"`
	Outcome       string          `json:"outcome"`
	Status        string          `json:"status"`
	HTTPStatus    int             `json:"httpStatus"`
}

// AuditFilter selects audit records for ListAudit. Empty fields are ignored.
type AuditFilter struct {
	Actor      string
	Action     string
	EntityType string
	EntityID   string
	IP         string
	Status     string
	From       string
	To         string
	Limit      int
	Offset     int
}

const (
	auditMaxUserAgent = 512
	auditDefaultLimit = 50
	auditMaxLimit     = 500
)

// RecordAudit appends one audit record and returns its id.
func (s *Store) RecordAudit(ctx context.Context, e AuditEntry) (int64, error) {
	action := strings.TrimSpace(e.Action)
	if action == "" {
		return 0, invalid("action is required")
	}
	createdAt := strings.TrimSpace(e.CreatedAt)
	if createdAt == "" {
		createdAt = time.Now().UTC().Format(time.RFC3339)
	}
	metadata := strings.TrimSpace(string(e.Metadata))
	if metadata == "" {
		metadata = "{}"
	}
	if !json.Valid([]byte(metadata)) {
		return 0, invalid("metadata must be valid JSON")
	}
	outcome := normalizeOutcome(e.Outcome, e.Status)
	if outcome == "" {
		outcome = "success"
	}
	userAgent := truncateRunes(e.UserAgent, auditMaxUserAgent)
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO audit_log(
			created_at, actor_type, actor_id, actor_username, actor_role,
			auth_method, ip, user_agent, action, entity_type, entity_id,
			summary, metadata, outcome, http_status
		) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		createdAt, e.ActorType, e.ActorID, e.ActorUsername, e.ActorRole,
		e.AuthMethod, e.IP, userAgent, action, e.EntityType, e.EntityID,
		e.Summary, metadata, outcome, e.HTTPStatus)
	if err != nil {
		return 0, fmt.Errorf("record audit: %w", err)
	}
	return res.LastInsertId()
}

func normalizeOutcome(outcome, status string) string {
	for _, v := range []string{outcome, status} {
		v = strings.ToLower(strings.TrimSpace(v))
		if v == "success" || v == "failure" || v == "denied" {
			return v
		}
	}
	return ""
}

func truncateRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	if len([]rune(s)) <= max {
		return s
	}
	return string([]rune(s)[:max])
}

// ListAudit returns audit records newest first plus the total match count.
func (s *Store) ListAudit(ctx context.Context, f AuditFilter) ([]AuditEntry, int, error) {
	where := []string{"1=1"}
	args := []any{}
	add := func(clause string, v any) {
		where = append(where, clause)
		args = append(args, v)
	}
	if v := strings.TrimSpace(f.Actor); v != "" {
		like := "%" + strings.ToLower(v) + "%"
		where = append(where, "(lower(actor_username) LIKE ? OR lower(actor_id) LIKE ? OR lower(actor_role) LIKE ?)")
		args = append(args, like, like, like)
	}
	if v := strings.TrimSpace(f.Action); v != "" {
		if strings.HasSuffix(v, "*") {
			add("action LIKE ?", strings.TrimSuffix(v, "*")+"%")
		} else {
			add("action = ?", v)
		}
	}
	if v := strings.TrimSpace(f.EntityType); v != "" {
		add("entity_type = ?", v)
	}
	if v := strings.TrimSpace(f.EntityID); v != "" {
		add("entity_id = ?", v)
	}
	if v := strings.TrimSpace(f.IP); v != "" {
		add("ip = ?", v)
	}
	if v := strings.ToLower(strings.TrimSpace(f.Status)); v != "" {
		switch v {
		case "all":
			// no filter
		case "error", "failed":
			where = append(where, "outcome <> 'success'")
		default:
			add("outcome = ?", v)
		}
	}
	if v := strings.TrimSpace(f.From); v != "" {
		if t, err := parseAuditDate(v, false); err == nil {
			add("created_at >= ?", t)
		}
	}
	if v := strings.TrimSpace(f.To); v != "" {
		if t, err := parseAuditDate(v, true); err == nil {
			add("created_at <= ?", t)
		}
	}
	clause := strings.Join(where, " AND ")

	var total int
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM audit_log WHERE "+clause, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count audit: %w", err)
	}

	limit := f.Limit
	if limit <= 0 {
		limit = auditDefaultLimit
	}
	if limit > auditMaxLimit {
		limit = auditMaxLimit
	}
	offset := f.Offset
	if offset < 0 {
		offset = 0
	}
	queryArgs := append(append([]any{}, args...), limit, offset)
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, created_at, actor_type, actor_id, actor_username, actor_role,
		       auth_method, ip, user_agent, action, entity_type, entity_id,
		       summary, metadata, outcome, http_status
		FROM audit_log WHERE `+clause+`
		ORDER BY id DESC LIMIT ? OFFSET ?`, queryArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("list audit: %w", err)
	}
	defer rows.Close()

	entries := []AuditEntry{}
	for rows.Next() {
		var (
			e       AuditEntry
			meta    sql.NullString
			summary sql.NullString
		)
		if err := rows.Scan(
			&e.ID, &e.CreatedAt, &e.ActorType, &e.ActorID, &e.ActorUsername, &e.ActorRole,
			&e.AuthMethod, &e.IP, &e.UserAgent, &e.Action, &e.EntityType, &e.EntityID,
			&summary, &meta, &e.Outcome, &e.HTTPStatus,
		); err != nil {
			return nil, 0, fmt.Errorf("scan audit: %w", err)
		}
		e.Summary = summary.String
		e.Status = e.Outcome
		if meta.Valid && json.Valid([]byte(meta.String)) && meta.String != "" {
			e.Metadata = json.RawMessage(meta.String)
		} else {
			e.Metadata = json.RawMessage("{}")
		}
		entries = append(entries, e)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("list audit: %w", err)
	}
	return entries, total, nil
}

// parseAuditDate parses an ISO date or RFC3339 timestamp into the canonical
// UTC second-precision form used by created_at. A plain date as the upper bound
// expands to the last second of that day.
func parseAuditDate(raw string, upper bool) (string, error) {
	raw = strings.TrimSpace(raw)
	if len(raw) == 10 {
		t, err := time.Parse("2006-01-02", raw)
		if err != nil {
			return "", err
		}
		if upper {
			t = t.Add(24*time.Hour - time.Second)
		}
		return t.UTC().Format(time.RFC3339), nil
	}
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t.UTC().Format(time.RFC3339), nil
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t.UTC().Format(time.RFC3339), nil
	}
	return "", fmt.Errorf("invalid date")
}
