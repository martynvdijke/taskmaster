package store

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// BackupNamePattern is the only filename shape accepted for restoration.
var backupNamePattern = regexp.MustCompile(`^taskmaster-\d{8}T\d{6}Z\.db$`)

const backupNameLayout = "20060102T150405Z"

// BackupInfo describes one database backup file.
type BackupInfo struct {
	Name      string    `json:"name"`
	SizeBytes int64     `json:"sizeBytes"`
	CreatedAt time.Time `json:"createdAt"`
}

// dbFilePath strips the SQLite DSN decoration so the real database path can be
// used for filesystem work.
func dbFilePath(path string) string {
	p := path
	if strings.HasPrefix(p, "file:") {
		p = strings.TrimPrefix(p, "file:")
	}
	if i := strings.IndexByte(p, '?'); i >= 0 {
		p = p[:i]
	}
	return p
}

// BackupDir returns the directory backups are written to, alongside the
// database file.
func (s *Store) BackupDir() string {
	return filepath.Join(filepath.Dir(dbFilePath(s.path)), "backups")
}

// CreateBackup writes a consistent snapshot of the live database with
// VACUUM INTO and returns its metadata.
func (s *Store) CreateBackup(ctx context.Context) (BackupInfo, error) {
	dir := s.BackupDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return BackupInfo{}, fmt.Errorf("create backup dir: %w", err)
	}
	createdAt, name, path := nextBackupName(dir)
	if _, err := s.db.ExecContext(ctx, `VACUUM INTO ?`, path); err != nil {
		return BackupInfo{}, fmt.Errorf("vacuum into %s: %w", path, err)
	}
	info, err := os.Stat(path)
	if err != nil {
		return BackupInfo{}, fmt.Errorf("stat backup: %w", err)
	}
	return BackupInfo{Name: name, SizeBytes: info.Size(), CreatedAt: createdAt}, nil
}

// nextBackupName finds a free second-resolution backup name. Names produced in
// the same second are walked forward one second at a time so the fixed
// filename shape still holds.
func nextBackupName(dir string) (time.Time, string, string) {
	createdAt := time.Now().UTC().Truncate(time.Second)
	for {
		name := "taskmaster-" + createdAt.Format(backupNameLayout) + ".db"
		path := filepath.Join(dir, name)
		if _, err := os.Stat(path); os.IsNotExist(err) {
			return createdAt, name, path
		}
		createdAt = createdAt.Add(time.Second)
	}
}

// ListBackups returns every backup, newest first.
func (s *Store) ListBackups(_ context.Context) ([]BackupInfo, error) {
	entries, err := os.ReadDir(s.BackupDir())
	if err != nil {
		if os.IsNotExist(err) {
			return []BackupInfo{}, nil
		}
		return nil, fmt.Errorf("read backup dir: %w", err)
	}
	backups := []BackupInfo{}
	for _, entry := range entries {
		if entry.IsDir() || !backupNamePattern.MatchString(entry.Name()) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		createdAt, err := parseBackupTime(entry.Name())
		if err != nil {
			createdAt = info.ModTime().UTC()
		}
		backups = append(backups, BackupInfo{Name: entry.Name(), SizeBytes: info.Size(), CreatedAt: createdAt})
	}
	sort.Slice(backups, func(i, j int) bool {
		if !backups[i].CreatedAt.Equal(backups[j].CreatedAt) {
			return backups[i].CreatedAt.After(backups[j].CreatedAt)
		}
		return backups[i].Name > backups[j].Name
	})
	return backups, nil
}

// BackupPath validates name and returns its on-disk path. Invalid names and
// traversal attempts are rejected before touching the filesystem.
func (s *Store) BackupPath(name string) (string, error) {
	if !backupNamePattern.MatchString(name) {
		return "", invalid("invalid backup name")
	}
	path := filepath.Join(s.BackupDir(), name)
	info, err := os.Stat(path)
	if os.IsNotExist(err) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	if info.IsDir() {
		return "", ErrNotFound
	}
	return path, nil
}

// PruneBackups deletes backups older than retentionDays. A non-positive
// retention disables pruning.
func (s *Store) PruneBackups(ctx context.Context, retentionDays int) error {
	if retentionDays <= 0 {
		return nil
	}
	backups, err := s.ListBackups(ctx)
	if err != nil {
		return err
	}
	cutoff := time.Now().UTC().Add(-time.Duration(retentionDays) * 24 * time.Hour)
	for _, b := range backups {
		if b.CreatedAt.Before(cutoff) {
			if err := os.Remove(filepath.Join(s.BackupDir(), b.Name)); err != nil && !os.IsNotExist(err) {
				return fmt.Errorf("prune %s: %w", b.Name, err)
			}
		}
	}
	return nil
}

// BackupIfDue takes a backup when no backup exists or the newest is at least
// interval old, then prunes expired backups. It reports whether it wrote one.
func (s *Store) BackupIfDue(ctx context.Context, interval time.Duration, retentionDays int) (bool, error) {
	if interval <= 0 {
		return false, nil
	}
	backups, err := s.ListBackups(ctx)
	if err != nil {
		return false, err
	}
	if len(backups) > 0 && time.Since(backups[0].CreatedAt) < interval {
		return false, nil
	}
	if _, err := s.CreateBackup(ctx); err != nil {
		return false, err
	}
	if err := s.PruneBackups(ctx, retentionDays); err != nil {
		return true, err
	}
	return true, nil
}

// RunBackupScheduler runs BackupIfDue once at start and then on every ticker
// tick until ctx is cancelled.
func (s *Store) RunBackupScheduler(ctx context.Context, interval time.Duration, retentionDays int) {
	if interval <= 0 {
		return
	}
	if _, err := s.BackupIfDue(ctx, interval, retentionDays); err != nil && ctx.Err() == nil {
		log.Printf("backup: %v", err)
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if _, err := s.BackupIfDue(ctx, interval, retentionDays); err != nil && ctx.Err() == nil {
				log.Printf("backup: %v", err)
			}
		}
	}
}

func parseBackupTime(name string) (time.Time, error) {
	stamp := strings.TrimSuffix(strings.TrimPrefix(name, "taskmaster-"), ".db")
	return time.ParseInLocation(backupNameLayout, stamp, time.UTC)
}
