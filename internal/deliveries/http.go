package deliveries

import (
	"errors"
	"net/http"
	"regexp"
	"strconv"

	"github.com/juliosanzovodev/webhook-relay/internal/httpapi"
)

var validUUID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func Register(mux *http.ServeMux, store Store, token string) {
	mux.HandleFunc("GET /deliveries", func(w http.ResponseWriter, r *http.Request) {
		if !httpapi.Authorized(r, token) {
			httpapi.WriteError(w, 401, "unauthorized")
			return
		}
		limit, offset := 20, 0
		if raw := r.URL.Query().Get("limit"); raw != "" {
			value, err := strconv.Atoi(raw)
			if err != nil || value < 1 || value > 100 {
				httpapi.WriteError(w, 400, "limit must be between 1 and 100")
				return
			}
			limit = value
		}
		if raw := r.URL.Query().Get("offset"); raw != "" {
			value, err := strconv.Atoi(raw)
			if err != nil || value < 0 {
				httpapi.WriteError(w, 400, "offset must be non-negative")
				return
			}
			offset = value
		}
		items, err := store.List(r.Context(), limit, offset)
		if err != nil {
			httpapi.WriteError(w, 500, "could not list deliveries")
			return
		}
		if items == nil {
			items = []Delivery{}
		}
		httpapi.WriteJSON(w, 200, items)
	})
	mux.HandleFunc("GET /deliveries/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !httpapi.Authorized(r, token) {
			httpapi.WriteError(w, 401, "unauthorized")
			return
		}
		id := r.PathValue("id")
		if !validUUID.MatchString(id) {
			httpapi.WriteError(w, 400, "invalid delivery id")
			return
		}
		delivery, attempts, err := store.Get(r.Context(), id)
		if errors.Is(err, ErrNotFound) {
			httpapi.WriteError(w, 404, "delivery not found")
			return
		}
		if err != nil {
			httpapi.WriteError(w, 500, "could not load delivery")
			return
		}
		if attempts == nil {
			attempts = []Attempt{}
		}
		httpapi.WriteJSON(w, 200, struct {
			Delivery Delivery  `json:"delivery"`
			Attempts []Attempt `json:"attempts"`
		}{delivery, attempts})
	})
}
