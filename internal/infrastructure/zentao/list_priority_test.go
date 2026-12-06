package zentao

import "testing"

// 列表行里的优先级带出来（列表上显示、筛选与排序都用它）：只有 1–4 算，
// 行里没有这个字段、0、超出范围的都当作没有（0）。
func TestParseListRowsKeepsPriority(t *testing.T) {
	page := dtableAssignedPage(4, 100,
		`{"id":28,"title":"紧急","status":"进行中","rawStatus":"doing","pri":1}`,
		`{"id":29,"title":"常规","status":"进行中","rawStatus":"doing","pri":3}`,
		`{"id":30,"title":"行里没有","status":"进行中","rawStatus":"doing"}`,
		`{"id":31,"title":"超出范围","status":"进行中","rawStatus":"doing","pri":9}`,
	)
	items, err := ParseMyWorkTasks([]byte(page), "http://zentao.example/biz/my-work-task.html")
	if err != nil {
		t.Fatalf("ParseMyWorkTasks: %v", err)
	}
	want := []int{1, 3, 0, 0}
	if len(items) != len(want) {
		t.Fatalf("items = %#v, want %d rows", items, len(want))
	}
	for index, item := range items {
		if item.Pri != want[index] {
			t.Fatalf("items[%d].Pri = %d, want %d", index, item.Pri, want[index])
		}
	}
}

// 旧版表格行从优先级单元格（c-pri）里取：数字本身，或带 pri-<数字> 类名的标签。
func TestParseLegacyRowsKeepsPriority(t *testing.T) {
	const body = `<table id='storyList' class="table has-sort-head table-fixed">
<thead><tr><th class="c-id">ID</th><th class='c-pri'>P</th><th class='c-name'>名称</th>
<th class='c-product'>所属产品</th><th class='c-status'>状态</th></tr></thead><tbody>
<tr><td class="c-id">2341</td><td class='c-pri'>2</td>
<td class='c-name'><a href='/biz/story-view-2341.html'>数字写法</a></td>
<td class='c-product'>示例产品</td>
<td class='c-status'><span class='status-story status-active'> 激活</span></td></tr>
<tr><td class="c-id">2342</td><td class='c-pri'><span class="label pri-4">4</span></td>
<td class='c-name'><a href='/biz/story-view-2342.html'>标签写法</a></td>
<td class='c-product'>示例产品</td>
<td class='c-status'><span class='status-story status-active'> 激活</span></td></tr>
<tr><td class="c-id">2343</td><td class='c-pri'></td>
<td class='c-name'><a href='/biz/story-view-2343.html'>没填</a></td>
<td class='c-product'>示例产品</td>
<td class='c-status'><span class='status-story status-active'> 激活</span></td></tr>
</tbody></table>`

	items, err := ParseAssignedStories([]byte(body), assignedStoriesPageURL)
	if err != nil {
		t.Fatalf("ParseAssignedStories: %v", err)
	}
	want := []int{2, 4, 0}
	if len(items) != len(want) {
		t.Fatalf("items = %#v, want %d rows", items, len(want))
	}
	for index, item := range items {
		if item.Pri != want[index] {
			t.Fatalf("items[%d].Pri = %d, want %d", index, item.Pri, want[index])
		}
	}
}
