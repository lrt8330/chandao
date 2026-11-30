package zentao

import (
	"chandao/zentaotray/internal/domain"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func TestFetchTaskPageUsesServerPaginationAndTotal(t *testing.T) {
	var queries []url.Values
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/biz/api.php/v1/tokens":
			fmt.Fprint(w, `{"token":"test-token"}`)
		case "/biz/api.php/v1/tasks":
			query := r.URL.Query()
			queries = append(queries, query)
			page, _ := strconv.Atoi(query.Get("page"))
			limit, _ := strconv.Atoi(query.Get("limit"))
			start := (page - 1) * limit
			end := min(start+limit, 25)
			var rows []string
			for index := start; index < end; index++ {
				id := strconv.Itoa(25 - index)
				rows = append(rows, fmt.Sprintf(`{"id":%s,"title":"任务 %s","status":"wait","lastEditedDate":"2026-11-28 10:00:00","assignedTo":"test-user","projectName":"Web"}`, id, id))
			}
			fmt.Fprintf(w, `{"total":25,"tasks":[%s]}`, strings.Join(rows, ","))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client, err := New(server.URL+"/biz/", "test-user", "secret")
	if err != nil {
		t.Fatal(err)
	}
	api := newAPIClient(client)
	items, total, err := api.fetchPage(context.Background(), domain.ItemTask, apiEndpoint{path: "api.php/v1/tasks", search: true, order: "order"}, 1, 1, "id_desc")
	if err != nil {
		t.Fatal(err)
	}
	if total != 25 || len(items) != 1 || items[0].ID != "25" {
		t.Fatalf("first page = %#v, total %d", items, total)
	}
	items, total, err = api.fetchPage(context.Background(), domain.ItemTask, apiEndpoint{path: "api.php/v1/tasks", search: true, order: "order"}, 2, 10, "id_desc")
	if err != nil {
		t.Fatal(err)
	}
	if total != 25 || len(items) != 10 || items[0].ID != "15" || items[9].ID != "6" {
		t.Fatalf("second page = %#v, total %d", items, total)
	}
	if len(queries) != 2 || queries[0].Get("limit") != "1" || queries[1].Get("page") != "2" || queries[1].Get("order") != "id_desc" {
		t.Fatalf("queries = %v", queries)
	}
}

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
