package zentao

import (
	"testing"

	"chandao/zentaotray/internal/domain"
)

func TestAPIItemURLUsesDirectViewPages(t *testing.T) {
	tests := []struct {
		kind domain.ItemType
		id   string
		want string
	}{
		{domain.ItemTask, "12", "http://zentao.example/biz/task-view-12.html"},
		{domain.ItemBug, "34", "http://zentao.example/biz/bug-view-34.html"},
		{domain.ItemStory, "2340", "http://zentao.example/biz/story-view-2340.html"},
	}
	for _, tt := range tests {
		if got := apiItemURL("http://zentao.example/biz/", tt.kind, tt.id); got != tt.want {
			t.Errorf("apiItemURL(%s,%s) = %q, want %q", tt.kind, tt.id, got, tt.want)
		}
	}
}
