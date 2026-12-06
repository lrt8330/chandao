package zentao

import (
	"errors"
	"html"
	"strconv"
	"strings"
	"testing"

	"chandao/zentaotray/internal/domain"
)

// inlineDashboardPage 是旧版地盘页：欢迎总览与项目列表直接写在页面里。
const inlineDashboardPage = `<html><body>
<div class='dashboard' id='dashboard'>
  <div class='panel block-welcome'>
    <div class='table-row'>
      <div class='col col-left hide-in-sm'><h4>示例用户，中午好！</h4>
        <span class='progress-num'><strong>待处理 已完成0%</strong></span></div>
      <div class='col col-right'>
        <h4><small class='text-muted'>2026年11月30日</small> 今天剩余工作总计</h4>
        <div class='row tiles'>
          <div class='col tile'><div class='tile-title'>我的任务</div><div class='tile-amount'><a href='/biz/my-work-task.html'>1</a></div>
            <div class='tile-info'><span class='label label-danger label-outline'>已延期 1</span></div></div>
          <div class='col tile'><div class='tile-title'>我的BUG</div><div class='tile-amount'>0</div></div>
          <div class='col tile'><div class='tile-title'>我的研发需求</div><div class='tile-amount'><a href='/biz/my-work-story.html'>2</a></div></div>
        </div>
      </div>
    </div>
  </div>
  <div class='panel block-project'>
    <table class='table block-programs'>
      <thead><tr><th class='c-name'>项目名称</th><th class='c-user'>负责人</th><th class='c-status'>状态</th>
      <th class='c-number'>人数</th><th class='c-number'>总计消耗</th><th class='c-budget'>预算</th>
      <th class='c-number'>剩余需求</th><th class='c-number'>剩余任务</th><th class='c-number'>剩余Bug</th></tr></thead>
      <tbody><tr>
        <td title='示例项目'><a href='/biz/project-index-1042.html'>示例项目</a></td>
        <td title='负责人'>负责人</td><td class='c-status'><span class='status-program status-doing'>进行中</span></td>
        <td class='text-center'>16</td><td class='text-right'>0h</td><td class='text-right'>待定</td>
        <td class='text-center'>1</td><td class='text-center'>3</td><td class='text-center'>0</td>
      </tr></tbody>
    </table>
  </div>
</div></body></html>`

func TestParseMyDashboardSummaryAndProjects(t *testing.T) {
	dashboard, err := ParseMyDashboard([]byte(inlineDashboardPage))
	if err != nil {
		t.Fatalf("ParseMyDashboard: %v", err)
	}
	if dashboard.Greeting != "示例用户，中午好！" || dashboard.Date != "2026年11月30日" {
		t.Fatalf("welcome = %#v", dashboard)
	}
	if dashboard.TaskCount != 1 || dashboard.BugCount != 0 || dashboard.StoryCount != 2 {
		t.Fatalf("counts = %#v", dashboard)
	}
	if dashboard.Overdue != 1 || !dashboard.OverdueKnown {
		t.Fatalf("overdue = %d, known = %v", dashboard.Overdue, dashboard.OverdueKnown)
	}
	if len(dashboard.Projects) != 1 {
		t.Fatalf("projects = %#v", dashboard.Projects)
	}
	project := dashboard.Projects[0]
	if project.Name != "示例项目" || project.Owner != "负责人" || project.Status != "进行中" ||
		project.People != "16" || project.Consumed != "0h" ||
		project.RemainingStory != 1 || project.RemainingTask != 3 || project.RemainingBug != 0 {
		t.Fatalf("project = %#v", project)
	}
}

func TestParseMyDashboardRejectsUnrelatedPage(t *testing.T) {
	if _, err := ParseMyDashboard([]byte(`<html><body><main>首页</main></body></html>`)); err == nil {
		t.Fatal("unrelated page parsed as dashboard")
	}
}

// 旧版欢迎总览的「已延期 N」只在 N 大于 0 时才显示，任务、Bug 各一条：数量
// 相加；一条都没有就是 0（已知），不是数不出来。
func TestParseMyDashboardSumsDelayedLabels(t *testing.T) {
	page := strings.Replace(inlineDashboardPage, `<div class='tile-amount'>0</div>`,
		`<div class='tile-amount'>2</div><div class='tile-info'><span class='label label-danger label-outline'>已延期 3</span></div>`, 1)
	dashboard, err := ParseMyDashboard([]byte(page))
	if err != nil {
		t.Fatalf("ParseMyDashboard: %v", err)
	}
	if dashboard.Overdue != 4 || !dashboard.OverdueKnown || dashboard.BugCount != 2 {
		t.Fatalf("overdue = %d, known = %v, bugs = %d, want task 1 + bug 3 = 4", dashboard.Overdue, dashboard.OverdueKnown, dashboard.BugCount)
	}

	page = strings.Replace(inlineDashboardPage,
		`<div class='tile-info'><span class='label label-danger label-outline'>已延期 1</span></div>`, "", 1)
	dashboard, err = ParseMyDashboard([]byte(page))
	if err != nil {
		t.Fatalf("ParseMyDashboard: %v", err)
	}
	if dashboard.Overdue != 0 || !dashboard.OverdueKnown {
		t.Fatalf("overdue = %d, known = %v, want a known 0 when the page shows no label", dashboard.Overdue, dashboard.OverdueKnown)
	}
}

// welcomeBlock22 是 22.7「欢迎总览」区块的骨架（取自实机页面，去掉头部导航
// 与样式）。NUMBERS 处是「指派给我」一栏的各项。
const welcomeBlock22 = `<div id="welcome-welcome-16" class="panel rounded bg-canvas panel-block shadow block-welcome is-long">
<div class="panel-heading px-0 py-1 border-b-0"><div class="row flex-auto items-center p-2 gap-2">
<div class="cell text-center font-bold text-md">2026年12月06日 星期日</div>
<div class="cell text-sm">禅道已陪伴您2年8月4天：<strong>昨日</strong>您暂未处理任务和Bug，今日期待优秀的您来处理！</div>
</div></div>
<div class="panel-body p-0"><div class="row h-full">
<div class="cell center flex-none gap-2"><strong>产品经理，晚上好</strong><div class="avatar welcome-avatar"><div class="avatar-text">经理</div></div></div>
<div class="divider h-10 self-center"></div>
<div class="cell col text-center py-4"><div><span class="font-bold text-md">待我评审</span></div>
<div class="flex-auto center">
<div class="cell"><div class="text-3xl h-10 num"><span>3</span></div><div class="w-24" title="待我评审数">待我评审数</div></div>
<div class="cell"><div class="text-3xl h-10 num"><span>4</span></div><div class="w-24" title="研发需求数">研发需求数</div></div>
</div></div>
<div class="divider h-10 self-center"></div>
<div class="cell col flex-auto py-4"><div><span class="font-bold text-md ml-8">指派给我</span></div>
<div class="flex-auto flex justify-around text-center items-center">NUMBERS</div></div>
</div></div></div>`

// welcomeNumber22 是「指派给我」一栏里的一项：大数字加说明；withLink 时
// 数字链到对应的「我的」列表。
func welcomeNumber22(mode, label, number string, withLink bool) string {
	digits := "<span>" + number + "</span>"
	if withLink {
		digits = `<a class="text-primary" href="/biz/index.php?m=my&amp;f=work&amp;mode=` + mode + `&amp;browseType=assignedTo">` + number + "</a>"
	}
	return `<div class="cell"><div class="text-3xl h-10 num">` + digits + `</div><div class="w-24" title="` + label + `">` + label + `</div></div>`
}

// welcomeBlock22With 按给定的各项拼出一张「欢迎总览」区块。
func welcomeBlock22With(numbers ...string) string {
	return strings.ReplaceAll(welcomeBlock22, "NUMBERS", strings.Join(numbers, ""))
}

// projectListBlock22 是 22.7「未完成的项目列表」区块：表格由浏览器渲染，列
// 定义、行数据与账号姓名对照都写在 zui-create-dtable 属性里（取自实机页面）。
const projectListBlock22 = `<div id="project-project-20" class="panel rounded bg-canvas panel-block list-block project-list-block shadow block-project is-long">
<div class="panel-body">
<div id="project_table" zui-create zui-create-dtable="{&quot;id&quot;:&quot;project&quot;,&quot;cols&quot;:[{&quot;name&quot;:&quot;name&quot;,&quot;title&quot;:&quot;项目名称&quot;},{&quot;name&quot;:&quot;PM&quot;,&quot;title&quot;:&quot;负责人&quot;},{&quot;name&quot;:&quot;status&quot;,&quot;title&quot;:&quot;状态&quot;,&quot;statusMap&quot;:{&quot;&quot;:&quot;&quot;,&quot;wait&quot;:&quot;未开始&quot;,&quot;doing&quot;:&quot;进行中&quot;}},{&quot;name&quot;:&quot;consumed&quot;,&quot;title&quot;:&quot;总计消耗&quot;}],&quot;data&quot;:[{&quot;id&quot;:2,&quot;name&quot;:&quot;企业管理系统&quot;,&quot;status&quot;:&quot;doing&quot;,&quot;PM&quot;:&quot;projectManager&quot;,&quot;consumed&quot;:&quot;21&quot;,&quot;teamCount&quot;:3,&quot;leftStories&quot;:4,&quot;leftTasks&quot;:18,&quot;leftBugs&quot;:0},{&quot;id&quot;:3,&quot;name&quot;:&quot;调度全链路测试&quot;,&quot;status&quot;:&quot;wait&quot;,&quot;PM&quot;:&quot;dev&quot;,&quot;consumed&quot;:0,&quot;teamCount&quot;:1,&quot;leftStories&quot;:1,&quot;leftTasks&quot;:2,&quot;leftBugs&quot;:5}],&quot;userMap&quot;:{&quot;projectManager&quot;:&quot;项目经理&quot;},&quot;onRenderCell&quot;:window.onRenderProjectNameCell}"></div>
</div></div>`

// dashboardPage22 是 22 的地盘页：区块配置写在 zui-create-dashboard 属性
// 里，混着 onClickMenu:handleClickBlockMenu 这样的函数引用。区块编号因账号
// 而异，只能从页面里读。
const dashboardPage22 = `<html><body><div id="main"><div id="mainContent">
<div id="dashboard" zui-create zui-create-dashboard="{&quot;key&quot;:&quot;dashboard-my&quot;,&quot;onlyLoadVisible&quot;:false,&quot;blocks&quot;:[BLOCKS],&quot;blockMenu&quot;:{&quot;items&quot;:[{&quot;text&quot;:&quot;刷新&quot;,&quot;onClick&quot;:handleClickBlockMenu}]},&quot;onClickMenu&quot;:handleClickBlockMenu,&quot;onLayoutChange&quot;:handleLayoutChange}"></div>
</div></div></body></html>`

// printBlock22 是某个区块的取数地址（HTML 转义前）。
func printBlock22(id string) string {
	return "/biz/index.php?m=block&f=printBlock&id=" + id + "&params=cHJvamVjdElEPTA="
}

// dashboardBlock22 生成区块配置里的一项（属性里的写法：整体做 HTML 转义）。
func dashboardBlock22(id, module, code string, hidden int) string {
	link := printBlock22(id)
	return html.EscapeString(`{"id":` + id + `,"dashboard":"my","module":"` + module + `","code":"` + code + `","hidden":` + strconv.Itoa(hidden) +
		`,"blockLink":"` + link + `","fetch":"` + link + `"}`)
}

// 22 的地盘页只带一份区块配置：它不是严格的 JSON，按键名截取区块数组。
// 旧版内嵌区块的页面与不相干的页面都取不到区块。
func TestParseDashboardBlocks(t *testing.T) {
	page := strings.ReplaceAll(dashboardPage22, "BLOCKS", strings.Join([]string{
		dashboardBlock22("16", "welcome", "welcome", 0),
		dashboardBlock22("17", "guide", "guide", 0),
		dashboardBlock22("19", "project", "recentproject", 0),
		dashboardBlock22("20", "project", "project", 0),
		dashboardBlock22("22", "project", "statistic", 1),
	}, ","))
	blocks, ok := parseDashboardBlocks([]byte(page))
	if !ok || len(blocks) != 5 {
		t.Fatalf("parseDashboardBlocks = %#v, %v", blocks, ok)
	}
	want := []dashboardBlock{
		{Module: "welcome", Code: "welcome", Fetch: printBlock22("16"), Hidden: 0},
		{Module: "project", Code: "project", Fetch: printBlock22("20"), Hidden: 0},
		{Module: "project", Code: "statistic", Fetch: printBlock22("22"), Hidden: 1},
	}
	for index, block := range []dashboardBlock{blocks[0], blocks[3], blocks[4]} {
		if block != want[index] {
			t.Fatalf("blocks[%d] = %#v, want %#v", []int{0, 3, 4}[index], block, want[index])
		}
	}
	for name, body := range map[string]string{
		"inline": `<div class="panel block-welcome"><h4>示例用户，中午好！</h4></div>`,
		"home":   `<html><body><main>首页</main></body></html>`,
		"no key": `<div id="dashboard" zui-create-dashboard="{&quot;key&quot;:&quot;dashboard-my&quot;}"></div>`,
		"broken": `<div zui-create-dashboard="{&quot;blocks&quot;:[{&quot;module&quot;:}]"></div>`,
	} {
		if blocks, ok := parseDashboardBlocks([]byte(body)); ok {
			t.Errorf("%s page parsed as a block dashboard: %#v", name, blocks)
		}
	}
}

// 22 的「欢迎总览」：日期、问候语与「指派给我」的数量。数字靠链接里的
// mode 认类别；「待我评审」一栏的需求数、用例数都不算进来。
func TestParseWelcomeBlock(t *testing.T) {
	body := welcomeBlock22With(
		welcomeNumber22("task", "任务数", "2", true),
		welcomeNumber22("bug", "BUG数", "5", true),
		welcomeNumber22("story", "研发需求数", "1", true),
		welcomeNumber22("testcase", "用例数", "7", true),
	)
	dashboard, err := parseWelcomeBlock([]byte(body))
	if err != nil {
		t.Fatalf("parseWelcomeBlock: %v", err)
	}
	if dashboard.Date != "2026年12月06日 星期日" || dashboard.Greeting != "产品经理，晚上好" {
		t.Fatalf("welcome = %#v", dashboard)
	}
	if dashboard.TaskCount != 2 || dashboard.BugCount != 5 || dashboard.StoryCount != 1 {
		t.Fatalf("counts = %#v", dashboard)
	}
}

// 账号没有 my::work 权限时数字不带链接，而且非零的排在前面：按说明文字认
// 类别，不按位置。
func TestParseWelcomeBlockWithoutLinks(t *testing.T) {
	body := welcomeBlock22With(
		welcomeNumber22("bug", "BUG数", "5", false),
		welcomeNumber22("task", "任务数", "0", false),
		welcomeNumber22("story", "研发需求数", "1", false),
	)
	dashboard, err := parseWelcomeBlock([]byte(body))
	if err != nil {
		t.Fatalf("parseWelcomeBlock: %v", err)
	}
	if dashboard.TaskCount != 0 || dashboard.BugCount != 5 || dashboard.StoryCount != 1 {
		t.Fatalf("counts = %#v", dashboard)
	}
	if _, err := parseWelcomeBlock([]byte(`<html><body><main>首页</main></body></html>`)); err == nil || !errors.Is(err, ErrUnexpectedStructure) {
		t.Fatalf("unrelated page: %v, want an unexpected-structure error", err)
	}
}

// 22 的「未完成的项目列表」：状态按列定义里的对照翻译，负责人按账号姓名
// 对照显示，对照里没有的保留账号。
func TestParseProjectListBlock(t *testing.T) {
	projects, err := parseProjectListBlock([]byte(projectListBlock22))
	if err != nil {
		t.Fatalf("parseProjectListBlock: %v", err)
	}
	want := []domain.DashboardProject{
		{Name: "企业管理系统", Owner: "项目经理", Status: "进行中", People: "3", Consumed: "21", RemainingStory: 4, RemainingTask: 18, RemainingBug: 0},
		{Name: "调度全链路测试", Owner: "dev", Status: "未开始", People: "1", Consumed: "0", RemainingStory: 1, RemainingTask: 2, RemainingBug: 5},
	}
	if len(projects) != len(want) {
		t.Fatalf("projects = %#v", projects)
	}
	for index := range want {
		if projects[index] != want[index] {
			t.Fatalf("projects[%d] = %#v, want %#v", index, projects[index], want[index])
		}
	}
	if _, err := parseProjectListBlock([]byte(`<div class="panel block-project"></div>`)); err == nil || !errors.Is(err, ErrUnexpectedStructure) {
		t.Fatalf("block without a table: %v, want an unexpected-structure error", err)
	}
}

// 列定义里也可能有叫 data 的键：行数据从列定义之后找，不会把列里的选项当成
// 项目。
func TestParseProjectListBlockSkipsColumnData(t *testing.T) {
	column := `&quot;name&quot;:&quot;PM&quot;,&quot;title&quot;:&quot;负责人&quot;`
	page := strings.Replace(projectListBlock22, column, column+`,&quot;data&quot;:[{&quot;value&quot;:&quot;dev&quot;}]`, 1)
	if page == projectListBlock22 {
		t.Fatal("fixture column not found")
	}
	projects, err := parseProjectListBlock([]byte(page))
	if err != nil {
		t.Fatalf("parseProjectListBlock: %v", err)
	}
	if len(projects) != 2 || projects[0].Name != "企业管理系统" || projects[1].Name != "调度全链路测试" {
		t.Fatalf("projects = %#v", projects)
	}
}
