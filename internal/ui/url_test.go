package ui

import "testing"

func TestSingleViewLinkAddsClassicDetailHash(t *testing.T) {
	tests := []struct {
		in, want string
	}{
		{"http://zentao/biz/story-view-1.html", "http://zentao/biz/story-view-1.html#_single"},
		{"http://zentao/biz/story-view-1.html#_single", "http://zentao/biz/story-view-1.html#_single"},
		{"https://example.com/item", "https://example.com/item"},
	}
	for _, tt := range tests {
		if got := singleViewLink(tt.in); got != tt.want {
			t.Errorf("singleViewLink(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}
