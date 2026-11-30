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

func TestEnterprisePaginationUsesPathInfoWithCachedTotal(t *testing.T) {
	client, err := New("http://zentao.example/biz/", "user", "pass")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	client.Edition = EditionEnterprise
	client.totals[domain.ItemStory] = 2273
	got := client.assignedPagePathOrdered("story", "id_desc", 2, 10)
	want := "my-story-type=assignedTo-id_desc-2273-10-2.html"
	if got != want {
		t.Fatalf("enterprise page path = %q, want %q", got, want)
	}
	client.Edition = EditionStandard
	if got := client.assignedPagePathOrdered("story", "id_desc", 2, 10); got == want {
		t.Fatal("standard edition unexpectedly used enterprise path")
	}
}
