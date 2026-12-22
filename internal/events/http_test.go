package events

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

type memoryStore struct {
	events map[string]Event
	err    error
}

func (s *memoryStore) Publish(_ context.Context, event Event) (bool, error) {
	if s.err != nil {
		return false, s.err
	}
	if existing, ok := s.events[event.ID]; ok {
		if existing.Type != event.Type || !sameJSON(existing.Data, event.Data) {
			return false, ErrConflict
		}
		return false, nil
	}
	s.events[event.ID] = event
	return true, nil
}

func (s *memoryStore) Get(_ context.Context, id string) (Event, error) {
	if s.err != nil {
		return Event{}, s.err
	}
	event, ok := s.events[id]
	if !ok {
		return Event{}, ErrNotFound
	}
	return event, nil
}

func sameJSON(a, b json.RawMessage) bool {
	var left, right any
	_ = json.Unmarshal(a, &left)
	_ = json.Unmarshal(b, &right)
	l, _ := json.Marshal(left)
	r, _ := json.Marshal(right)
	return bytes.Equal(l, r)
}

func request(handler http.Handler, method, path, body, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	return response
}

func TestPublishAndGet(t *testing.T) {
	store := &memoryStore{events: make(map[string]Event)}
	handler := NewHandler(store, "test-token")
	post := request(handler, http.MethodPost, "/events", `{"id":"evt_123","type":"pedido.criado","data":{"pedido_id":"ped_456"}}`, "test-token")
	if post.Code != http.StatusCreated {
		t.Fatalf("POST status = %d; body = %s", post.Code, post.Body)
	}
	if post.Header().Get("Location") != "/events/evt_123" {
		t.Fatalf("Location = %q", post.Header().Get("Location"))
	}
	get := request(handler, http.MethodGet, "/events/evt_123", "", "test-token")
	if get.Code != http.StatusOK {
		t.Fatalf("GET status = %d; body = %s", get.Code, get.Body)
	}
	var event Event
	if err := json.Unmarshal(get.Body.Bytes(), &event); err != nil {
		t.Fatal(err)
	}
	if event.ID != "evt_123" || event.Type != "pedido.criado" {
		t.Fatalf("event = %+v", event)
	}
}

func TestDuplicateAndConflict(t *testing.T) {
	handler := NewHandler(&memoryStore{events: make(map[string]Event)}, "test-token")
	first := `{"id":"evt_123","type":"pedido.criado","data":{"a":1,"b":2}}`
	if got := request(handler, "POST", "/events", first, "test-token"); got.Code != 201 {
		t.Fatalf("first status = %d", got.Code)
	}
	if got := request(handler, "POST", "/events", `{"id":"evt_123","type":"pedido.criado","data":{"b":2,"a":1}}`, "test-token"); got.Code != 200 {
		t.Fatalf("duplicate status = %d; body = %s", got.Code, got.Body)
	}
	if got := request(handler, "POST", "/events", `{"id":"evt_123","type":"pedido.criado","data":{"a":3}}`, "test-token"); got.Code != 409 {
		t.Fatalf("conflict status = %d; body = %s", got.Code, got.Body)
	}
}

func TestValidationAndAuthentication(t *testing.T) {
	handler := NewHandler(&memoryStore{events: make(map[string]Event)}, "test-token")
	cases := []struct {
		name, body string
		status     int
	}{
		{"missing id", `{"type":"pedido.criado","data":{}}`, 400},
		{"invalid data", `{"id":"e1","type":"pedido.criado","data":[]}`, 400},
		{"extra field", `{"id":"e1","type":"pedido.criado","data":{},"extra":1}`, 400},
		{"client timestamp", `{"id":"e1","type":"pedido.criado","data":{},"created_at":"2020-01-01T00:00:00Z"}`, 400},
		{"malformed", `{`, 400},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := request(handler, "POST", "/events", tc.body, "test-token"); got.Code != tc.status {
				t.Fatalf("status = %d; body = %s", got.Code, got.Body)
			}
		})
	}
	if got := request(handler, "POST", "/events", `{"id":"e1","type":"a","data":{}}`, "bad-token"); got.Code != 401 {
		t.Fatalf("unauthorized status = %d", got.Code)
	}
	rawToken := httptest.NewRequest("GET", "/events/e1", nil)
	rawToken.Header.Set("Authorization", "test-token")
	rawResponse := httptest.NewRecorder()
	handler.ServeHTTP(rawResponse, rawToken)
	if rawResponse.Code != 401 {
		t.Fatalf("raw token status = %d", rawResponse.Code)
	}
	if got := request(handler, "GET", "/events/missing", "", "test-token"); got.Code != 404 {
		t.Fatalf("not found status = %d", got.Code)
	}
}

func TestStoreError(t *testing.T) {
	handler := NewHandler(&memoryStore{err: errors.New("database unavailable")}, "test-token")
	if got := request(handler, "POST", "/events", `{"id":"e1","type":"a","data":{}}`, "test-token"); got.Code != 500 {
		t.Fatalf("status = %d", got.Code)
	}
}
