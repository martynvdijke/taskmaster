package store

import (
	"context"
	"database/sql"
	"errors"
)

// RankingSettings controls how leaderboard ties are broken.
type RankingSettings struct {
	TieBreak string `json:"tieBreak"`
}

// ValidTieBreak reports whether tb is a supported tie-break mode.
func ValidTieBreak(tb string) bool {
	return tb == "wins" || tb == "name"
}

// GetRankingSettings returns the configured tie-break, defaulting to "wins".
func (s *Store) GetRankingSettings(ctx context.Context) (RankingSettings, error) {
	var tb string
	err := s.db.QueryRowContext(ctx, `SELECT ranking_tiebreak FROM admin_settings WHERE id = 1`).Scan(&tb)
	if errors.Is(err, sql.ErrNoRows) {
		return RankingSettings{TieBreak: "wins"}, nil
	}
	if err != nil {
		return RankingSettings{}, err
	}
	if !ValidTieBreak(tb) {
		tb = "wins"
	}
	return RankingSettings{TieBreak: tb}, nil
}

// SetRankingTieBreak stores the tie-break mode, rejecting unknown values.
func (s *Store) SetRankingTieBreak(ctx context.Context, tb string) (RankingSettings, error) {
	if !ValidTieBreak(tb) {
		return RankingSettings{}, invalid(`tieBreak must be "wins" or "name"`)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE admin_settings SET ranking_tiebreak = ? WHERE id = 1`, tb); err != nil {
		return RankingSettings{}, err
	}
	return RankingSettings{TieBreak: tb}, nil
}
