package events

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type PostgresStore struct{ Pool *pgxpool.Pool }

func (s PostgresStore) Publish(ctx context.Context, event Event) (bool, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	result, err := tx.Exec(ctx,
		`INSERT INTO events (id, type, data) VALUES ($1, $2, $3) ON CONFLICT (id) DO NOTHING`,
		event.ID, event.Type, event.Data)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "22003" {
			return false, ErrInvalidData
		}
		return false, err
	}
	if result.RowsAffected() == 1 {
		if _, err := tx.Exec(ctx, `
INSERT INTO deliveries (event_id, endpoint_id)
SELECT $1, s.endpoint_id FROM endpoint_subscriptions s WHERE s.event_type = $2
ON CONFLICT (event_id, endpoint_id) DO NOTHING`, event.ID, event.Type); err != nil {
			return false, err
		}
		if err := tx.Commit(ctx); err != nil {
			return false, err
		}
		return true, nil
	}

	var sameContent bool
	err = tx.QueryRow(ctx,
		`SELECT type = $2 AND data = $3::jsonb FROM events WHERE id = $1`,
		event.ID, event.Type, event.Data,
	).Scan(&sameContent)
	if err != nil {
		return false, err
	}
	if !sameContent {
		return false, ErrConflict
	}
	return false, tx.Commit(ctx)
}

func (s PostgresStore) Get(ctx context.Context, id string) (Event, error) {
	var event Event
	err := s.Pool.QueryRow(ctx,
		`SELECT id, type, data, created_at FROM events WHERE id = $1`, id,
	).Scan(&event.ID, &event.Type, &event.Data, &event.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Event{}, ErrNotFound
	}
	return event, err
}
