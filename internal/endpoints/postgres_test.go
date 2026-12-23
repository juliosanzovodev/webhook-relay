package endpoints

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/juliosanzovodev/webhook-relay/internal/migrations"
)

func TestPostgresEndpointRoundTrip(t *testing.T) {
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
	if err := migrations.Run(ctx, pool); err != nil {
		t.Fatal(err)
	}
	store := PostgresStore{Pool: pool}
	created, err := store.Create(ctx, "https://example.com/webhooks", []string{"pedido.criado", "pedido.cancelado"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = pool.Exec(ctx, `DELETE FROM endpoints WHERE id = $1`, created.ID) }()
	if created.ID == "" || created.CreatedAt.IsZero() || len(created.SigningSecret) != 64 {
		t.Fatalf("created = %+v", created)
	}
	got, err := store.Get(ctx, created.ID)
	if err != nil || got.URL != created.URL || len(got.EventTypes) != 2 {
		t.Fatalf("got = %+v; err = %v", got, err)
	}
	if got.SigningSecret != "" {
		t.Fatal("GET exposed signing secret")
	}
	newSecret, err := store.RotateSecret(ctx, created.ID)
	if err != nil || len(newSecret) != 64 || newSecret == created.SigningSecret {
		t.Fatalf("rotation failed: len=%d err=%v", len(newSecret), err)
	}
	listed, err := store.List(ctx, 100, 0)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, endpoint := range listed {
		if endpoint.ID == created.ID {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("endpoint %s not listed", created.ID)
	}
	if _, err := store.Get(ctx, "123e4567-e89b-12d3-a456-426614174000"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing err = %v", err)
	}
}

func TestCreateRollsBackSubscriptionsOnFailure(t *testing.T) {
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
	if err := migrations.Run(ctx, pool); err != nil {
		t.Fatal(err)
	}
	store := PostgresStore{Pool: pool}
	var before, after int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM endpoints`).Scan(&before); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create(ctx, "https://example.com/failing", []string{"pedido.criado", strings.Repeat("x", 129)}); err == nil {
		t.Fatal("expected subscription insert to fail")
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM endpoints`).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if after != before {
		t.Fatalf("endpoint count changed from %d to %d", before, after)
	}
}
