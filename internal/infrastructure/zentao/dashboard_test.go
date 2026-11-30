package zentao

import "testing"

func TestParseMyDashboardSummaryAndProjects(t *testing.T) {
	const body = `<html><body>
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

	dashboard, err := ParseMyDashboard([]byte(body))
	if err != nil {
		t.Fatalf("ParseMyDashboard: %v", err)
	}
	if dashboard.Greeting != "示例用户，中午好！" || dashboard.Date != "2026年11月30日" {
		t.Fatalf("welcome = %#v", dashboard)
	}
	if dashboard.TaskCount != 1 || dashboard.BugCount != 0 || dashboard.StoryCount != 2 {
		t.Fatalf("counts = %#v", dashboard)
	}
	if dashboard.Overdue != "已延期 1" {
		t.Fatalf("overdue = %q", dashboard.Overdue)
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
