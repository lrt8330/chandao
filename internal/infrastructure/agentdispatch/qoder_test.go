package agentdispatch

import (
	"database/sql"
	"testing"

	_ "modernc.org/sqlite"
)

func TestFindQoderWorkspaceMatchesNormalizedRoot(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE workspaces (name TEXT, root_paths_json TEXT, archived INTEGER, deleted_at TEXT)`); err != nil {
		t.Fatalf("create table: %v", err)
	}
	rows := []struct {
		name, roots, deleted string
		archived             int
	}{
		{"demo", `["E:\\work\\demo"]`, "", 0},
		{"old", `["E:\\work\\demo"]`, "2026-01-01", 0},
		{"archived", `["E:\\work\\demo"]`, "", 1},
	}
	for _, row := range rows {
		if _, err := db.Exec(`INSERT INTO workspaces (name, root_paths_json, archived, deleted_at) VALUES (?, ?, ?, NULLIF(?, ''))`,
			row.name, row.roots, row.archived, row.deleted); err != nil {
			t.Fatalf("insert %s: %v", row.name, err)
		}
	}
	if got := findQoderWorkspace(db, normalizeWorkspacePath(`e:/work/demo/`)); got != "demo" {
		t.Fatalf("workspace = %q, want demo", got)
	}
	if got := findQoderWorkspace(db, normalizeWorkspacePath(`E:\work\other`)); got != "" {
		t.Fatalf("unmatched workspace = %q, want empty", got)
	}
}

func TestNormalizeWorkspacePath(t *testing.T) {
	cases := map[string]string{
		` E:\Work\Demo\ `: `e:\work\demo`,
		`e:/work/demo`:    `e:\work\demo`,
		`""`:              ``,
	}
	for in, want := range cases {
		if got := normalizeWorkspacePath(in); got != want {
			t.Errorf("normalize(%q) = %q, want %q", in, got, want)
		}
	}
}
