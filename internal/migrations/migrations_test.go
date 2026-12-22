package migrations

import (
	"context"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestRunAppliesMigrationsAndCanRunAgain(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := Run(ctx, pool); err != nil {
		t.Fatal(err)
	}
	var firstCount int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM schema_migrations`).Scan(&firstCount); err != nil {
		t.Fatal(err)
	}
	if err := Run(ctx, pool); err != nil {
		t.Fatal(err)
	}
	var eventsTable, endpointsTable, subscriptionsTable *string
	if err := pool.QueryRow(ctx, `SELECT to_regclass('public.events')::text, to_regclass('public.endpoints')::text, to_regclass('public.endpoint_subscriptions')::text`).Scan(&eventsTable, &endpointsTable, &subscriptionsTable); err != nil {
		t.Fatal(err)
	}
	if eventsTable == nil || endpointsTable == nil || subscriptionsTable == nil {
		t.Fatalf("missing tables: events=%v endpoints=%v subscriptions=%v", eventsTable, endpointsTable, subscriptionsTable)
	}
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM schema_migrations`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count < 2 || count != firstCount {
		t.Fatalf("migrations applied = %d after rerun, first run = %d", count, firstCount)
	}
}
