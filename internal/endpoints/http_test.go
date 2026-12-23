package endpoints

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const testID = "123e4567-e89b-12d3-a456-426614174000"

type memoryStore struct {
	endpoints []Endpoint
	err       error
}

func (s *memoryStore) Create(_ context.Context, url string, types []string) (Endpoint, error) {
	if s.err != nil {
		return Endpoint{}, s.err
	}
	endpoint := Endpoint{ID: testID, URL: url, EventTypes: types}
	s.endpoints = append(s.endpoints, endpoint)
	return endpoint, nil
}

func (s *memoryStore) List(_ context.Context, limit, offset int) ([]Endpoint, error) {
	if s.err != nil {
		return nil, s.err
	}
	if offset >= len(s.endpoints) {
		return []Endpoint{}, nil
	}
	end := offset + limit
	if end > len(s.endpoints) {
		end = len(s.endpoints)
	}
	return s.endpoints[offset:end], nil
}

func TestListPagination(t *testing.T) {
	store := &memoryStore{endpoints: []Endpoint{{ID: "first"}, {ID: "second"}}}
	handler := NewHandler(store, "test-token")
	got := endpointRequest(handler, "GET", "/endpoints?limit=1&offset=1", "", "test-token")
	if got.Code != 200 {
		t.Fatalf("status = %d; body = %s", got.Code, got.Body)
	}
	var items []Endpoint
	if err := json.Unmarshal(got.Body.Bytes(), &items); err != nil || len(items) != 1 || items[0].ID != "second" {
		t.Fatalf("items = %+v; err = %v", items, err)
	}
	for _, path := range []string{"/endpoints?limit=0", "/endpoints?limit=101", "/endpoints?offset=-1", "/endpoints?offset=abc"} {
		if response := endpointRequest(handler, "GET", path, "", "test-token"); response.Code != 400 {
			t.Errorf("%s: status = %d", path, response.Code)
		}
	}
}

func (s *memoryStore) Get(_ context.Context, id string) (Endpoint, error) {
	if s.err != nil {
		return Endpoint{}, s.err
	}
	for _, endpoint := range s.endpoints {
		if endpoint.ID == id {
			return endpoint, nil
		}
	}
	return Endpoint{}, ErrNotFound
}

func (s *memoryStore) RotateSecret(_ context.Context, id string) (string, error) {
	if s.err != nil {
		return "", s.err
	}
	for _, endpoint := range s.endpoints {
		if endpoint.ID == id {
			return "new-secret", nil
		}
	}
	return "", ErrNotFound
}

func endpointRequest(handler http.Handler, method, path, body, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	return response
}

func TestCreateAndReadEndpoint(t *testing.T) {
	store := &memoryStore{}
	handler := NewHandler(store, "test-token")
	created := endpointRequest(handler, "POST", "/endpoints", `{"url":"https://example.com/webhooks","event_types":["pedido.criado","pedido.cancelado"]}`, "test-token")
	if created.Code != 201 {
		t.Fatalf("create status = %d; body = %s", created.Code, created.Body)
	}
	if created.Header().Get("Location") != "/endpoints/"+testID {
		t.Fatalf("Location = %q", created.Header().Get("Location"))
	}
	var endpoint Endpoint
	if err := json.Unmarshal(created.Body.Bytes(), &endpoint); err != nil {
		t.Fatal(err)
	}
	if endpoint.ID != testID || len(endpoint.EventTypes) != 2 {
		t.Fatalf("endpoint = %+v", endpoint)
	}
	got := endpointRequest(handler, "GET", "/endpoints/"+testID, "", "test-token")
	if got.Code != 200 {
		t.Fatalf("get status = %d; body = %s", got.Code, got.Body)
	}
	listed := endpointRequest(handler, "GET", "/endpoints", "", "test-token")
	if listed.Code != 200 {
		t.Fatalf("list status = %d; body = %s", listed.Code, listed.Body)
	}
	var items []Endpoint
	if err := json.Unmarshal(listed.Body.Bytes(), &items); err != nil || len(items) != 1 {
		t.Fatalf("list = %+v, err = %v", items, err)
	}
}

func TestInvalidEndpointIsRejected(t *testing.T) {
	store := &memoryStore{}
	handler := NewHandler(store, "test-token")
	cases := []string{
		`{"url":"http://example.com/hook","event_types":["pedido.criado"]}`,
		`{"url":"https://user:pass@example.com/hook","event_types":["pedido.criado"]}`,
		`{"url":"https://example.com/hook#fragment","event_types":["pedido.criado"]}`,
		`{"url":"https://example.com/hook","event_types":[]}`,
		`{"url":"https://example.com/hook","event_types":["pedido.criado","pedido.criado"]}`,
		`{"url":"https://example.com/hook","event_types":["Invalid Type"]}`,
		`{"url":"https://example.com/hook","event_types":["pedido.criado"],"extra":true}`,
	}
	for _, body := range cases {
		if got := endpointRequest(handler, "POST", "/endpoints", body, "test-token"); got.Code != 400 {
			t.Errorf("body %s: status = %d", body, got.Code)
		}
	}
	if len(store.endpoints) != 0 {
		t.Fatalf("stored %d invalid endpoints", len(store.endpoints))
	}
}

func TestEndpointAuthenticationAndErrors(t *testing.T) {
	handler := NewHandler(&memoryStore{}, "test-token")
	if got := endpointRequest(handler, "POST", "/endpoints", `{"url":"https://example.com","event_types":["a"]}`, "bad-token"); got.Code != 401 {
		t.Fatalf("unauthorized status = %d", got.Code)
	}
	if got := endpointRequest(handler, "GET", "/endpoints/"+testID, "", "test-token"); got.Code != 404 {
		t.Fatalf("not found status = %d", got.Code)
	}
	if got := endpointRequest(handler, "GET", "/endpoints/not-a-uuid", "", "test-token"); got.Code != 400 {
		t.Fatalf("invalid id status = %d", got.Code)
	}
	errorHandler := NewHandler(&memoryStore{err: errors.New("db down")}, "test-token")
	if got := endpointRequest(errorHandler, "GET", "/endpoints", "", "test-token"); got.Code != 500 {
		t.Fatalf("store error status = %d", got.Code)
	}
}

func TestRotateSecretRequiresAuthentication(t *testing.T) {
	handler := NewHandler(&memoryStore{endpoints: []Endpoint{{ID: testID}}}, "test-token")
	path := "/endpoints/" + testID + "/rotate-secret"
	if got := endpointRequest(handler, "POST", path, "", "bad-token"); got.Code != 401 {
		t.Fatalf("unauthorized status = %d", got.Code)
	}
	got := endpointRequest(handler, "POST", path, "", "test-token")
	if got.Code != 200 || !strings.Contains(got.Body.String(), "new-secret") {
		t.Fatalf("rotate status = %d; body = %s", got.Code, got.Body)
	}
}
