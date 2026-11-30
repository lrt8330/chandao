package agentdispatch

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"
)

// qoderDatabases 返回 Qoder 桌面端可能的会话库路径（国内版优先）。
func qoderDatabases() []string {
	appData := os.Getenv("APPDATA")
	if appData == "" {
		return nil
	}
	return []string{
		filepath.Join(appData, "com.qodercn.app.stable", "main.sqlite"),
		filepath.Join(appData, "Qoder", "main.sqlite"),
	}
}

// qoderWorkspaceForPath 在 Qoder 的 workspaces 表里按根目录找到工作区名。
// 通过只读连接查询；库不存在或没有匹配时返回空串（不算错误）。
func qoderWorkspaceForPath(workdir string) string {
	want := normalizeWorkspacePath(workdir)
	if want == "" {
		return ""
	}
	for _, path := range qoderDatabases() {
		if _, err := os.Stat(path); err != nil {
			continue
		}
		db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?mode=ro&_pragma=busy_timeout(3000)")
		if err != nil {
			continue
		}
		name := findQoderWorkspace(db, want)
		db.Close()
		if name != "" {
			return name
		}
	}
	return ""
}

func findQoderWorkspace(db *sql.DB, want string) string {
	rows, err := db.Query("SELECT name, root_paths_json FROM workspaces WHERE archived = 0 AND deleted_at IS NULL")
	if err != nil {
		return ""
	}
	defer rows.Close()
	for rows.Next() {
		var name, roots string
		if err := rows.Scan(&name, &roots); err != nil {
			continue
		}
		var paths []string
		if json.Unmarshal([]byte(roots), &paths) != nil {
			continue
		}
		for _, root := range paths {
			if normalizeWorkspacePath(root) == want {
				return name
			}
		}
	}
	return ""
}

// normalizeWorkspacePath 统一大小写与分隔符，便于比较 Windows 路径。
func normalizeWorkspacePath(path string) string {
	path = strings.TrimSpace(strings.Trim(path, `"`))
	if path == "" {
		return ""
	}
	path = strings.ReplaceAll(path, "/", `\`)
	path = strings.TrimRight(path, `\`)
	return strings.ToLower(path)
}
