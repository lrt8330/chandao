package zentao

import (
	"errors"
	"fmt"

	"chandao/zentaotray/internal/application"
)

// parseContext 给解析失败补充位置信息，并保证错误链里带 ErrParse。
// 调用方因此可以只判断 errors.Is(err, ErrParse)，不必比对错误文本。
//
// 已经带 ErrParse 的错误只追加位置，避免重复前缀；已经分类过的错误（会话
// 失效、快照超限等）同样只加位置——它们的类型比「解析失败」更重要，不能被
// 覆盖成解析错误。
func parseContext(err error, format string, args ...any) error {
	message := fmt.Sprintf(format, args...)
	if errors.Is(err, ErrParse) || isClassified(err) {
		return fmt.Errorf("%s: %w", message, err)
	}
	return fmt.Errorf("%w: %s: %w", ErrParse, message, err)
}

// isClassified 判断错误是否已带明确的类型标签。
func isClassified(err error) bool {
	return errors.Is(err, ErrSessionExpired) ||
		errors.Is(err, application.ErrSessionExpired) ||
		errors.Is(err, ErrSnapshotTooLarge) ||
		errors.Is(err, application.ErrSnapshotTooLarge) ||
		errors.Is(err, ErrIncrementalBudgetExceeded) ||
		errors.Is(err, application.ErrIncrementalBudgetExceeded) ||
		errors.Is(err, ErrResponseTooLarge)
}
