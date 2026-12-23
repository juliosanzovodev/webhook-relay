package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/juliosanzovodev/webhook-relay/internal/deliveries"
	"github.com/juliosanzovodev/webhook-relay/internal/endpoints"
	"github.com/juliosanzovodev/webhook-relay/internal/events"
	"github.com/juliosanzovodev/webhook-relay/internal/migrations"
)

func main() {
	databaseURL := os.Getenv("DATABASE_URL")
	token := os.Getenv("API_TOKEN")
	if databaseURL == "" || token == "" {
		log.Fatal("DATABASE_URL and API_TOKEN are required")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	pool, err := pgxpool.New(ctx, databaseURL)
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
	mux := http.NewServeMux()
	events.Register(mux, events.PostgresStore{Pool: pool}, token)
	endpoints.Register(mux, endpoints.PostgresStore{Pool: pool}, token)
	deliveries.Register(mux, deliveries.Store{Pool: pool}, token)
	server := &http.Server{
		Addr:              ":8080",
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
	}
	go func() {
		log.Println("API listening on :8080")
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Printf("server error: %v", err)
			stop()
		}
	}()
	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		log.Printf("shutdown error: %v", err)
	}
}
