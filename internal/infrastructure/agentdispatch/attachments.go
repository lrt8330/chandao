// 附件落盘：把详情导出里的同源附件下载到 run 目录，供智能体直接读取。
package agentdispatch

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"chandao/zentaotray/internal/domain"
)

const (
	// 附件数量与单文件上限：防御异常详情页把 run 目录撑爆。
	maxAttachments = 10
	attachmentMax  = int64(20 << 20) // 20 MiB
)

// SaveAttachments 把 detail 里的附件逐个下载到 run 目录的 attachments/
// 子目录（文件名 <序号>-<安全名>）。单个失败不中断，全部失败返回错误。
// 返回成功保存的相对目录与文件清单。
// parent 是应用级 ctx：应用退出时附件下载随之取消，不会在后台拖到 10×30 秒。
func SaveAttachments(parent context.Context, run *Run, detail domain.ItemDetail, fetch func(ctx context.Context, rawURL string) ([]byte, error)) (string, []string, error) {
	if fetch == nil || len(detail.Attachments) == 0 {
		return "", nil, nil
	}
	attachmentsDir := filepath.Join(run.Dir(), "attachments")
	if err := os.MkdirAll(attachmentsDir, 0o755); err != nil {
		return "", nil, fmt.Errorf("创建附件目录失败: %w", err)
	}
	saved := make([]string, 0, len(detail.Attachments))
	var firstErr error
	for index, att := range detail.Attachments {
		if len(saved) >= maxAttachments {
			_ = run.Event(time.Now(), "attachments", fmt.Sprintf("附件超过 %d 个，其余跳过", maxAttachments))
			break
		}
		if strings.TrimSpace(att.URL) == "" {
			continue
		}
		ctx, cancel := context.WithTimeout(parent, 30*time.Second)
		data, err := fetch(ctx, att.URL)
		cancel()
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			_ = run.Event(time.Now(), "attachment-error", fmt.Sprintf("%s: %v", att.Name, err))
			continue
		}
		name := fmt.Sprintf("%02d-%s", index+1, sanitizeFileName(att.Name))
		if strings.TrimSpace(name) == "" || strings.HasSuffix(name, "-") {
			name = fmt.Sprintf("%02d-attachment", index+1)
		}
		path := filepath.Join(attachmentsDir, name)
		if err := os.WriteFile(path, data, 0o644); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		saved = append(saved, name)
		_ = run.Event(time.Now(), "attachment", fmt.Sprintf("已保存 %s（%d 字节）", name, len(data)))
	}
	if len(saved) == 0 && firstErr != nil {
		return attachmentsDir, nil, firstErr
	}
	return attachmentsDir, saved, nil
}

// sanitizeFileName 清理附件名里的路径分隔与非法字符。
func sanitizeFileName(name string) string {
	replacer := strings.NewReplacer(
		"\\", "_", "/", "_", ":", "_", "*", "_", "?", "_", "\"", "_",
		"<", "_", ">", "_", "|", "_",
	)
	cleaned := replacer.Replace(strings.TrimSpace(name))
	for strings.HasPrefix(cleaned, ".") {
		cleaned = strings.TrimPrefix(cleaned, ".")
	}
	return cleaned
}
