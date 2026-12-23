package deliveries

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Delivery struct {
	ID            string     `json:"id"`
	EventID       string     `json:"event_id"`
	EndpointID    string     `json:"endpoint_id"`
	Status        string     `json:"status"`
	Attempts      int        `json:"attempts"`
	NextAttemptAt time.Time  `json:"next_attempt_at"`
	CreatedAt     time.Time  `json:"created_at"`
	DeliveredAt   *time.Time `json:"delivered_at,omitempty"`
}

type Attempt struct {
	Number     int       `json:"attempt_number"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at"`
	HTTPStatus *int      `json:"http_status,omitempty"`
	Error      string    `json:"error,omitempty"`
}

type Job struct {
	Delivery  Delivery
	EventType string
	EventData []byte
	URL       string
	Secret    string
}

var ErrNotFound = errors.New("delivery not found")

type Store struct{ Pool *pgxpool.Pool }

func (s Store) Claim(ctx context.Context) (Job, bool, error) {
	if _, err := s.Pool.Exec(ctx, `
WITH expired AS (
    UPDATE deliveries SET status = 'failed', locked_until = NULL
    WHERE status = 'processing' AND attempts >= 5 AND locked_until <= now()
    RETURNING id, attempts
)
INSERT INTO delivery_attempts (delivery_id, attempt_number, error)
SELECT id, attempts, 'worker stopped before recording the result' FROM expired
ON CONFLICT (delivery_id, attempt_number) DO UPDATE
SET error = 'worker stopped before recording the result', finished_at = now()`); err != nil {
		return Job{}, false, err
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return Job{}, false, err
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	var job Job
	var previousStatus string
	var previousAttempts int
	err = tx.QueryRow(ctx, `
    SELECT id::text, status, attempts FROM deliveries
    WHERE attempts < 5 AND ((status = 'pending' AND next_attempt_at <= now())
       OR (status = 'processing' AND locked_until <= now()))
    ORDER BY next_attempt_at, id
	FOR UPDATE SKIP LOCKED LIMIT 1`).Scan(&job.Delivery.ID, &previousStatus, &previousAttempts)
	if errors.Is(err, pgx.ErrNoRows) {
		return Job{}, false, nil
	}
	if err != nil {
		return Job{}, false, err
	}
	if previousStatus == "processing" {
		if _, err := tx.Exec(ctx, `INSERT INTO delivery_attempts (delivery_id, attempt_number, error)
VALUES ($1, $2, 'worker stopped before recording the result')
ON CONFLICT (delivery_id, attempt_number) DO UPDATE
SET error = 'worker stopped before recording the result', finished_at = now()`, job.Delivery.ID, previousAttempts); err != nil {
			return Job{}, false, err
		}
	}
	err = tx.QueryRow(ctx, `UPDATE deliveries SET status = 'processing', attempts = attempts + 1,
locked_until = now() + interval '30 seconds' WHERE id = $1
RETURNING event_id, endpoint_id::text, status, attempts, next_attempt_at, created_at, delivered_at`, job.Delivery.ID).Scan(
		&job.Delivery.EventID, &job.Delivery.EndpointID, &job.Delivery.Status,
		&job.Delivery.Attempts, &job.Delivery.NextAttemptAt, &job.Delivery.CreatedAt, &job.Delivery.DeliveredAt)
	if err != nil {
		return Job{}, false, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO delivery_attempts (delivery_id, attempt_number, error)
VALUES ($1, $2, 'attempt in progress')`, job.Delivery.ID, job.Delivery.Attempts); err != nil {
		return Job{}, false, err
	}
	err = tx.QueryRow(ctx, `SELECT e.type, e.data, p.url, p.signing_secret
FROM events e JOIN deliveries d ON d.event_id = e.id
JOIN endpoints p ON p.id = d.endpoint_id WHERE d.id = $1`, job.Delivery.ID).Scan(
		&job.EventType, &job.EventData, &job.URL, &job.Secret)
	if err != nil {
		return Job{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Job{}, false, err
	}
	return job, true, nil
}

func (s Store) Finish(ctx context.Context, job Job, statusCode *int, sendErr error) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	var current int
	err = tx.QueryRow(ctx, `SELECT attempts FROM deliveries WHERE id = $1 AND status = 'processing' FOR UPDATE`, job.Delivery.ID).Scan(&current)
	if err != nil {
		return err
	}
	if current != job.Delivery.Attempts {
		return nil
	} // Lease reclaimed by another worker.
	state := "delivered"
	var next time.Time
	if sendErr != nil || statusCode == nil || *statusCode < 200 || *statusCode >= 300 {
		state = "pending"
		if current >= 5 {
			state = "failed"
		} else {
			next = time.Now().Add(retryDelay(current))
		}
	}
	var message *string
	if sendErr != nil {
		summary := sendErr.Error()
		if len(summary) > 200 {
			summary = summary[:200]
		}
		message = &summary
	}
	if _, err := tx.Exec(ctx, `UPDATE delivery_attempts SET http_status = $3, error = $4, finished_at = now()
WHERE delivery_id = $1 AND attempt_number = $2`, job.Delivery.ID, current, statusCode, message); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE deliveries SET status = $2, locked_until = NULL,
next_attempt_at = CASE WHEN $2 = 'pending' THEN $3 ELSE next_attempt_at END,
delivered_at = CASE WHEN $2 = 'delivered' THEN now() ELSE delivered_at END
WHERE id = $1`, job.Delivery.ID, state, next); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func retryDelay(attempt int) time.Duration {
	delay := time.Second * time.Duration(1<<min(attempt, 6))
	return delay
}

func (s Store) Get(ctx context.Context, id string) (Delivery, []Attempt, error) {
	var d Delivery
	err := s.Pool.QueryRow(ctx, `SELECT id::text, event_id, endpoint_id::text, status, attempts,
next_attempt_at, created_at, delivered_at FROM deliveries WHERE id = $1::uuid`, id).Scan(
		&d.ID, &d.EventID, &d.EndpointID, &d.Status, &d.Attempts, &d.NextAttemptAt, &d.CreatedAt, &d.DeliveredAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Delivery{}, nil, ErrNotFound
	}
	if err != nil {
		return Delivery{}, nil, err
	}
	rows, err := s.Pool.Query(ctx, `SELECT attempt_number, started_at, finished_at, http_status, COALESCE(error, '')
FROM delivery_attempts WHERE delivery_id = $1 ORDER BY attempt_number`, id)
	if err != nil {
		return Delivery{}, nil, err
	}
	defer rows.Close()
	var attempts []Attempt
	for rows.Next() {
		var a Attempt
		if err := rows.Scan(&a.Number, &a.StartedAt, &a.FinishedAt, &a.HTTPStatus, &a.Error); err != nil {
			return Delivery{}, nil, err
		}
		attempts = append(attempts, a)
	}
	return d, attempts, rows.Err()
}

func (s Store) List(ctx context.Context, limit, offset int) ([]Delivery, error) {
	rows, err := s.Pool.Query(ctx, `SELECT id::text, event_id, endpoint_id::text, status, attempts,
next_attempt_at, created_at, delivered_at FROM deliveries ORDER BY created_at DESC, id DESC LIMIT $1 OFFSET $2`, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []Delivery
	for rows.Next() {
		var d Delivery
		if err := rows.Scan(&d.ID, &d.EventID, &d.EndpointID, &d.Status, &d.Attempts, &d.NextAttemptAt, &d.CreatedAt, &d.DeliveredAt); err != nil {
			return nil, err
		}
		items = append(items, d)
	}
	return items, rows.Err()
}
