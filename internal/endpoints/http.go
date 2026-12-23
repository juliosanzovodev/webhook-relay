package endpoints

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"time"

	"github.com/juliosanzovodev/webhook-relay/internal/events"
	"github.com/juliosanzovodev/webhook-relay/internal/httpapi"
)

var (
	ErrNotFound = errors.New("endpoint not found")
	validUUID   = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
)

type Endpoint struct {
	ID            string    `json:"id"`
	URL           string    `json:"url"`
	EventTypes    []string  `json:"event_types"`
	SigningSecret string    `json:"signing_secret,omitempty"`
	CreatedAt     time.Time `json:"created_at,omitempty"`
}

type Store interface {
	Create(ctx context.Context, url string, types []string) (Endpoint, error)
	List(ctx context.Context, limit, offset int) ([]Endpoint, error)
	Get(ctx context.Context, id string) (Endpoint, error)
	RotateSecret(ctx context.Context, id string) (string, error)
}

func NewHandler(store Store, token string) http.Handler {
	mux := http.NewServeMux()
	Register(mux, store, token)
	return mux
}

func Register(mux *http.ServeMux, store Store, token string) {
	mux.HandleFunc("POST /endpoints", func(w http.ResponseWriter, r *http.Request) {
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
			URL        string   `json:"url"`
			EventTypes []string `json:"event_types"`
		}
		if err := decoder.Decode(&input); err != nil {
			httpapi.WriteError(w, 400, "invalid JSON endpoint")
			return
		}
		if err := decoder.Decode(new(any)); err != io.EOF {
			httpapi.WriteError(w, 400, "request must contain one JSON endpoint")
			return
		}
		if !validEndpointInput(input.URL, input.EventTypes) {
			httpapi.WriteError(w, 400, "url or event_types is invalid")
			return
		}
		endpoint, err := store.Create(r.Context(), input.URL, input.EventTypes)
		if err != nil {
			httpapi.WriteError(w, 500, "could not create endpoint")
			return
		}
		w.Header().Set("Location", "/endpoints/"+endpoint.ID)
		httpapi.WriteJSON(w, 201, endpoint)
	})
	mux.HandleFunc("GET /endpoints", func(w http.ResponseWriter, r *http.Request) {
		if !httpapi.Authorized(r, token) {
			httpapi.WriteError(w, 401, "unauthorized")
			return
		}
		limit, offset := 20, 0
		if raw := r.URL.Query().Get("limit"); raw != "" {
			parsed, err := strconv.Atoi(raw)
			if err != nil || parsed < 1 || parsed > 100 {
				httpapi.WriteError(w, 400, "limit must be between 1 and 100")
				return
			}
			limit = parsed
		}
		if raw := r.URL.Query().Get("offset"); raw != "" {
			parsed, err := strconv.Atoi(raw)
			if err != nil || parsed < 0 {
				httpapi.WriteError(w, 400, "offset must be non-negative")
				return
			}
			offset = parsed
		}
		endpoints, err := store.List(r.Context(), limit, offset)
		if err != nil {
			httpapi.WriteError(w, 500, "could not list endpoints")
			return
		}
		if endpoints == nil {
			endpoints = []Endpoint{}
		}
		httpapi.WriteJSON(w, 200, endpoints)
	})
	mux.HandleFunc("GET /endpoints/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !httpapi.Authorized(r, token) {
			httpapi.WriteError(w, 401, "unauthorized")
			return
		}
		id := r.PathValue("id")
		if !validUUID.MatchString(id) {
			httpapi.WriteError(w, 400, "invalid endpoint id")
			return
		}
		endpoint, err := store.Get(r.Context(), id)
		if errors.Is(err, ErrNotFound) {
			httpapi.WriteError(w, 404, "endpoint not found")
			return
		}
		if err != nil {
			httpapi.WriteError(w, 500, "could not load endpoint")
			return
		}
		httpapi.WriteJSON(w, 200, endpoint)
	})
	mux.HandleFunc("POST /endpoints/{id}/rotate-secret", func(w http.ResponseWriter, r *http.Request) {
		if !httpapi.Authorized(r, token) {
			httpapi.WriteError(w, 401, "unauthorized")
			return
		}
		id := r.PathValue("id")
		if !validUUID.MatchString(id) {
			httpapi.WriteError(w, 400, "invalid endpoint id")
			return
		}
		secret, err := store.RotateSecret(r.Context(), id)
		if errors.Is(err, ErrNotFound) {
			httpapi.WriteError(w, 404, "endpoint not found")
			return
		}
		if err != nil {
			httpapi.WriteError(w, 500, "could not rotate signing secret")
			return
		}
		httpapi.WriteJSON(w, 200, map[string]string{"signing_secret": secret})
	})
}

func validEndpointInput(rawURL string, types []string) bool {
	if len(rawURL) == 0 || len(rawURL) > 2048 || len(types) == 0 || len(types) > 32 {
		return false
	}
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Scheme != "https" || parsed.Hostname() == "" || parsed.User != nil || parsed.Fragment != "" || parsed.Opaque != "" {
		return false
	}
	seen := make(map[string]struct{}, len(types))
	for _, eventType := range types {
		if !events.ValidType(eventType) {
			return false
		}
		if _, ok := seen[eventType]; ok {
			return false
		}
		seen[eventType] = struct{}{}
	}
	return true
}
