package database

import (
	"context"
	"fmt"

	"github.com/jmoiron/sqlx"
	_ "github.com/lib/pq"
	"github.com/neosenth/vihi-localization-service/internal/config"
)

func Connect(ctx context.Context, cfg config.DatabaseConfig) (*sqlx.DB, error) {
	db, err := sqlx.Open("postgres", cfg.URL)
	if err != nil {
		return nil, fmt.Errorf("open postgres: %w", err)
	}
	db.SetMaxOpenConns(cfg.MaxOpenConns)
	db.SetMaxIdleConns(cfg.MaxIdleConns)
	db.SetConnMaxLifetime(cfg.ConnMaxLifetime)
	// No startup ping: on scale-to-zero a ping here means every bot that
	// cold-starts the container wakes Postgres before anyone asked for data.
	// The pool dials on first real query. See LAZY_DB_PLAN.md.
	return db, nil
}
