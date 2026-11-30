package zentao

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const legacyLoginRedirect = "<html><meta charset='utf-8'/><style>body{background:white}</style><script>self.location='/biz/user-login.html';</script>     </html>"

const enterpriseHomepageShell = `<html><head><title>禅道</title></head><body><h1>我的工作台</h1><nav>任务 Bug 需求</nav></body></html>`

func TestNewValidatesConfiguration(t *testing.T) {
	tests := []struct {
		name     string
		baseURL  string
		account  string
		password string
	}{
		{name: "malformed URL", baseURL: "://bad", account: "alice", password: "test-password"},
		{name: "relative URL", baseURL: "/biz/", account: "alice", password: "test-password"},
		{name: "unsupported scheme", baseURL: "ftp://example.com/biz/", account: "alice", password: "test-password"},
		{name: "URL credentials", baseURL: "http://alice:test-password@example.com/biz/", account: "alice", password: "test-password"},
		{name: "URL query", baseURL: "http://example.com/biz/?token=secret-token", account: "alice", password: "test-password"},
		{name: "URL fragment", baseURL: "http://example.com/biz/#secret-token", account: "alice", password: "test-password"},
		{name: "empty account", baseURL: "http://example.com/biz/", account: " ", password: "test-password"},
		{name: "empty password", baseURL: "http://example.com/biz/", account: "alice", password: " "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, err := New(tt.baseURL, tt.account, tt.password)
			if client != nil {
				t.Errorf("New client = %#v, want nil", client)
			}
			assertErrorOmits(t, err, "test-password", "secret-token")
		})
	}

	client, err := New(" http://example.com/biz ", " alice ", " test-password ")
	if err != nil {
		t.Fatalf("New valid configuration: %v", err)
	}
	if client.BaseURL != "http://example.com/biz/" || client.Account != "alice" || client.Password != "test-password" {
		t.Errorf("normalized client configuration = %#v", client)
	}
	if client.HTTPClient == nil || client.Jar == nil || client.HTTPClient.Jar != client.Jar {
		t.Error("New did not attach an isolated cookie jar to its HTTP client")
	}
	if client.MaxResponseBytes != DefaultMaxResponseSize {
		t.Errorf("MaxResponseBytes = %d, want %d", client.MaxResponseBytes, DefaultMaxResponseSize)
	}
	if client.RequestTimeout != defaultRequestTimeout {
		t.Errorf("RequestTimeout = %v, want %v", client.RequestTimeout, defaultRequestTimeout)
	}
	if client.Edition != EditionAuto {
		t.Errorf("Edition = %q, want %q", client.Edition, EditionAuto)
	}
}

func TestAssignedPagePathsByEdition(t *testing.T) {
	client, err := New("http://example.com/biz/", "test-user", "test-password")
	if err != nil {
		t.Fatal(err)
	}
	for _, objectType := range []string{"task", "bug", "story"} {
		for _, tt := range []struct {
			edition string
			want    string
		}{
			{edition: EditionAuto, want: "index.php?m=my&f=" + objectType + "&browseType=assignedTo&param=0&orderBy=lastEditedDate_desc&recTotal=0&recPerPage=25&pageID=3"},
			{edition: EditionStandard, want: "index.php?m=my&f=" + objectType + "&browseType=assignedTo&param=0&orderBy=lastEditedDate_desc&recTotal=0&recPerPage=25&pageID=3"},
			{edition: EditionEnterprise, want: "my-" + objectType + "-type=assignedTo.html?orderBy=lastEditedDate_desc&recTotal=0&recPerPage=25&pageID=3"},
		} {
			t.Run(objectType+"/"+tt.edition, func(t *testing.T) {
				client.Edition = tt.edition
				if got := client.assignedPagePathOrdered(objectType, "lastEditedDate_desc", 3, 25); got != tt.want {
					t.Fatalf("ordered path = %q, want %q", got, tt.want)
				}
				wantDefaultOrder := strings.Replace(tt.want, "lastEditedDate_desc", "id_desc", 1)
				if got := client.assignedPagePath(objectType, 3, 25); got != wantDefaultOrder {
					t.Fatalf("default path = %q, want %q", got, wantDefaultOrder)
				}
			})
		}
	}
}

func TestFetchAssignedPagesUseEnterpriseRoutes(t *testing.T) {
	tests := []struct {
		name     string
		fetch    func(context.Context, *Client) ([]byte, error)
		wantPath string
	}{
		{name: "tasks", fetch: func(ctx context.Context, c *Client) ([]byte, error) { return c.FetchAssignedTasks(ctx) }, wantPath: "/biz/my-task-type=assignedTo.html?orderBy=id_desc&recTotal=0&recPerPage=100&pageID=1"},
		{name: "bugs", fetch: func(ctx context.Context, c *Client) ([]byte, error) { return c.FetchAssignedBugs(ctx) }, wantPath: "/biz/my-bug-type=assignedTo.html?orderBy=id_desc&recTotal=0&recPerPage=100&pageID=1"},
		{name: "stories", fetch: func(ctx context.Context, c *Client) ([]byte, error) { return c.FetchAssignedStories(ctx) }, wantPath: "/biz/my-story-type=assignedTo.html?orderBy=id_desc&recTotal=0&recPerPage=100&pageID=1"},
		{name: "ordered page", fetch: func(ctx context.Context, c *Client) ([]byte, error) {
			return c.FetchAssignedPage(ctx, "task", 2, 20, "openedDate_desc")
		}, wantPath: "/biz/my-task-type=assignedTo.html?orderBy=openedDate_desc&recTotal=0&recPerPage=20&pageID=2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				if r.Method != http.MethodGet || r.URL.RequestURI() != tt.wantPath {
					t.Errorf("request = %s %s, want GET %s", r.Method, r.URL.RequestURI(), tt.wantPath)
				}
				fmt.Fprint(w, "enterprise page")
			}))
			defer server.Close()
			client, err := New(server.URL+"/biz/", "test-user", "test-password")
			if err != nil {
				t.Fatal(err)
			}
			client.Edition = EditionEnterprise
			body, err := tt.fetch(context.Background(), client)
			if err != nil || string(body) != "enterprise page" || requests.Load() != 1 {
				t.Fatalf("fetch = %q, %v, requests = %d", body, err, requests.Load())
			}
		})
	}
}

func TestDetectEdition(t *testing.T) {
	emptyTasks := readAssignedFixture(t, "assigned_tasks_empty_enterprise.html")
	loginPage := readAssignedFixture(t, "login.html")
	enterprisePath := "/biz/my-task-type=assignedTo.html?orderBy=id_desc&recTotal=0&recPerPage=100&pageID=1"
	standardPath := "/biz/index.php?m=my&f=task&browseType=assignedTo&param=0&orderBy=id_desc&recTotal=0&recPerPage=100&pageID=1"
	tests := []struct {
		name             string
		enterpriseBody   string
		standardBody     string
		enterpriseStatus int
		standardStatus   int
		wantEdition      string
		wantRequests     []string
		wantErr          error
	}{
		{name: "enterprise empty task page", enterpriseBody: string(emptyTasks), wantEdition: EditionEnterprise, wantRequests: []string{enterprisePath}},
		{name: "standard fallback", enterpriseBody: enterpriseHomepageShell, standardBody: `<table id="tasktable"><tbody></tbody></table>`, wantEdition: EditionStandard, wantRequests: []string{enterprisePath, standardPath}},
		{name: "homepage shell is not a task page", enterpriseBody: enterpriseHomepageShell, standardBody: enterpriseHomepageShell, wantRequests: []string{enterprisePath, standardPath}, wantErr: ErrEditionDetectionFailed},
		{name: "login pages are rejected", enterpriseBody: string(loginPage), standardBody: string(loginPage), wantRequests: []string{enterprisePath, standardPath}, wantErr: ErrEditionDetectionFailed},
		{name: "malformed pages are rejected", enterpriseBody: `<div zui-create-dtable="not json"></div>`, standardBody: `<html>sensitive-response-marker</html>`, wantRequests: []string{enterprisePath, standardPath}, wantErr: ErrEditionDetectionFailed},
		{name: "HTTP failures are rejected", enterpriseStatus: http.StatusInternalServerError, standardStatus: http.StatusNotFound, wantRequests: []string{enterprisePath, standardPath}, wantErr: ErrEditionDetectionFailed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var mu sync.Mutex
			var requests []string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				requests = append(requests, r.URL.RequestURI())
				mu.Unlock()
				switch r.URL.RequestURI() {
				case enterprisePath:
					if tt.enterpriseStatus != 0 {
						w.WriteHeader(tt.enterpriseStatus)
					}
					fmt.Fprint(w, tt.enterpriseBody)
				case standardPath:
					if tt.standardStatus != 0 {
						w.WriteHeader(tt.standardStatus)
					}
					fmt.Fprint(w, tt.standardBody)
				default:
					t.Errorf("unexpected request: %s", r.URL.RequestURI())
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			client, err := New(server.URL+"/biz/", "test-user", "test-password")
			if err != nil {
				t.Fatal(err)
			}
			err = client.DetectEdition(context.Background())
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("DetectEdition error = %v, want %v", err, tt.wantErr)
			}
			wantEdition := tt.wantEdition
			if tt.wantErr != nil {
				wantEdition = EditionAuto
			}
			if client.Edition != wantEdition {
				t.Errorf("Edition = %q, want %q", client.Edition, wantEdition)
			}
			mu.Lock()
			gotRequests := append([]string(nil), requests...)
			mu.Unlock()
			if !reflect.DeepEqual(gotRequests, tt.wantRequests) {
				t.Errorf("requests = %v, want %v", gotRequests, tt.wantRequests)
			}
			if tt.wantErr != nil {
				assertErrorOmits(t, err, "test-password", server.URL, "sensitive-response-marker")
			}
		})
	}
}

func TestDetectEditionSkipsManualAndRejectsInvalidEdition(t *testing.T) {
	for _, edition := range []string{EditionStandard, EditionEnterprise, "invalid-edition"} {
		t.Run(edition, func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				http.Error(w, "unexpected request", http.StatusInternalServerError)
			}))
			defer server.Close()
			client, err := New(server.URL+"/biz/", "test-user", "test-password")
			if err != nil {
				t.Fatal(err)
			}
			client.Edition = edition
			err = client.DetectEdition(context.Background())
			if edition == "invalid-edition" {
				if !errors.Is(err, ErrInvalidEdition) {
					t.Fatalf("error = %v, want ErrInvalidEdition", err)
				}
			} else if err != nil {
				t.Fatalf("DetectEdition: %v", err)
			}
			if requests.Load() != 0 || client.Edition != edition {
				t.Fatalf("requests = %d, edition = %q", requests.Load(), client.Edition)
			}
		})
	}
}

func TestClientRejectsInvalidEditionBeforeRequests(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		http.Error(w, "unexpected request", http.StatusInternalServerError)
	}))
	defer server.Close()
	client, err := New(server.URL+"/biz/", "test-user", "test-password")
	if err != nil {
		t.Fatal(err)
	}
	client.Edition = "invalid-edition"
	if err := client.Login(context.Background()); !errors.Is(err, ErrInvalidEdition) {
		t.Errorf("Login error = %v, want ErrInvalidEdition", err)
	}
	if _, err := client.FetchAssignedTasks(context.Background()); !errors.Is(err, ErrInvalidEdition) {
		t.Errorf("FetchAssignedTasks error = %v, want ErrInvalidEdition", err)
	}
	if requests.Load() != 0 {
		t.Errorf("requests = %d, want 0", requests.Load())
	}
}

func TestLoginSubmitsVerifiedProtocol(t *testing.T) {
	const password = "test-password"
	const challenge = "123456"
	wantPassword := md5Hex(md5Hex(password) + challenge)

	var challengeRequests atomic.Int32
	var loginRequests atomic.Int32
	var legacyLoginRequests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case isRefreshRandomRequest(r):
			challengeRequests.Add(1)
			if r.Method != http.MethodGet {
				t.Errorf("challenge method = %q, want GET", r.Method)
			}
			fmt.Fprint(w, " \n"+challenge+"\n ")
		case isLoginRequest(r):
			loginRequests.Add(1)
			if r.Method != http.MethodPost {
				t.Errorf("login method = %q, want POST", r.Method)
			}
			if got := r.Header.Get("Content-Type"); got != "application/x-www-form-urlencoded" {
				t.Errorf("Content-Type = %q, want form encoding", got)
			}
			if got, want := r.Header.Get("Referer"), "http://"+r.Host+"/biz/index.php?m=user&f=login"; got != want {
				t.Errorf("Referer = %q, want %q", got, want)
			}
			if err := r.ParseForm(); err != nil {
				t.Errorf("ParseForm: %v", err)
			}
			wantForm := map[string]string{
				"account":          "alice",
				"password":         wantPassword,
				"passwordStrength": "0",
				"referer":          "/biz/",
				"verifyRand":       challenge,
				"keepLogin":        "0",
				"captcha":          "",
			}
			for key, want := range wantForm {
				if got := r.PostForm.Get(key); got != want {
					t.Errorf("form[%q] = %q, want %q", key, got, want)
				}
			}
			if _, ok := r.PostForm["captcha"]; !ok {
				t.Error("captcha field is absent, want an explicitly empty field")
			}
			http.SetCookie(w, &http.Cookie{Name: "zentaosid", Value: "test-session", Path: "/biz/", HttpOnly: true})
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"result":"success","locate":"/biz/"}`)
		case isLegacyLoginRequest(r):
			legacyLoginRequests.Add(1)
			t.Errorf("unexpected legacy login request: %s", r.URL.RequestURI())
			http.NotFound(w, r)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client, err := New(server.URL+"/biz/", " alice ", " "+password+" ")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := client.Login(context.Background()); err != nil {
		t.Fatalf("Login: %v", err)
	}
	if got := challengeRequests.Load(); got != 1 {
		t.Errorf("challenge requests = %d, want 1", got)
	}
	if got := loginRequests.Load(); got != 1 {
		t.Errorf("login requests = %d, want 1", got)
	}
	if got := legacyLoginRequests.Load(); got != 0 {
		t.Errorf("legacy login requests = %d, want 0", got)
	}
}

func TestLoginUsesStaticRandomChallengeEndpoint(t *testing.T) {
	// The legacy AJAX challenge endpoint returns this 132-byte JavaScript login
	// redirect when the browser session is not authenticated.
	if got := len(legacyLoginRedirect); got != 132 {
		t.Fatalf("login redirect fixture length = %d, want 132", got)
	}
	var legacyRequests atomic.Int32
	var challengeRequests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/biz/index.php" && r.URL.Query().Get("m") == "user" && r.URL.Query().Get("f") == "refreshRandom":
			legacyRequests.Add(1)
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, legacyLoginRedirect)
		case isRefreshRandomRequest(r):
			challengeRequests.Add(1)
			fmt.Fprint(w, "123456")
		case isLoginRequest(r):
			writeJSON(t, w, map[string]string{"result": "success", "locate": "/biz/"})
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.RequestURI())
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client, err := New(server.URL+"/biz/", "test-user", "test-password")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := client.Login(context.Background()); err != nil {
		t.Fatalf("Login: %v", err)
	}
	if got := legacyRequests.Load(); got != 0 {
		t.Errorf("legacy index.php challenge requests = %d, want 0", got)
	}
	if got := challengeRequests.Load(); got != 1 {
		t.Errorf("user-refreshRandom.html requests = %d, want 1", got)
	}
}

func TestLoginEndpointFallback(t *testing.T) {
	tests := []struct {
		name        string
		primaryBody string
		legacyBody  string
		wantErr     error
		wantPrimary int32
		wantLegacy  int32
	}{
		{
			name:        "primary JSON success skips legacy",
			primaryBody: `{"result":"success","locate":"/biz/"}`,
			legacyBody:  `{"result":"fail","message":"legacy must not be called"}`,
			wantPrimary: 1,
		},
		{
			name:        "primary JSON fail skips legacy",
			primaryBody: `{"result":"fail","message":"invalid credentials"}`,
			legacyBody:  `{"result":"success"}`,
			wantErr:     ErrLoginFailed,
			wantPrimary: 1,
		},
		{
			name:        "HTML primary falls back to legacy JSON",
			primaryBody: legacyLoginRedirect,
			legacyBody:  `{"result":"success","locate":"/biz/"}`,
			wantPrimary: 1,
			wantLegacy:  1,
		},
		{
			name:        "non JSON responses are incompatible",
			primaryBody: `<html>primary login page</html>`,
			legacyBody:  `<html>legacy login page</html>`,
			wantErr:     ErrInvalidLoginResponse,
			wantPrimary: 1,
			wantLegacy:  1,
		},
		{
			name:        "malformed JSON responses are incompatible",
			primaryBody: `{"result":`,
			legacyBody:  `{"result":`,
			wantErr:     ErrInvalidLoginResponse,
			wantPrimary: 1,
			wantLegacy:  1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var primaryRequests atomic.Int32
			var legacyRequests atomic.Int32
			forms := make(chan string, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case isRefreshRandomRequest(r):
					fmt.Fprint(w, "123456")
				case isLoginRequest(r):
					primaryRequests.Add(1)
					if err := r.ParseForm(); err != nil {
						t.Errorf("ParseForm primary login: %v", err)
					}
					forms <- r.PostForm.Encode()
					http.SetCookie(w, &http.Cookie{Name: "zentaosid", Value: "shared-session", Path: "/biz/", HttpOnly: true})
					if json.Valid([]byte(tt.primaryBody)) {
						w.Header().Set("Content-Type", "application/json")
					} else {
						w.Header().Set("Content-Type", "text/html; charset=utf-8")
					}
					fmt.Fprint(w, tt.primaryBody)
				case isLegacyLoginRequest(r):
					legacyRequests.Add(1)
					if err := r.ParseForm(); err != nil {
						t.Errorf("ParseForm legacy login: %v", err)
					}
					if got, want := r.PostForm.Encode(), <-forms; got != want {
						t.Errorf("legacy form = %q, want primary form %q", got, want)
					}
					cookie, err := r.Cookie("zentaosid")
					if err != nil || cookie.Value != "shared-session" {
						t.Errorf("legacy session cookie = %v, %v; want shared-session", cookie, err)
					}
					w.Header().Set("Content-Type", "application/json")
					fmt.Fprint(w, tt.legacyBody)
				default:
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.RequestURI())
					http.NotFound(w, r)
				}
			}))
			defer server.Close()

			client, err := New(server.URL+"/biz/", "test-user", "test-password")
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			if err := client.Login(context.Background()); !errors.Is(err, tt.wantErr) {
				t.Fatalf("Login error = %v, want %v", err, tt.wantErr)
			}
			if got := primaryRequests.Load(); got != tt.wantPrimary {
				t.Errorf("primary login requests = %d, want %d", got, tt.wantPrimary)
			}
			if got := legacyRequests.Load(); got != tt.wantLegacy {
				t.Errorf("legacy login requests = %d, want %d", got, tt.wantLegacy)
			}
		})
	}
}

func TestFetchAssignedURLsAndCookiePersistence(t *testing.T) {
	tests := []struct {
		name     string
		method   string
		response string
		fetch    func(context.Context, *Client) ([]byte, error)
	}{
		{
			name:     "assigned tasks",
			method:   "task",
			response: "<html><body>assigned tasks</body></html>",
			fetch: func(ctx context.Context, client *Client) ([]byte, error) {
				return client.FetchAssignedTasks(ctx)
			},
		},
		{
			name:     "assigned bugs",
			method:   "bug",
			response: "<html><body>assigned bugs</body></html>",
			fetch: func(ctx context.Context, client *Client) ([]byte, error) {
				return client.FetchAssignedBugs(ctx)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var pageRequests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case isRefreshRandomRequest(r):
					fmt.Fprint(w, "654321")
				case isLoginRequest(r):
					http.SetCookie(w, &http.Cookie{Name: "zentaosid", Value: "persisted-test-session", Path: "/biz/", HttpOnly: true})
					writeJSON(t, w, map[string]string{"result": "success", "locate": "/biz/"})
				case isAssignedRequest(r, tt.method):
					pageRequests.Add(1)
					if r.Method != http.MethodGet {
						t.Errorf("page method = %q, want GET", r.Method)
					}
					if got := r.URL.Query().Get("pageID"); got != "1" {
						t.Errorf("pageID = %q, want 1", got)
					}
					if got := r.URL.Query().Get("recPerPage"); got != "100" {
						t.Errorf("recPerPage = %q, want 100", got)
					}
					cookie, err := r.Cookie("zentaosid")
					if err != nil || cookie.Value != "persisted-test-session" {
						t.Errorf("session cookie = %v, %v; want persisted-test-session", cookie, err)
					}
					w.Header().Set("Content-Type", "text/html; charset=utf-8")
					fmt.Fprint(w, tt.response)
				default:
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			defer server.Close()

			client, err := New(server.URL+"/biz", "test-user", "test-password")
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			if err := client.Login(context.Background()); err != nil {
				t.Fatalf("Login: %v", err)
			}
			body, err := tt.fetch(context.Background(), client)
			if err != nil {
				t.Fatalf("fetch: %v", err)
			}
			if got, want := string(body), tt.response; got != want {
				t.Errorf("body = %q, want %q", got, want)
			}
			if got := pageRequests.Load(); got != 1 {
				t.Errorf("page requests = %d, want 1", got)
			}
		})
	}
}

func TestFetchAssignedPagesUsePaginationQuery(t *testing.T) {
	tests := []struct {
		name   string
		method string
		fetch  func(context.Context, *Client, int, int) ([]byte, error)
	}{
		{
			name:   "tasks",
			method: "task",
			fetch: func(ctx context.Context, client *Client, pageID, recPerPage int) ([]byte, error) {
				return client.FetchAssignedTasksPage(ctx, pageID, recPerPage)
			},
		},
		{
			name:   "bugs",
			method: "bug",
			fetch: func(ctx context.Context, client *Client, pageID, recPerPage int) ([]byte, error) {
				return client.FetchAssignedBugsPage(ctx, pageID, recPerPage)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if !isAssignedRequest(r, tt.method) {
					t.Errorf("unexpected assigned page request: %s", r.URL.RequestURI())
				}
				requests.Add(1)
				if got := r.URL.Query().Get("pageID"); got != "3" {
					t.Errorf("pageID = %q, want 3", got)
				}
				if got := r.URL.Query().Get("recPerPage"); got != "25" {
					t.Errorf("recPerPage = %q, want 25", got)
				}
				fmt.Fprint(w, "page content")
			}))
			defer server.Close()

			client, err := New(server.URL+"/biz/", "test-user", "test-password")
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			body, err := tt.fetch(context.Background(), client, 3, 25)
			if err != nil {
				t.Fatalf("fetch page: %v", err)
			}
			if string(body) != "page content" || requests.Load() != 1 {
				t.Errorf("body = %q, requests = %d", body, requests.Load())
			}
		})
	}
}

func TestFetchAssignedPagesRejectNonPositivePagination(t *testing.T) {
	client, err := New("http://example.com/biz/", "test-user", "test-password")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	for _, values := range [][2]int{{0, 100}, {-1, 100}, {1, 0}, {1, -1}} {
		if body, err := client.FetchAssignedTasksPage(context.Background(), values[0], values[1]); body != nil || !errors.Is(err, ErrInvalidPagination) {
			t.Errorf("tasks page (%d, %d) = %q, %v; want nil, ErrInvalidPagination", values[0], values[1], body, err)
		}
		if body, err := client.FetchAssignedBugsPage(context.Background(), values[0], values[1]); body != nil || !errors.Is(err, ErrInvalidPagination) {
			t.Errorf("bugs page (%d, %d) = %q, %v; want nil, ErrInvalidPagination", values[0], values[1], body, err)
		}
	}
}

func TestAssignedPageRejectsLoginContent(t *testing.T) {
	fixture, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "login.html"))
	if err != nil {
		t.Fatalf("read login fixture: %v", err)
	}
	tests := []struct {
		name string
		body string
	}{
		{name: "sanitized login form", body: string(fixture)},
		{name: "login form without id or login action", body: `<html><form method="post" action="/biz/"><input type="text" name="account"><input type="password" name="password"></form></html>`},
		{name: "pretty login redirect", body: "<html><meta charset='utf-8'/><style>body{background:white}</style><script>self.location='/biz/user-login-L2Jpei8=.html';\n\n</script></html>"},
		{name: "location href redirect", body: `<html><script>window.location.href = "/biz/user-login.html";</script></html>`},
		{name: "location replace redirect", body: `<html><script>window.location.replace('/biz/user-login.html?referer=%2Fbiz%2F');</script></html>`},
		{name: "meta refresh redirect", body: `<html><head><meta http-equiv="refresh" content="0; url=/biz/user-login.html"></head></html>`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if !isAssignedRequest(r, "task") {
					t.Errorf("unexpected assigned page request: %s", r.URL.RequestURI())
				}
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				fmt.Fprint(w, tt.body)
			}))
			defer server.Close()

			client, err := New(server.URL+"/biz/", "test-user", "test-password")
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			body, err := client.FetchAssignedTasks(context.Background())
			if body != nil {
				t.Errorf("body = %q, want nil for a login page", body)
			}
			if !errors.Is(err, ErrSessionExpired) {
				t.Fatalf("error = %v, want ErrSessionExpired", err)
			}
		})
	}
}

func isAssignedRequest(r *http.Request, method string) bool {
	return r.URL.Path == "/biz/index.php" &&
		r.URL.Query().Get("m") == "my" &&
		r.URL.Query().Get("f") == method &&
		r.URL.Query().Get("browseType") == "assignedTo"
}

func isLoginRequest(r *http.Request) bool {
	return r.Method == http.MethodPost && r.URL.Path == "/biz/user-login.html"
}

func isLegacyLoginRequest(r *http.Request) bool {
	return r.Method == http.MethodPost && r.URL.Path == "/biz/index.php" &&
		r.URL.Query().Get("m") == "user" &&
		r.URL.Query().Get("f") == "login"
}

func isRefreshRandomRequest(r *http.Request) bool {
	if r.Method != http.MethodGet {
		return false
	}
	// 企业版走 pretty URL，个人版/开源版走 index.php 查询串；两者都算挑战请求。
	return r.URL.Path == "/biz/user-refreshRandom.html" ||
		(r.URL.Query().Get("m") == "user" && r.URL.Query().Get("f") == "refreshRandom")
}

func md5Hex(value string) string {
	sum := md5.Sum([]byte(value))
	return hex.EncodeToString(sum[:])
}

func TestLoginRandomChallengeValidation(t *testing.T) {
	tests := []struct {
		name                 string
		status               int
		body                 string
		maxResponse          int64
		wantTooLarge         bool
		wantInvalidChallenge bool
	}{
		{name: "empty challenge", status: http.StatusOK, body: " \n\t ", wantInvalidChallenge: true},
		{name: "non numeric challenge", status: http.StatusOK, body: "12ab56", wantInvalidChallenge: true},
		{name: "json is not a plain challenge", status: http.StatusOK, body: `{"verifyRand":123}`, wantInvalidChallenge: true},
		{name: "html login redirect", status: http.StatusOK, body: "<html><script>self.location='/biz/user-login.html';</script></html>", wantInvalidChallenge: true},
		{name: "non 2xx challenge", status: http.StatusServiceUnavailable, body: "sensitive challenge response"},
		{name: "oversized challenge", status: http.StatusOK, body: strings.Repeat("1", 33), maxResponse: 32, wantTooLarge: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var loginRequests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if isLoginRequest(r) {
					loginRequests.Add(1)
					writeJSON(t, w, map[string]string{"result": "success"})
					return
				}
				if !isRefreshRandomRequest(r) {
					t.Errorf("unexpected request %s", r.URL.RequestURI())
				}
				w.WriteHeader(tt.status)
				fmt.Fprint(w, tt.body)
			}))
			defer server.Close()

			client, err := New(server.URL+"/biz/", "test-user", "test-password")
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			if tt.maxResponse > 0 {
				client.MaxResponseBytes = tt.maxResponse
			}
			err = client.Login(context.Background())
			if tt.wantTooLarge {
				if !errors.Is(err, ErrResponseTooLarge) {
					t.Fatalf("error = %v, want ErrResponseTooLarge", err)
				}
			} else if tt.wantInvalidChallenge {
				if !errors.Is(err, ErrInvalidLoginChallenge) {
					t.Fatalf("error = %v, want ErrInvalidLoginChallenge", err)
				}
			} else if err == nil {
				t.Fatal("Login succeeded with an invalid challenge")
			}
			assertErrorOmits(t, err, "test-password", "sensitive challenge response")
			if got := loginRequests.Load(); got != 0 {
				t.Errorf("login requests = %d, want 0", got)
			}
		})
	}
}

func TestLoginPasswordHashCases(t *testing.T) {
	tests := []struct {
		name     string
		password string
	}{
		{name: "simple password", password: "simple-password"},
		{name: "surrounding whitespace is trimmed", password: "  padded-password\t"},
		{name: "utf8 and form punctuation", password: " päss&+word "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			const challenge = "000042"
			trimmed := strings.TrimSpace(tt.password)
			wantHash := md5Hex(md5Hex(trimmed) + challenge)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case isRefreshRandomRequest(r):
					fmt.Fprint(w, challenge)
				case isLoginRequest(r):
					if err := r.ParseForm(); err != nil {
						t.Errorf("ParseForm: %v", err)
					}
					if got := r.PostForm.Get("password"); got != wantHash {
						t.Errorf("password hash = %q, want %q", got, wantHash)
					}
					if got := r.PostForm.Get("account"); got != "test-user" {
						t.Errorf("account = %q, want test-user", got)
					}
					writeJSON(t, w, map[string]string{"result": "success", "locate": "/biz/"})
				default:
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			defer server.Close()

			client, err := New(server.URL+"/biz/", " test-user ", tt.password)
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			if err := client.Login(context.Background()); err != nil {
				t.Fatalf("Login: %v", err)
			}
		})
	}
}

func TestLoginJSONResultHandling(t *testing.T) {
	tests := []struct {
		name                string
		status              int
		body                string
		legacyBody          string
		wantSuccess         bool
		wantLoginFailed     bool
		wantInvalidResponse bool
		wantPrimary         int32
		wantLegacy          int32
	}{
		{name: "success without locate", status: http.StatusOK, body: `{"result":"success"}`, wantSuccess: true, wantPrimary: 1},
		{name: "success locate is not followed", status: http.StatusOK, body: `{"result":"success","locate":"/biz/"}`, wantSuccess: true, wantPrimary: 1},
		{name: "rejected credentials", status: http.StatusOK, body: `{"result":"fail","message":"test-password secret-token full-response-marker"}`, wantLoginFailed: true, wantPrimary: 1},
		{name: "missing result", status: http.StatusOK, body: `{"message":"full-response-marker"}`, wantLoginFailed: true, wantPrimary: 1},
		{name: "malformed json", status: http.StatusOK, body: `{"result":`, legacyBody: `{"result":`, wantInvalidResponse: true, wantPrimary: 1, wantLegacy: 1},
		{name: "html error page", status: http.StatusOK, body: `<html>full-response-marker</html>`, legacyBody: `<html>full-response-marker</html>`, wantInvalidResponse: true, wantPrimary: 1, wantLegacy: 1},
		{name: "non 2xx login", status: http.StatusUnauthorized, body: "full-response-marker", wantPrimary: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var primaryRequests atomic.Int32
			var legacyRequests atomic.Int32
			var unexpectedRequests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case isRefreshRandomRequest(r):
					fmt.Fprint(w, "123456")
				case isLoginRequest(r):
					primaryRequests.Add(1)
					http.SetCookie(w, &http.Cookie{Name: "zentaosid", Value: "secret-cookie", Path: "/biz/", HttpOnly: true})
					w.WriteHeader(tt.status)
					fmt.Fprint(w, tt.body)
				case isLegacyLoginRequest(r):
					legacyRequests.Add(1)
					fmt.Fprint(w, tt.legacyBody)
				case r.URL.Path == "/biz/":
					unexpectedRequests.Add(1)
					fmt.Fprint(w, "dashboard")
				default:
					unexpectedRequests.Add(1)
					http.NotFound(w, r)
				}
			}))
			defer server.Close()

			client, err := New(server.URL+"/biz/", "test-user", "test-password")
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			err = client.Login(context.Background())
			if tt.wantSuccess {
				if err != nil {
					t.Fatalf("Login: %v", err)
				}
			} else {
				if err == nil {
					t.Fatal("Login succeeded, want an error")
				}
				if tt.wantLoginFailed && !errors.Is(err, ErrLoginFailed) {
					t.Errorf("error = %v, want ErrLoginFailed", err)
				}
				if tt.wantInvalidResponse && !errors.Is(err, ErrInvalidLoginResponse) {
					t.Errorf("error = %v, want ErrInvalidLoginResponse", err)
				}
				assertErrorOmits(t, err, "test-password", "secret-cookie", "secret-token", "full-response-marker")
			}
			if got := primaryRequests.Load(); got != tt.wantPrimary {
				t.Errorf("primary login requests = %d, want %d", got, tt.wantPrimary)
			}
			if got := legacyRequests.Load(); got != tt.wantLegacy {
				t.Errorf("legacy login requests = %d, want %d", got, tt.wantLegacy)
			}
			if got := unexpectedRequests.Load(); got != 0 {
				t.Errorf("unexpected follow-up requests = %d, want 0", got)
			}
		})
	}
}

func TestAssignedPageAllowsLoginLinkInData(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{name: "standard login link", body: `<html><body><a href="/biz/user-login.html">login documentation</a><p>assigned task data</p></body></html>`},
		{name: "pretty login link", body: `<html><body><a href="/biz/user-login-L2Jpei8=.html">login documentation</a><p>assigned task data</p></body></html>`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprint(w, tt.body)
			}))
			defer server.Close()

			client, err := New(server.URL+"/biz/", "test-user", "test-password")
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			got, err := client.FetchAssignedBugs(context.Background())
			if err != nil {
				t.Fatalf("FetchAssignedBugs: %v", err)
			}
			if string(got) != tt.body {
				t.Errorf("body = %q, want assigned data", got)
			}
		})
	}
}

func TestFetchAssignedHTTPFailures(t *testing.T) {
	tests := []struct {
		name   string
		status int
		fetch  func(context.Context, *Client) ([]byte, error)
	}{
		{name: "tasks unauthorized", status: http.StatusUnauthorized, fetch: func(ctx context.Context, client *Client) ([]byte, error) { return client.FetchAssignedTasks(ctx) }},
		{name: "tasks server error", status: http.StatusInternalServerError, fetch: func(ctx context.Context, client *Client) ([]byte, error) { return client.FetchAssignedTasks(ctx) }},
		{name: "bugs forbidden", status: http.StatusForbidden, fetch: func(ctx context.Context, client *Client) ([]byte, error) { return client.FetchAssignedBugs(ctx) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tt.status)
				fmt.Fprint(w, "full-response-marker secret-cookie")
			}))
			defer server.Close()

			client, err := New(server.URL+"/biz/", "test-user", "test-password")
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			body, err := tt.fetch(context.Background(), client)
			if body != nil {
				t.Errorf("body = %q, want nil", body)
			}
			if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("HTTP status %d", tt.status)) {
				t.Fatalf("error = %v, want HTTP status %d", err, tt.status)
			}
			assertErrorOmits(t, err, "test-password", "full-response-marker", "secret-cookie")
		})
	}
}

func TestFetchAssignedRejectsOversizedBody(t *testing.T) {
	tests := []struct {
		name  string
		fetch func(context.Context, *Client) ([]byte, error)
	}{
		{name: "tasks", fetch: func(ctx context.Context, client *Client) ([]byte, error) { return client.FetchAssignedTasks(ctx) }},
		{name: "bugs", fetch: func(ctx context.Context, client *Client) ([]byte, error) { return client.FetchAssignedBugs(ctx) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprint(w, strings.Repeat("x", 65))
			}))
			defer server.Close()

			client, err := New(server.URL+"/biz/", "test-user", "test-password")
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			client.MaxResponseBytes = 64
			body, err := tt.fetch(context.Background(), client)
			if body != nil {
				t.Errorf("body length = %d, want nil", len(body))
			}
			if !errors.Is(err, ErrResponseTooLarge) {
				t.Fatalf("error = %v, want ErrResponseTooLarge", err)
			}
		})
	}
}

func TestClientHonorsCanceledContext(t *testing.T) {
	tests := []struct {
		name string
		call func(context.Context, *Client) error
	}{
		{name: "login", call: func(ctx context.Context, client *Client) error { return client.Login(ctx) }},
		{name: "assigned tasks", call: func(ctx context.Context, client *Client) error {
			_, err := client.FetchAssignedTasks(ctx)
			return err
		}},
		{name: "assigned bugs", call: func(ctx context.Context, client *Client) error {
			_, err := client.FetchAssignedBugs(ctx)
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				http.Error(w, "unexpected request", http.StatusInternalServerError)
			}))
			defer server.Close()

			client, err := New(server.URL+"/biz/", "test-user", "test-password")
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			err = tt.call(ctx, client)
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v, want context.Canceled", err)
			}
			if got := requests.Load(); got != 0 {
				t.Errorf("requests = %d, want 0", got)
			}
		})
	}
}

func TestClientCancellationDuringRequest(t *testing.T) {
	started := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
	}))
	defer server.Close()

	client, err := New(server.URL+"/biz/", "test-user", "test-password")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() {
		_, err := client.FetchAssignedTasks(ctx)
		result <- err
	}()
	<-started
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("error = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("request did not stop after context cancellation")
	}
}

func TestClientRequestTimeout(t *testing.T) {
	started := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
	}))
	defer server.Close()

	client, err := New(server.URL+"/biz/", "test-user", "test-password")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	client.RequestTimeout = 25 * time.Millisecond
	result := make(chan error, 1)
	go func() {
		_, err := client.FetchAssignedTasks(context.Background())
		result <- err
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("request did not start")
	}
	select {
	case err := <-result:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("error = %v, want context.DeadlineExceeded", err)
		}
	case <-time.After(time.Second):
		t.Fatal("request did not stop after its timeout")
	}
}

func TestRequestErrorOmitsSensitiveRedirectURL(t *testing.T) {
	const token = "secret-token"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isRefreshRandomRequest(r) {
			http.Redirect(w, r, "/failed?token="+token, http.StatusFound)
			return
		}
		panic(http.ErrAbortHandler)
	}))
	defer server.Close()

	client, err := New(server.URL+"/biz/", "test-user", "test-password")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	err = client.Login(context.Background())
	assertErrorOmits(t, err, "test-password", token)
}

func assertErrorOmits(t *testing.T, err error, secrets ...string) {
	t.Helper()
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, secret := range secrets {
		if secret != "" && strings.Contains(err.Error(), secret) {
			t.Errorf("error contains sensitive value %q: %v", secret, err)
		}
	}
}

func writeJSON(t *testing.T, w http.ResponseWriter, value any) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(value); err != nil {
		t.Errorf("write response: %v", err)
	}
}

// 个人版/开源版没有 user-refreshRandom.html：回退到 index.php 挑战端点后
// 登录必须成功（企业版路由优先，失败不影响）。
func TestLoginFallsBackToLegacyChallengeRoute(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/biz/user-refreshRandom.html":
			http.NotFound(w, r)
		case r.URL.Query().Get("m") == "user" && r.URL.Query().Get("f") == "refreshRandom":
			fmt.Fprint(w, "112233")
		case r.URL.Path == "/biz/user-login.html":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"result":"success","locate":"/biz/"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client, err := New(server.URL+"/biz/", "tester", "secret")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := client.Login(context.Background()); err != nil {
		t.Fatalf("Login: %v", err)
	}
}
