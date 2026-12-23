package deliveries

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/juliosanzovodev/webhook-relay/internal/events"
	"github.com/juliosanzovodev/webhook-relay/internal/migrations"
)

func isolatedPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	config, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("webhook_test_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, `CREATE DATABASE `+name); err != nil {
		admin.Close()
		t.Fatal(err)
	}
	config.ConnConfig.Database = name
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		admin.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Close(); _, _ = admin.Exec(ctx, `DROP DATABASE `+name+` WITH (FORCE)`); admin.Close() })
	if err := migrations.Run(ctx, pool); err != nil {
		t.Fatal(err)
	}
	return pool
}

func TestClaimFinishAndLeaseRecovery(t *testing.T) {
	ctx := context.Background()
	pool := isolatedPool(t)
	var endpointID string
	if err := pool.QueryRow(ctx, `INSERT INTO endpoints (id, url) VALUES (gen_random_uuid(), 'https://example.com') RETURNING id::text`).Scan(&endpointID); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = pool.Exec(ctx, `DELETE FROM endpoints WHERE id=$1`, endpointID) }()
	if _, err := pool.Exec(ctx, `INSERT INTO endpoint_subscriptions (endpoint_id, event_type) VALUES ($1, 'review.event')`, endpointID); err != nil {
		t.Fatal(err)
	}
	eventID := fmt.Sprintf("evt_worker_%d", time.Now().UnixNano())
	defer func() {
		_, _ = pool.Exec(ctx, `DELETE FROM deliveries WHERE event_id=$1`, eventID)
		_, _ = pool.Exec(ctx, `DELETE FROM events WHERE id=$1`, eventID)
	}()
	if _, err := (events.PostgresStore{Pool: pool}).Publish(ctx, events.Event{ID: eventID, Type: "review.event", Data: json.RawMessage(`{}`)}); err != nil {
		t.Fatal(err)
	}
	store := Store{Pool: pool}
	var wg sync.WaitGroup
	jobs := make(chan Job, 2)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			job, ok, err := store.Claim(ctx)
			if err != nil {
				t.Error(err)
			}
			if ok {
				jobs <- job
			}
		}()
	}
	wg.Wait()
	close(jobs)
	var first Job
	count := 0
	for job := range jobs {
		first = job
		count++
	}
	if count != 1 {
		t.Fatalf("claimed %d times, want 1", count)
	}
	if _, err := pool.Exec(ctx, `UPDATE deliveries SET locked_until = now() - interval '1 second' WHERE id = $1`, first.Delivery.ID); err != nil {
		t.Fatal(err)
	}
	second, ok, err := store.Claim(ctx)
	if err != nil || !ok || second.Delivery.ID != first.Delivery.ID || second.Delivery.Attempts != 2 {
		t.Fatalf("reclaimed=%+v ok=%t err=%v", second, ok, err)
	}
	status := 204
	if err := store.Finish(ctx, first, &status, nil); err != nil {
		t.Fatal(err)
	}
	if err := store.Finish(ctx, second, &status, nil); err != nil {
		t.Fatal(err)
	}
	delivery, attempts, err := store.Get(ctx, second.Delivery.ID)
	if err != nil || delivery.Status != "delivered" || len(attempts) != 2 || attempts[0].Number != 1 || attempts[1].Number != 2 || attempts[0].Error == "" {
		t.Fatalf("delivery=%+v attempts=%+v err=%v", delivery, attempts, err)
	}
}

func TestRetryStopsAfterFiveAttempts(t *testing.T) {
	ctx := context.Background()
	pool := isolatedPool(t)
	var endpointID string
	if err := pool.QueryRow(ctx, `INSERT INTO endpoints (id, url) VALUES (gen_random_uuid(), 'https://example.com') RETURNING id::text`).Scan(&endpointID); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = pool.Exec(ctx, `DELETE FROM endpoints WHERE id=$1`, endpointID) }()
	if _, err := pool.Exec(ctx, `INSERT INTO endpoint_subscriptions (endpoint_id, event_type) VALUES ($1, 'review.retry')`, endpointID); err != nil {
		t.Fatal(err)
	}
	eventID := fmt.Sprintf("evt_retry_%d", time.Now().UnixNano())
	defer func() {
		_, _ = pool.Exec(ctx, `DELETE FROM deliveries WHERE event_id=$1`, eventID)
		_, _ = pool.Exec(ctx, `DELETE FROM events WHERE id=$1`, eventID)
	}()
	if _, err := (events.PostgresStore{Pool: pool}).Publish(ctx, events.Event{ID: eventID, Type: "review.retry", Data: json.RawMessage(`{}`)}); err != nil {
		t.Fatal(err)
	}
	store := Store{Pool: pool}
	for attempt := 1; attempt <= 5; attempt++ {
		job, ok, err := store.Claim(ctx)
		if err != nil || !ok {
			t.Fatalf("claim %d: ok=%t err=%v", attempt, ok, err)
		}
		status := 503
		if err := store.Finish(ctx, job, &status, nil); err != nil {
			t.Fatal(err)
		}
		if attempt < 5 {
			if _, err := pool.Exec(ctx, `UPDATE deliveries SET next_attempt_at=now() - interval '1 second' WHERE id=$1`, job.Delivery.ID); err != nil {
				t.Fatal(err)
			}
		}
		if attempt == 5 {
			delivery, attempts, err := store.Get(ctx, job.Delivery.ID)
			if err != nil || delivery.Status != "failed" || len(attempts) != 5 {
				t.Fatalf("delivery=%+v attempts=%d err=%v", delivery, len(attempts), err)
			}
		}
	}
}

func TestExpiredFifthAttemptIsNotSentAgain(t *testing.T) {
	ctx := context.Background()
	pool := isolatedPool(t)
	var endpointID, deliveryID string
	if err := pool.QueryRow(ctx, `INSERT INTO endpoints (id, url) VALUES (gen_random_uuid(), 'https://example.com') RETURNING id::text`).Scan(&endpointID); err != nil {
		t.Fatal(err)
	}
	eventID := fmt.Sprintf("evt_crash_%d", time.Now().UnixNano())
	if _, err := pool.Exec(ctx, `INSERT INTO events (id, type, data) VALUES ($1, 'crash.test', '{}'::jsonb)`, eventID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO deliveries (event_id, endpoint_id, status, attempts, locked_until)
VALUES ($1, $2, 'processing', 5, now() - interval '1 second') RETURNING id::text`, eventID, endpointID).Scan(&deliveryID); err != nil {
		t.Fatal(err)
	}
	store := Store{Pool: pool}
	if job, ok, err := store.Claim(ctx); err != nil || ok {
		t.Fatalf("claimed expired fifth attempt: job=%+v ok=%t err=%v", job, ok, err)
	}
	delivery, attempts, err := store.Get(ctx, deliveryID)
	if err != nil || delivery.Status != "failed" || delivery.Attempts != 5 || len(attempts) != 1 || attempts[0].Number != 5 {
		t.Fatalf("delivery=%+v attempts=%+v err=%v", delivery, attempts, err)
	}
}
