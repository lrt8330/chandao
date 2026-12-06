package zentao

import (
	"html"
	"slices"
	"strings"
	"testing"

	"chandao/zentaotray/internal/domain"
)

// taskViewLinked22 是 22.7 任务详情页的骨架（取自实机）：正文里是描述、相关
// 研发需求卡片（里面嵌着需求自己的小节和附件）、子任务表（行数据在 dtable 的
// 组件配置里）、附件；侧栏是「基本信息 / 任务的一生」「工时信息 / 其他相关」。
const taskViewLinked22 = `<!DOCTYPE html><html><body><div id="mainContent">
<div class="entity-title" zui-key="title"><span class="label label-id">28</span><span class="entity-title-text" title="实机回归任务">实机回归任务</span></div>
<div class="detail-body" zui-key="body">
<div class="detail-main flex-auto col gap-2 min-w-0">
<div class="detail-sections canvas" zui-key="main">
<div class="detail-section" zui-key="任务描述"><div class="detail-section-title"><span class="text-md py-1 font-bold">任务描述</span></div><div class="detail-section-content py-1 legendDesc"><div class="article legendDesc"><p>任务正文</p></div></div></div>
<div class="detail-section" zui-key="相关研发需求"><div class="detail-section-title"><span class="text-md py-1 font-bold">相关研发需求</span></div><div class="detail-section-content py-1"><div class="detail-card panel rounded">
<div class="detail-card-header panel-heading"><div class="entity-title"><a class="entity-title-link" href="/biz/index.php?m=story&amp;f=view&amp;storyID=9">实机回归需求</a></div></div>
<div class="detail-section"><h2 class="detail-section-title">[需求描述]</h2><div class="detail-section-content"><div class="article"><p>需求正文</p></div></div></div>
<div class="detail-section"><h2 class="detail-section-title">[需求附件]</h2><div class="detail-section-content"><ul class="files-list"><li><a href="/biz/index.php?m=file&amp;f=download&amp;fileID=5&amp;zentaosid=abc">需求的附件.txt <span class="text-gray">(1 KB)</span></a></li></ul></div></div>
</div></div></div>
<div class="detail-section" zui-key="子任务"><div class="detail-section-title"><span class="text-md py-1 font-bold">子任务</span></div><div class="detail-section-content py-1"><div zui-create zui-create-dtable="{&quot;data&quot;:[{&quot;id&quot;:29,&quot;name&quot;:&quot;子任务甲&quot;,&quot;status&quot;:&quot;doing&quot;,&quot;assignedTo&quot;:&quot;productManager&quot;,&quot;assignedToRealName&quot;:&quot;产品经理&quot;},{&quot;id&quot;:30,&quot;name&quot;:&quot;子任务乙&quot;,&quot;status&quot;:&quot;wait&quot;}],&quot;cols&quot;:[{&quot;title&quot;:&quot;任务名称&quot;,&quot;type&quot;:&quot;nestedTitle&quot;,&quot;link&quot;:{&quot;url&quot;:&quot;/biz/index.php?m=task&amp;f=view&amp;taskID={id}&quot;},&quot;name&quot;:&quot;name&quot;},{&quot;title&quot;:&quot;状态&quot;,&quot;type&quot;:&quot;status&quot;,&quot;statusMap&quot;:{&quot;doing&quot;:&quot;进行中&quot;,&quot;wait&quot;:&quot;未开始&quot;},&quot;name&quot;:&quot;status&quot;}]}"></div></div></div>
<div class="detail-section"><div class="detail-section-content py-1"><div class="section files pt-4 canvas"><ul class="files-list"><li class="file"><a href="/biz/index.php?m=file&amp;f=download&amp;fileID=6&amp;zentaosid=abc">操作附件.txt <span class="text-gray">(48B)</span></a></li></ul></div></div></div>
</div>
</div>
<div class="detail-side flex-none" zui-key="side">
<div class="tabs canvas" data-group="basic" zui-key="basic"><div class="tabs-header"><ul class="tabs-nav">
<li class="nav-item" data-key="t1"><a href="#t1"><span>基本信息</span></a></li>
<li class="nav-item" data-key="t2"><a href="#t2"><span>任务的一生</span></a></li></ul>
<div class="tab-content">
<div class="tab-pane active" id="t1"><div class="datalist task-basic-info">
<div class="datalist-item"><div class="datalist-item-label" title="所属执行"><span class="text">所属执行</span></div><div class="datalist-item-content"><a href="/biz/index.php?m=execution&amp;f=view&amp;executionID=3">企业网站第一期</a></div></div>
<div class="datalist-item"><div class="datalist-item-label" title="任务状态"><span class="text">任务状态</span></div><div class="datalist-item-content"><span class="status-doing">进行中</span></div></div>
<div class="datalist-item"><div class="datalist-item-label" title="优先级"><span class="text">优先级</span></div><div class="datalist-item-content"><span class="pri-3">3</span></div></div>
<div class="datalist-item"><div class="datalist-item-label" title="来源Bug"><span class="text">来源Bug</span></div><div class="datalist-item-content"><a href="/biz/index.php?m=bug&amp;f=view&amp;bugID={id}"></a></div></div>
<div class="datalist-item"><div class="datalist-item-label" title="抄送给"><span class="text">抄送给</span></div><div class="datalist-item-content"></div></div>
</div></div>
<div class="tab-pane" id="t2"><div class="datalist task-life-info"><div class="datalist-item"><div class="datalist-item-label" title="由谁创建"><span class="text">由谁创建</span></div><div class="datalist-item-content">产品经理 于 2026-12-06</div></div></div></div>
</div></div>
<div class="tabs canvas" data-group="related" zui-key="related"><div class="tabs-header"><ul class="tabs-nav">
<li class="nav-item" data-key="t3"><a href="#t3"><span>工时信息</span></a></li>
<li class="nav-item" data-key="t4"><a href="#t4"><span>其他相关</span></a></li></ul>
<div class="tab-content">
<div class="tab-pane active" id="t3"><div class="datalist task-effort-info">
<div class="datalist-item"><div class="datalist-item-label" title="最初预计"><span class="text">最初预计</span></div><div class="datalist-item-content">1 h</div></div>
<div class="datalist-item"><div class="datalist-item-label" title="总计消耗"><span class="text">总计消耗</span></div><div class="datalist-item-content">3.5 h</div></div>
<div class="datalist-item"><div class="datalist-item-label" title="截止日期"><span class="text">截止日期</span></div><div class="datalist-item-content deadline-text"></div></div>
</div></div>
<div class="tab-pane" id="t4"><div zui-create zui-create-nestedList="{&quot;items&quot;:[{&quot;title&quot;:&quot;相关合并请求&quot;,&quot;items&quot;:[],&quot;content&quot;:{&quot;html&quot;:&quot;&lt;span class='label'&gt;0&lt;/span&gt;&quot;}},{&quot;title&quot;:&quot;相关Bug&quot;,&quot;items&quot;:[{&quot;title&quot;:&quot;关联的缺陷&quot;,&quot;url&quot;:&quot;/biz/index.php?m=bug&amp;f=view&amp;bugID=312132&quot;,&quot;content&quot;:{&quot;html&quot;:&quot;&lt;span class='status-active'&gt;激活&lt;/span&gt;&quot;}}],&quot;content&quot;:{&quot;html&quot;:&quot;&lt;span class='label'&gt;1&lt;/span&gt;&quot;}}]}"></div></div>
</div></div>
</div></div></div></body></html>`

const detailPage = "https://zentao.example/biz/index.php?m=task&f=view&taskID=28"

func sectionTitles(sections []domain.DetailSection) []string {
	var titles []string
	for _, section := range sections {
		titles = append(titles, section.Title)
	}
	return titles
}

func sectionOf(sections []domain.DetailSection, title string) *domain.DetailSection {
	for index := range sections {
		if sections[index].Title == title {
			return &sections[index]
		}
	}
	return nil
}

func fieldOf(section *domain.DetailSection, label string) domain.DetailField {
	if section == nil {
		return domain.DetailField{}
	}
	for _, field := range section.Fields {
		if field.Label == label {
			return field
		}
	}
	return domain.DetailField{}
}

// 22.7 的任务详情页读成分组：正文的相关研发需求与子任务、侧栏四个页签的字段
// 与相关列表；相关记录卡片里嵌着的需求附件不算这个任务的。
func TestParseItemDetailReads227Sections(t *testing.T) {
	detail, err := ParseItemDetail([]byte(taskViewLinked22), detailPage, domain.ItemTask, "28")
	if err != nil {
		t.Fatalf("ParseItemDetail: %v", err)
	}
	want := []string{"相关研发需求", "子任务", "基本信息", "任务的一生", "工时信息", "相关合并请求", "相关Bug"}
	if got := sectionTitles(detail.Sections); !slices.Equal(got, want) {
		t.Fatalf("sections = %v, want %v", got, want)
	}
	if !strings.Contains(detail.Main, "任务正文") {
		t.Fatalf("the description left Main: %q", detail.Main)
	}

	story := sectionOf(detail.Sections, "相关研发需求")
	if len(story.Links) != 1 || story.Links[0] != (domain.DetailLink{Label: "实机回归需求",
		URL: "https://zentao.example/biz/index.php?f=view&m=story&storyID=9", Kind: "story", ID: "9"}) {
		t.Fatalf("相关研发需求 = %+v", story.Links)
	}

	// 子任务表：行在 dtable 的配置里，状态按表头的状态表翻成中文。
	children := sectionOf(detail.Sections, "子任务").Links
	if len(children) != 2 {
		t.Fatalf("子任务 = %+v", children)
	}
	if children[0].Label != "子任务甲" || children[0].Kind != "task" || children[0].ID != "29" || children[0].Meta != "进行中 · 产品经理" ||
		children[0].URL != "https://zentao.example/biz/index.php?f=view&m=task&taskID=29" {
		t.Fatalf("子任务[0] = %+v", children[0])
	}
	if children[1].Label != "子任务乙" || children[1].Meta != "未开始" {
		t.Fatalf("子任务[1] = %+v", children[1])
	}

	basic := sectionOf(detail.Sections, "基本信息")
	if got := len(basic.Fields); got != 5 {
		t.Fatalf("基本信息 has %d fields, want 5 (empty ones stay)", got)
	}
	if got := fieldOf(basic, "所属执行"); got != (domain.DetailField{Label: "所属执行", Value: "企业网站第一期",
		URL: "https://zentao.example/biz/index.php?executionID=3&f=view&m=execution"}) {
		t.Fatalf("所属执行 = %+v", got)
	}
	if got := fieldOf(basic, "任务状态"); got.Value != "进行中" || got.URL != "" {
		t.Fatalf("任务状态 = %+v", got)
	}
	if got := fieldOf(basic, "优先级"); got.Value != "3" {
		t.Fatalf("优先级 = %+v", got)
	}
	// 没填的「来源Bug」只有一个 {id} 占位的空链接：不算地址。
	if got := fieldOf(basic, "来源Bug"); got.Value != "" || got.URL != "" {
		t.Fatalf("来源Bug = %+v", got)
	}

	if got := fieldOf(sectionOf(detail.Sections, "任务的一生"), "由谁创建").Value; got != "产品经理 于 2026-12-06" {
		t.Fatalf("由谁创建 = %q", got)
	}
	effort := sectionOf(detail.Sections, "工时信息")
	if got := fieldOf(effort, "最初预计").Value; got != "1 h" {
		t.Fatalf("最初预计 = %q", got)
	}
	if got := fieldOf(effort, "截止日期"); got.Value != "" {
		t.Fatalf("截止日期 = %+v, want empty", got)
	}

	// 相关列表：空的分组带着条数 0，有记录的带着条目与它的状态。
	if group := sectionOf(detail.Sections, "相关合并请求"); !group.Counted || group.Count != 0 || len(group.Links) != 0 {
		t.Fatalf("相关合并请求 = %+v", group)
	}
	bugs := sectionOf(detail.Sections, "相关Bug")
	if !bugs.Counted || bugs.Count != 1 || len(bugs.Links) != 1 || bugs.Links[0] != (domain.DetailLink{Label: "关联的缺陷", Meta: "激活",
		URL: "https://zentao.example/biz/index.php?bugID=312132&f=view&m=bug", Kind: "bug", ID: "312132"}) {
		t.Fatalf("相关Bug = %+v", bugs)
	}

	// 附件：只算任务自己的，名字与大小分开，会话参数去掉。
	if len(detail.Attachments) != 1 {
		t.Fatalf("attachments = %+v", detail.Attachments)
	}
	if got := detail.Attachments[0]; got.Name != "操作附件.txt" || got.Size != "48B" || got.URL != "https://zentao.example/biz/index.php?f=download&fileID=6&m=file" {
		t.Fatalf("attachment = %+v", got)
	}
	if detail.Title != "实机回归任务" {
		t.Fatalf("title = %q", detail.Title)
	}
}

// 子任务的标题是「父任务 / 自己的标题」：父任务是一个链接，读成「父任务」这
// 一组。普通事项带链接的标题指向它自己，不算父任务。
func TestParseItemDetailReadsParentLink(t *testing.T) {
	const child = `<!DOCTYPE html><html><body><div id="mainContent">
<div class="entity-title" zui-key="title"><span class="label label-id">29</span><span class="label">子</span>
<div class="entity-title"><a class="entity-title-link" href="/biz/index.php?m=task&amp;f=view&amp;taskID=28" title="实机回归任务">实机回归任务</a></div>
<span class="entity-title-joiner">/</span><span class="entity-title-text" title="子任务甲">子任务甲</span></div>
<div class="detail-main" zui-key="main"><div class="detail-sections" zui-key="main"><div class="detail-section" zui-key="任务描述"><div class="detail-section-content legendDesc"><div class="article legendDesc">正文</div></div></div></div></div>
</div></body></html>`
	detail, err := ParseItemDetail([]byte(child), "https://zentao.example/biz/index.php?m=task&f=view&taskID=29", domain.ItemTask, "29")
	if err != nil {
		t.Fatalf("ParseItemDetail: %v", err)
	}
	parent := sectionOf(detail.Sections, "父任务")
	if parent == nil || len(parent.Links) != 1 || parent.Links[0].Kind != "task" || parent.Links[0].ID != "28" || parent.Links[0].Label != "实机回归任务" {
		t.Fatalf("父任务 = %+v, sections = %v", parent, sectionTitles(detail.Sections))
	}
	if detail.Title != "子任务甲" {
		t.Fatalf("title = %q, want the child's own title", detail.Title)
	}

	const selfLinked = `<html><body><div id="mainContent"><div class="entity-title" zui-key="title">
<a class="entity-title-link" href="/biz/index.php?m=story&amp;f=view&amp;storyID=9">带链接的标题</a></div></div></body></html>`
	detail, err = ParseItemDetail([]byte(selfLinked), "https://zentao.example/biz/index.php?m=story&f=view&storyID=9", domain.ItemStory, "9")
	if err != nil {
		t.Fatalf("ParseItemDetail: %v", err)
	}
	if sectionOf(detail.Sections, "父需求") != nil {
		t.Fatalf("a title link to the item itself became a parent: %v", sectionTitles(detail.Sections))
	}
}

// Bug 的详情页：侧栏「基本信息」「Bug的一生」「项目/研发需求/任务」是字段，
// 「其他相关」是相关列表。
func TestParseItemDetailReadsBugSections(t *testing.T) {
	const bug = `<!DOCTYPE html><html><body><div id="mainContent"><div class="detail-main" zui-key="main">
<div class="detail-sections" zui-key="main"><div class="detail-section" zui-key="重现步骤"><div class="detail-section-content legendDesc"><div class="article legendDesc"><p>重现步骤</p></div></div></div></div></div>
<div class="detail-side" zui-key="side"><div class="tabs" data-group="basic" zui-key="basic"><ul class="tabs-nav">
<li class="nav-item" data-key="b1"><a href="#b1"><span>基本信息</span></a></li><li class="nav-item" data-key="b2"><a href="#b2"><span>Bug的一生</span></a></li></ul>
<div class="tab-content">
<div class="tab-pane active" id="b1"><div class="datalist bug-basic-info">
<div class="datalist-item"><div class="datalist-item-label" title="Bug状态"><span class="text">Bug状态</span></div><div class="datalist-item-content"><span class="status-active">激活</span></div></div>
<div class="datalist-item"><div class="datalist-item-label" title="截止日期"><span class="text">截止日期</span></div><div class="datalist-item-content deadline-text"></div></div>
<div class="datalist-item"><div class="datalist-item-label" title="优先级"><span class="text">优先级</span></div><div class="datalist-item-content"><span class="pri-1">1</span></div></div>
</div></div>
<div class="tab-pane" id="b2"><div class="datalist bug-life-info"><div class="datalist-item"><div class="datalist-item-label" title="由谁解决"><span class="text">由谁解决</span></div><div class="datalist-item-content"></div></div></div></div>
</div></div>
<div class="tabs" data-group="related" zui-key="related"><ul class="tabs-nav">
<li class="nav-item" data-key="b3"><a href="#b3"><span>项目/研发需求/任务</span></a></li><li class="nav-item" data-key="b4"><a href="#b4"><span>其他相关</span></a></li></ul>
<div class="tab-content">
<div class="tab-pane active" id="b3"><div class="datalist bug-related-info">
<div class="datalist-item"><div class="datalist-item-label" title="相关需求"><span class="text">相关需求</span></div><div class="datalist-item-content"><a href="/biz/index.php?m=story&amp;f=view&amp;storyID=9&amp;version=1">实机回归需求</a></div></div>
<div class="datalist-item"><div class="datalist-item-label" title="相关任务"><span class="text">相关任务</span></div><div class="datalist-item-content"></div></div>
</div></div>
<div class="tab-pane" id="b4"><div zui-create zui-create-nestedList="{&quot;items&quot;:[{&quot;title&quot;:&quot;转任务&quot;,&quot;items&quot;:[],&quot;content&quot;:{&quot;html&quot;:&quot;<span>0</span>&quot;}}]}"></div></div>
</div></div></div></div></body></html>`
	detail, err := ParseItemDetail([]byte(bug), "https://zentao.example/biz/index.php?m=bug&f=view&bugID=312132", domain.ItemBug, "312132")
	if err != nil {
		t.Fatalf("ParseItemDetail: %v", err)
	}
	want := []string{"基本信息", "Bug的一生", "项目/研发需求/任务", "转任务"}
	if got := sectionTitles(detail.Sections); !slices.Equal(got, want) {
		t.Fatalf("sections = %v, want %v", got, want)
	}
	if got := fieldOf(sectionOf(detail.Sections, "基本信息"), "优先级").Value; got != "1" {
		t.Fatalf("优先级 = %q", got)
	}
	related := fieldOf(sectionOf(detail.Sections, "项目/研发需求/任务"), "相关需求")
	if related.Value != "实机回归需求" || related.URL != "https://zentao.example/biz/index.php?f=view&m=story&storyID=9&version=1" {
		t.Fatalf("相关需求 = %+v", related)
	}
	if group := sectionOf(detail.Sections, "转任务"); !group.Counted || group.Count != 0 || len(group.Links) != 0 {
		t.Fatalf("转任务 = %+v", group)
	}
	if detail.Status != "active" {
		t.Fatalf("status = %q", detail.Status)
	}
}

// 旧版禅道的详情页没有这些结构：分组为空，Main、Side 照旧。
func TestParseItemDetailWithoutSections(t *testing.T) {
	const legacy = `<html><body><div id="mainContent"><div class="detail-main"><p>旧版正文</p></div><div class="detail-side">所属产品 示例产品</div></div></body></html>`
	detail, err := ParseItemDetail([]byte(legacy), "https://zentao.example/biz/bug-view-312130.html", domain.ItemBug, "312130")
	if err != nil {
		t.Fatalf("ParseItemDetail: %v", err)
	}
	if len(detail.Sections) != 0 {
		t.Fatalf("sections = %v, want none", sectionTitles(detail.Sections))
	}
	if !strings.Contains(detail.Main, "旧版正文") || !strings.Contains(detail.Side, "示例产品") {
		t.Fatalf("main = %q, side = %q", detail.Main, detail.Side)
	}
}

// objectReference 认地址指向的对象：查询串与伪静态两种写法都认，不是详情页
// 的地址（下载、编辑、首页）认不出。
func TestObjectReference(t *testing.T) {
	for _, tc := range []struct{ raw, kind, id string }{
		{"https://zentao.example/biz/index.php?m=task&f=view&taskID=28", "task", "28"},
		{"https://zentao.example/biz/index.php?m=story&f=view&storyID=9&version=1", "story", "9"},
		{"https://zentao.example/biz/bug-view-312132.html", "bug", "312132"},
		{"https://zentao.example/biz/index.php?m=execution&f=view&executionID=3", "execution", "3"},
		{"https://zentao.example/biz/index.php?m=file&f=download&fileID=6", "", ""},
		{"https://zentao.example/biz/index.php?m=task&f=edit&taskID=28", "", ""},
		{"https://zentao.example/biz/index.php?m=task&f=view&taskID={id}", "", ""},
		{"https://zentao.example/biz/index.php?m=task&f=view&taskID=28x", "", ""},
		{"", "", ""},
		{"/biz/task-view-28.html", "task", "28"},
	} {
		kind, id := objectReference(tc.raw)
		if kind != tc.kind || id != tc.id {
			t.Errorf("objectReference(%q) = %q, %q, want %q, %q", tc.raw, kind, id, tc.kind, tc.id)
		}
	}
}

// 工时明细：禅道 22.7 只在历史记录里带着「记录工时」——每条读成时间、登记人、
// 耗时与工作内容，从旧到新；别的操作记录不算。
func TestParseItemDetailCollectsWorkhours(t *testing.T) {
	config := `{"objectID":28,"objectType":"task","actions":[
		{"id":405,"action":"started","content":"2026-12-06 03:01:00, 由 <strong>产品经理</strong> 启动。"},
		{"id":407,"action":"recordworkhour","comment":"<p>实机回归：记录工时</p>","content":"2026-12-06 03:04:34, 由 <strong>产品经理</strong> 记录工时，消耗 <strong>0.5</strong> 小时。"},
		{"id":445,"action":"recordworkhour","comment":"","content":"2026-12-06 03:10:25, 由 <strong>产品经理</strong> 记录工时，消耗 <strong>2</strong> 小时。"},
		{"id":446,"action":"recordworkhour","comment":"&lt;p&gt;又转义了一层的备注&lt;/p&gt;","content":"2026-12-06 03:12:00, 由 <strong>产品经理</strong> 记录工时，消耗 <strong>1.5</strong> 小时。"}
	]}`
	body := `<div id="mainContent"><div class="detail-main"><p>正文</p></div><div zui-create-historyPanel="` + html.EscapeString(config) + `"></div></div>`
	detail, err := ParseItemDetail([]byte(body), detailPage, domain.ItemTask, "28")
	if err != nil {
		t.Fatalf("ParseItemDetail: %v", err)
	}
	want := []domain.WorkhourEntry{
		{Date: "2026-12-06 03:04:34", Account: "产品经理", Hours: "0.5", Work: "实机回归：记录工时"},
		{Date: "2026-12-06 03:10:25", Account: "产品经理", Hours: "2", Work: ""},
		// 工作内容被禅道多转义了一层：还原成纯文字。
		{Date: "2026-12-06 03:12:00", Account: "产品经理", Hours: "1.5", Work: "又转义了一层的备注"},
	}
	if !slices.Equal(detail.Workhours, want) {
		t.Fatalf("workhours = %#v, want %#v", detail.Workhours, want)
	}
}
