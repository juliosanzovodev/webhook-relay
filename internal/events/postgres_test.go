package events

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/juliosanzovodev/webhook-relay/internal/migrations"
)

func TestPostgresStoreIntegration(t *testing.T) {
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
	if err := pool.Ping(ctx); err != nil {
		t.Fatal(err)
	}
	store := PostgresStore{Pool: pool}
	id := fmt.Sprintf("evt_test_%d", time.Now().UnixNano())
	defer func() { _, _ = pool.Exec(ctx, `DELETE FROM events WHERE id = $1`, id) }()
	event := Event{ID: id, Type: "pedido.criado", Data: json.RawMessage(`{"a":1,"b":2}`)}
	const callers = 8
	var wg sync.WaitGroup
	results := make(chan bool, callers)
	errorsFound := make(chan error, callers)
	for range callers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			created, err := store.Publish(ctx, event)
			results <- created
			errorsFound <- err
		}()
	}
	wg.Wait()
	close(results)
	close(errorsFound)
	createdCount := 0
	for created := range results {
		if created {
			createdCount++
		}
	}
	for err := range errorsFound {
		if err != nil {
			t.Fatal(err)
		}
	}
	if createdCount != 1 {
		t.Fatalf("created %d times, want 1", createdCount)
	}
	stored, err := store.Get(ctx, id)
	if err != nil || stored.ID != id || stored.CreatedAt.IsZero() {
		t.Fatalf("stored = %+v, err = %v", stored, err)
	}
	changed := event
	changed.Data = json.RawMessage(`{"a":3}`)
	if _, err := store.Publish(ctx, changed); !errors.Is(err, ErrConflict) {
		t.Fatalf("conflict err = %v", err)
	}
	if _, err := store.Get(ctx, id+"_missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing err = %v", err)
	}
}

func TestInvalidJSONNumberReturnsBadRequest(t *testing.T) {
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
	handler := NewHandler(PostgresStore{Pool: pool}, "test-token")
	request := httptest.NewRequest(http.MethodPost, "/events", strings.NewReader(`{"id":"evt_invalid_number","type":"pedido.criado","data":{"n":1e1000000}}`))
	request.Header.Set("Authorization", "Bearer test-token")
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d; body = %s", response.Code, response.Body)
	}

	id := fmt.Sprintf("evt_test_numeric_%d", time.Now().UnixNano())
	defer func() { _, _ = pool.Exec(ctx, `DELETE FROM events WHERE id = $1`, id) }()
	if _, err := pool.Exec(ctx, `INSERT INTO events (id, type, data) VALUES ($1, 'pedido.criado', '{}'::jsonb)`, id); err != nil {
		t.Fatal(err)
	}
	request = httptest.NewRequest(http.MethodPost, "/events", strings.NewReader(fmt.Sprintf(`{"id":%q,"type":"pedido.criado","data":{"n":1e1000000}}`, id)))
	request.Header.Set("Authorization", "Bearer test-token")
	request.Header.Set("Content-Type", "application/json")
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("duplicate status = %d; body = %s", response.Code, response.Body)
	}
}
