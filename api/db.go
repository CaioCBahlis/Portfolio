package main

import (
	"cmp"
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/url"
	"os"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrations embed.FS

// databaseURL builds the connection string from the variables the Postgres
// container uses too. It returns "" when no password is set.
func databaseURL() string {
	password := os.Getenv("POSTGRES_PASSWORD")
	if password == "" {
		return ""
	}
	u := url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(os.Getenv("POSTGRES_USER"), password),
		Host:   net.JoinHostPort(cmp.Or(os.Getenv("POSTGRES_HOST"), "localhost"), cmp.Or(os.Getenv("POSTGRES_PORT"), "5432")),
		Path:   os.Getenv("POSTGRES_DB"),
	}
	return u.String()
}

// openDB connects and applies any migrations that have not run yet.
func openDB(ctx context.Context, url string) (*pgxpool.Pool, error) {
	db, err := pgxpool.New(ctx, url)
	if err != nil {
		return nil, err
	}
	if err := migrate(ctx, db); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate database: %w", err)
	}
	return db, nil
}

// LoadMusic and SaveMusic make pgStore a musicStore.
func (s pgStore) LoadMusic(ctx context.Context) (*musicState, error) {
	var state musicState
	err := s.db.QueryRow(ctx, `SELECT state FROM music_cache`).Scan(&state)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &state, err
}

func (s pgStore) SaveMusic(ctx context.Context, state musicState) error {
	_, err := s.db.Exec(ctx,
		`INSERT INTO music_cache (state) VALUES ($1) ON CONFLICT (only_row) DO UPDATE SET state = $1`, state)
	return err
}

// migrate runs migrations/*.sql in name order, each once and in a transaction.
func migrate(ctx context.Context, db *pgxpool.Pool) error {
	if _, err := db.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (name text PRIMARY KEY)`); err != nil {
		return err
	}
	files, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		return err
	}
	for _, name := range files {
		sql, err := migrations.ReadFile(name)
		if err != nil {
			return err
		}
		err = pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
			tag, err := tx.Exec(ctx, `INSERT INTO schema_migrations VALUES ($1) ON CONFLICT DO NOTHING`, name)
			if err != nil || tag.RowsAffected() == 0 {
				return err
			}
			_, err = tx.Exec(ctx, string(sql))
			return err
		})
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	return nil
}
