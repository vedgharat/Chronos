package persistence

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"time"

	"chronos/db"
	"chronos/internal/persistence/queries"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"
)

var (
	ErrNotFound = errors.New("record not found")
	ErrLimit    = errors.New("query exceeded its result limit; narrow the scope")
	ErrRevision = errors.New("knowledge revision is out of range")
	ErrConflict = errors.New("a newer version exists")
)

type Store struct {
	Pool *pgxpool.Pool
	Q    *queries.Queries
}

func Open(ctx context.Context, dsn string) (*Store, error) {
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, errors.New("invalid PostgreSQL connection settings")
	}
	config.ConnConfig.RuntimeParams["timezone"] = "UTC"
	config.ConnConfig.RuntimeParams["statement_timeout"] = "60000"
	config.ConnConfig.RuntimeParams["idle_in_transaction_session_timeout"] = "90000"
	config.MaxConns = 12
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return &Store{Pool: pool, Q: queries.New(pool)}, nil
}

func (s *Store) Migrate(ctx context.Context) error {
	files, err := fs.Sub(db.Migrations, "migrations")
	if err != nil {
		return err
	}
	// The same advisory lock covers Goose and River, including independent
	// server/worker starts against a fresh database.
	conn, err := s.Pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock(476817730155)"); err != nil {
		return err
	}
	defer func() {
		unlock, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		if _, err := conn.Exec(unlock, "SELECT pg_advisory_unlock(476817730155)"); err != nil {
			_ = conn.Conn().Close(unlock)
		}
	}()
	sqlDB := stdlib.OpenDBFromPool(s.Pool)
	defer sqlDB.Close()
	provider, err := goose.NewProvider(goose.DialectPostgres, sqlDB, files)
	if err == nil {
		_, err = provider.Up(ctx)
	}
	if err != nil {
		return fmt.Errorf("application migration: %w", err)
	}
	migrator, err := rivermigrate.New(riverpgxv5.New(s.Pool), nil)
	if err == nil {
		_, err = migrator.Migrate(ctx, rivermigrate.DirectionUp, nil)
	}
	if err != nil {
		return fmt.Errorf("job migration: %w", err)
	}
	return nil
}

func (s *Store) EnsureWorkspace(ctx context.Context, id, name string, demo bool) error {
	_, err := s.Pool.Exec(ctx, `INSERT INTO workspaces(id,name,demo) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, id, name, demo)
	return err
}

func (s *Store) Audit(ctx context.Context, ws, actor, action, target string) error {
	return s.Q.AppendAudit(ctx, queries.AppendAuditParams{Workspace: ws, Actor: actor, Action: action, Target: target})
}

func (s *Store) PublishTime(ctx context.Context, ws string) error {
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		q := s.Q.WithTx(tx)
		if _, err := q.LockWorkspaceRevision(ctx, ws); err != nil {
			return err
		}
		return q.PublishKnowledgeTime(ctx, ws)
	})
}

func absent(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}
