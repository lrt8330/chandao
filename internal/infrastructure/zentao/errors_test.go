package zentao

import (
	"errors"
	"strings"
	"testing"

	"chandao/zentaotray/internal/application"
)

// TestParseContextTagsParseFailures 解析失败必须带上 ErrParse，界面才能
// 把它显示成「数据解析异常」而不是「网络异常」。
func TestParseContextTagsParseFailures(t *testing.T) {
	err := parseContext(errors.New("bad html"), "parse assigned %s page %d", "task", 3)
	if !errors.Is(err, ErrParse) {
		t.Fatalf("parseContext() 未带 ErrParse: %v", err)
	}
	if !strings.Contains(err.Error(), "parse assigned task page 3") {
		t.Fatalf("parseContext() 丢失位置信息: %v", err)
	}
}

// TestParseContextDoesNotReTagParseErrors 已经是解析错误时只追加位置，
// 不重复前缀。
func TestParseContextDoesNotReTagParseErrors(t *testing.T) {
	inner := parseContext(errors.New("unknown raw status code"), "row 7")
	outer := parseContext(inner, "parse assigned %s page %d", "bug", 1)
	if got := strings.Count(outer.Error(), ErrParse.Error()); got != 1 {
		t.Fatalf("ErrParse 前缀出现 %d 次: %v", got, outer)
	}
	if !errors.Is(outer, ErrParse) {
		t.Fatalf("包装后丢失 ErrParse: %v", outer)
	}
}

// TestParseContextKeepsClassifiedErrors 会话失效等已分类错误不能被改写成
// 解析错误：否则界面会提示「解析失败」，而实际需要重新登录。
func TestParseContextKeepsClassifiedErrors(t *testing.T) {
	wrapped := parseContext(application.ErrSessionExpired, "parse assigned %s page %d", "task", 1)
	if errors.Is(wrapped, ErrParse) {
		t.Fatalf("会话失效被误标成解析错误: %v", wrapped)
	}
	if !errors.Is(wrapped, application.ErrSessionExpired) {
		t.Fatalf("包装后丢失会话失效类型: %v", wrapped)
	}
}
