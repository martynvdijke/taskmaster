package store

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAuditSchemaMigrationIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.db")
	s, err := Open(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	ctx := context.Background()
	if _, err := s.RecordAudit(ctx, AuditEntry{Action: "person.create", ActorType: "admin", ActorID: "admin", ActorUsername: "admin"}); err != nil {
		t.Fatalf("record: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	// Reopening an existing database must not fail or lose audit rows.
	s, err = Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer s.Close()
	entries, total, err := s.ListAudit(ctx, AuditFilter{})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if total != 1 || len(entries) != 1 || entries[0].Action != "person.create" {
		t.Fatalf("entries after reopen = %+v total=%d", entries, total)
	}

	// Simulate a pre-audit database: dropping the table and reopening must
	// recreate it with all indexes.
	if _, err := s.db.ExecContext(ctx, `DROP TABLE audit_log`); err != nil {
		t.Fatalf("drop audit_log: %v", err)
	}
	s.Close()
	s, err = Open(path)
	if err != nil {
		t.Fatalf("open after drop: %v", err)
	}
	defer s.Close()
	if _, err := s.RecordAudit(ctx, AuditEntry{Action: "team.create"}); err != nil {
		t.Fatalf("record after migration: %v", err)
	}
	rows, err := s.db.QueryContext(ctx, `PRAGMA index_list(audit_log)`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	indexes := map[string]bool{}
	for rows.Next() {
		var (
			seq     int
			name    string
			unique  int
			origin  string
			partial int
		)
		if err := rows.Scan(&seq, &name, &unique, &origin, &partial); err != nil {
			t.Fatal(err)
		}
		indexes[name] = true
	}
	for _, name := range []string{
		"idx_audit_created_at", "idx_audit_actor_username", "idx_audit_actor_id",
		"idx_audit_action", "idx_audit_entity", "idx_audit_ip",
	} {
		if !indexes[name] {
			t.Errorf("missing audit index %s", name)
		}
	}
}

func TestRecordAuditValidationAndDefaults(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	if _, err := s.RecordAudit(ctx, AuditEntry{}); err == nil {
		t.Error("empty action accepted")
	}
	if _, err := s.RecordAudit(ctx, AuditEntry{Action: "x", Metadata: json.RawMessage("{bad")}); err == nil {
		t.Error("invalid metadata accepted")
	}

	ua := strings.Repeat("a", 2000)
	id, err := s.RecordAudit(ctx, AuditEntry{
		Action:    "auth.login.failure",
		ActorType: "admin", ActorID: "admin", ActorUsername: "admin", ActorRole: "admin",
		AuthMethod: "password", IP: "203.0.113.9", UserAgent: ua,
		Metadata: json.RawMessage(`{"reason":"invalid_password"}`),
	})
	if err != nil {
		t.Fatalf("record: %v", err)
	}
	entries, _, err := s.ListAudit(ctx, AuditFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].ID != id {
		t.Fatalf("entries = %+v", entries)
	}
	e := entries[0]
	if e.Outcome != "success" || e.Status != "success" {
		t.Errorf("default outcome = %q/%q, want success", e.Outcome, e.Status)
	}
	if len([]rune(e.UserAgent)) != auditMaxUserAgent {
		t.Errorf("user agent len = %d, want %d", len([]rune(e.UserAgent)), auditMaxUserAgent)
	}
	if e.Metadata == nil || !strings.Contains(string(e.Metadata), "invalid_password") {
		t.Errorf("metadata = %s", e.Metadata)
	}
	if _, err := time.Parse(time.RFC3339, e.CreatedAt); err != nil {
		t.Errorf("createdAt %q not RFC3339: %v", e.CreatedAt, err)
	}
}

func TestListAuditFiltersAndPagination(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	rows := []AuditEntry{
		{CreatedAt: "2026-01-01T10:00:00Z", Action: "person.create", ActorUsername: "admin", ActorID: "admin", EntityType: "person", EntityID: "1", IP: "10.0.0.1", Outcome: "success"},
		{CreatedAt: "2026-01-02T10:00:00Z", Action: "person.update", ActorUsername: "admin", ActorID: "admin", EntityType: "person", EntityID: "1", IP: "10.0.0.2", Outcome: "failure"},
		{CreatedAt: "2026-01-03T10:00:00Z", Action: "team.create", ActorUsername: "other", ActorID: "other", EntityType: "team", EntityID: "2", IP: "10.0.0.1", Outcome: "success"},
		{CreatedAt: "2026-01-04T10:00:00Z", Action: "person.delete", ActorUsername: "admin", ActorID: "admin", EntityType: "person", EntityID: "3", IP: "10.0.0.3", Outcome: "denied"},
	}
	for _, r := range rows {
		if _, err := s.RecordAudit(ctx, r); err != nil {
			t.Fatalf("record %s: %v", r.Action, err)
		}
	}

	cases := []struct {
		name   string
		filter AuditFilter
		want   []string
	}{
		{"newest first", AuditFilter{}, []string{"person.delete", "team.create", "person.update", "person.create"}},
		{"actor", AuditFilter{Actor: "admin"}, []string{"person.delete", "person.update", "person.create"}},
		{"action", AuditFilter{Action: "team.create"}, []string{"team.create"}},
		{"action prefix", AuditFilter{Action: "person.*"}, []string{"person.delete", "person.update", "person.create"}},
		{"entity type", AuditFilter{EntityType: "person"}, []string{"person.delete", "person.update", "person.create"}},
		{"entity id", AuditFilter{EntityType: "person", EntityID: "1"}, []string{"person.update", "person.create"}},
		{"ip", AuditFilter{IP: "10.0.0.1"}, []string{"team.create", "person.create"}},
		{"status", AuditFilter{Status: "failure"}, []string{"person.update"}},
		{"date from", AuditFilter{From: "2026-01-03"}, []string{"person.delete", "team.create"}},
		{"date to", AuditFilter{To: "2026-01-02"}, []string{"person.update", "person.create"}},
		{"date range", AuditFilter{From: "2026-01-02", To: "2026-01-03"}, []string{"team.create", "person.update"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			entries, total, err := s.ListAudit(ctx, tc.filter)
			if err != nil {
				t.Fatal(err)
			}
			if total != len(tc.want) {
				t.Errorf("total = %d, want %d", total, len(tc.want))
			}
			var got []string
			for _, e := range entries {
				got = append(got, e.Action)
			}
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Errorf("actions = %v, want %v", got, tc.want)
			}
		})
	}

	page1, total, err := s.ListAudit(ctx, AuditFilter{Limit: 2, Offset: 0})
	if err != nil {
		t.Fatal(err)
	}
	if total != 4 || len(page1) != 2 || page1[0].Action != "person.delete" || page1[1].Action != "team.create" {
		t.Fatalf("page1 = %+v total=%d", page1, total)
	}
	page2, _, err := s.ListAudit(ctx, AuditFilter{Limit: 2, Offset: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(page2) != 2 || page2[0].Action != "person.update" || page2[1].Action != "person.create" {
		t.Fatalf("page2 = %+v", page2)
	}
	page3, _, err := s.ListAudit(ctx, AuditFilter{Limit: 2, Offset: 4})
	if err != nil {
		t.Fatal(err)
	}
	if len(page3) != 0 {
		t.Fatalf("page3 = %+v, want empty", page3)
	}
}
