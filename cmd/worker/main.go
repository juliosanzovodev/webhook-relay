package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/juliosanzovodev/webhook-relay/internal/deliveries"
	"github.com/juliosanzovodev/webhook-relay/internal/migrations"
)

func main() {
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		log.Fatal("DATABASE_URL is required")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		log.Fatal(err)
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		log.Fatal(err)
	}
	if err := migrations.Run(ctx, pool); err != nil {
		log.Fatal(err)
	}
	store := deliveries.Store{Pool: pool}
	sender := deliveries.Sender{}
	for ctx.Err() == nil {
		job, ok, err := store.Claim(ctx)
		if err != nil {
			log.Printf("claim delivery: %v", err)
			wait(ctx, time.Second)
			continue
		}
		if !ok {
			wait(ctx, time.Second)
			continue
		}
		attemptCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		status, sendErr := sender.Send(attemptCtx, job)
		cancel()
		finishCtx, finishCancel := context.WithTimeout(context.Background(), 5*time.Second)
		if err := store.Finish(finishCtx, job, status, sendErr); err != nil {
			log.Printf("finish delivery %s: %v", job.Delivery.ID, err)
		}
		finishCancel()
	}
}

func wait(ctx context.Context, duration time.Duration) {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}
