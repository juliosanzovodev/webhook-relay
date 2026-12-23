package endpoints

import (
	"context"
	"errors"
	"sort"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type PostgresStore struct{ Pool *pgxpool.Pool }

func (s PostgresStore) Create(ctx context.Context, url string, types []string) (Endpoint, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return Endpoint{}, err
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	endpoint := Endpoint{URL: url, EventTypes: append([]string(nil), types...)}
	if err := tx.QueryRow(ctx,
		`INSERT INTO endpoints (id, url) VALUES (gen_random_uuid(), $1) RETURNING id::text, created_at, signing_secret`, url,
	).Scan(&endpoint.ID, &endpoint.CreatedAt, &endpoint.SigningSecret); err != nil {
		return Endpoint{}, err
	}
	for _, eventType := range types {
		if _, err := tx.Exec(ctx,
			`INSERT INTO endpoint_subscriptions (endpoint_id, event_type) VALUES ($1, $2)`,
			endpoint.ID, eventType,
		); err != nil {
			return Endpoint{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return Endpoint{}, err
	}
	sort.Strings(endpoint.EventTypes)
	return endpoint, nil
}

const endpointSelect = `
SELECT e.id::text, e.url, e.created_at,
       COALESCE(array_agg(s.event_type ORDER BY s.event_type) FILTER (WHERE s.event_type IS NOT NULL), ARRAY[]::varchar[])
FROM endpoints e
LEFT JOIN endpoint_subscriptions s ON s.endpoint_id = e.id`

func (s PostgresStore) List(ctx context.Context, limit, offset int) ([]Endpoint, error) {
	rows, err := s.Pool.Query(ctx, `
WITH page AS (
    SELECT id, url, created_at FROM endpoints
    ORDER BY created_at DESC, id DESC
    LIMIT $1 OFFSET $2
)
SELECT e.id::text, e.url, e.created_at,
       COALESCE(array_agg(s.event_type ORDER BY s.event_type) FILTER (WHERE s.event_type IS NOT NULL), ARRAY[]::varchar[])
FROM page e
LEFT JOIN endpoint_subscriptions s ON s.endpoint_id = e.id
GROUP BY e.id, e.url, e.created_at
ORDER BY e.created_at DESC, e.id DESC`, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var endpoints []Endpoint
	for rows.Next() {
		var endpoint Endpoint
		if err := rows.Scan(&endpoint.ID, &endpoint.URL, &endpoint.CreatedAt, &endpoint.EventTypes); err != nil {
			return nil, err
		}
		endpoints = append(endpoints, endpoint)
	}
	return endpoints, rows.Err()
}

func (s PostgresStore) Get(ctx context.Context, id string) (Endpoint, error) {
	var endpoint Endpoint
	err := s.Pool.QueryRow(ctx, endpointSelect+`
WHERE e.id = $1::uuid GROUP BY e.id`, id,
	).Scan(&endpoint.ID, &endpoint.URL, &endpoint.CreatedAt, &endpoint.EventTypes)
	if errors.Is(err, pgx.ErrNoRows) {
		return Endpoint{}, ErrNotFound
	}
	return endpoint, err
}

func (s PostgresStore) RotateSecret(ctx context.Context, id string) (string, error) {
	var secret string
	err := s.Pool.QueryRow(ctx, `UPDATE endpoints SET signing_secret =
replace(gen_random_uuid()::text, '-', '') || replace(gen_random_uuid()::text, '-', '')
WHERE id = $1::uuid RETURNING signing_secret`, id).Scan(&secret)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	return secret, err
}
