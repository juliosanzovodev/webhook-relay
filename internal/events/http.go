package events

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"regexp"
	"time"

	"github.com/juliosanzovodev/webhook-relay/internal/httpapi"
)

var (
	ErrNotFound    = errors.New("event not found")
	ErrConflict    = errors.New("event id already used with different content")
	ErrInvalidData = errors.New("event data is invalid for storage")
	validID        = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)
	validType      = regexp.MustCompile(`^[a-z][a-z0-9_.-]{0,127}$`)
)

type Event struct {
	ID        string          `json:"id"`
	Type      string          `json:"type"`
	Data      json.RawMessage `json:"data"`
	CreatedAt time.Time       `json:"created_at,omitempty"`
}

type Store interface {
	Publish(ctx context.Context, event Event) (created bool, err error)
	Get(ctx context.Context, id string) (Event, error)
}

func NewHandler(store Store, token string) http.Handler {
	mux := http.NewServeMux()
	Register(mux, store, token)
	return mux
}

func Register(mux *http.ServeMux, store Store, token string) {
	mux.HandleFunc("POST /events", func(w http.ResponseWriter, r *http.Request) {
		if !httpapi.Authorized(r, token) {
			httpapi.WriteError(w, 401, "unauthorized")
			return
		}
		mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if mediaType != "application/json" {
			httpapi.WriteError(w, 415, "content type must be application/json")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		var input struct {
			ID   string          `json:"id"`
			Type string          `json:"type"`
			Data json.RawMessage `json:"data"`
		}
		if err := decoder.Decode(&input); err != nil {
			httpapi.WriteError(w, 400, "invalid JSON event")
			return
		}
		if err := decoder.Decode(new(any)); err != io.EOF {
			httpapi.WriteError(w, 400, "request must contain one JSON event")
			return
		}
		if !validID.MatchString(input.ID) || !ValidType(input.Type) || !validData(input.Data) {
			httpapi.WriteError(w, 400, "id, type or data is invalid")
			return
		}
		event := Event{ID: input.ID, Type: input.Type, Data: input.Data}
		created, err := store.Publish(r.Context(), event)
		if errors.Is(err, ErrConflict) {
			httpapi.WriteError(w, 409, "event id already used with different content")
			return
		}
		if errors.Is(err, ErrInvalidData) {
			httpapi.WriteError(w, 400, "event data is invalid")
			return
		}
		if err != nil {
			httpapi.WriteError(w, 500, "could not save event")
			return
		}
		stored, err := store.Get(r.Context(), event.ID)
		if err != nil {
			httpapi.WriteError(w, 500, "could not load event")
			return
		}
		if created {
			w.Header().Set("Location", "/events/"+event.ID)
			httpapi.WriteJSON(w, 201, stored)
			return
		}
		httpapi.WriteJSON(w, 200, stored)
	})
	mux.HandleFunc("GET /events/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !httpapi.Authorized(r, token) {
			httpapi.WriteError(w, 401, "unauthorized")
			return
		}
		id := r.PathValue("id")
		if !validID.MatchString(id) {
			httpapi.WriteError(w, 400, "invalid event id")
			return
		}
		event, err := store.Get(r.Context(), id)
		if errors.Is(err, ErrNotFound) {
			httpapi.WriteError(w, 404, "event not found")
			return
		}
		if err != nil {
			httpapi.WriteError(w, 500, "could not load event")
			return
		}
		httpapi.WriteJSON(w, 200, event)
	})
}

func ValidType(value string) bool { return validType.MatchString(value) }

func validData(data json.RawMessage) bool {
	var value map[string]json.RawMessage
	return len(data) > 0 && json.Unmarshal(data, &value) == nil && value != nil
}
