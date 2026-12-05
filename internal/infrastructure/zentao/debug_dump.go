// 调试转储：排障时把没能解析的页面原样存盘，供离线对照解析器。
package zentao

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// DebugDumpEnv 是调试转储目录的环境变量名；为空（默认）时什么都不写。
//
// 转储的页面含真实业务数据，只应指向本机临时目录，用完即删，不要提交入库。
const DebugDumpEnv = "CHANDAO_DEBUG_DUMP"

var debugDumpLabelPattern = regexp.MustCompile(`[^a-zA-Z0-9._-]+`)

// dumpUnparsedPage 在开启调试转储时保存一张解析失败的页面，返回存盘路径；
// 未开启或写盘失败时返回空串，绝不影响原有的报错流程。
func dumpUnparsedPage(label string, body []byte) string {
	dir := strings.TrimSpace(os.Getenv(DebugDumpEnv))
	if dir == "" || len(body) == 0 {
		return ""
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return ""
	}
	name := fmt.Sprintf("%s-%s.html", debugDumpLabelPattern.ReplaceAllString(label, "-"), time.Now().Format("20060102-150405.000"))
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, body, 0o600); err != nil {
		return ""
	}
	return path
}

// noteDumpedPage 给错误补上转储位置；没有转储时原样返回。
func noteDumpedPage(err error, label string, body []byte) error {
	if err == nil {
		return nil
	}
	if path := dumpUnparsedPage(label, body); path != "" {
		return fmt.Errorf("%w（页面已转存 %s）", err, path)
	}
	return err
}
