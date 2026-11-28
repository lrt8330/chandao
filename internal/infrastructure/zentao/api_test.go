package zentao

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestAPIClientDoesNotSendWebSessionCookies(t *testing.T) {
	var cookieHeader string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cookieHeader = r.Header.Get("Cookie")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"tasks":[]}`))
	}))
	defer server.Close()

	client, err := New(server.URL+"/biz/", "test-user", "test-password")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	base, _ := url.Parse(server.URL)
	client.Jar.SetCookies(base, []*http.Cookie{{Name: "zentaosid", Value: "web-session", Path: "/biz/"}})

	api := newAPIClient(client)
	if _, _, err := api.raw(context.Background(), http.MethodGet, "api.php/v1/tasks", nil, nil, false); err != nil {
		t.Fatalf("raw: %v", err)
	}
	if cookieHeader != "" {
		t.Fatalf("API request sent web session cookies: %q", cookieHeader)
	}
}
