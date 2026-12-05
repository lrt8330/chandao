// Command zentaoctl 是禅道集成的实机校验工具：登录真实禅道，抓取指派
// 列表与操作表单页存为夹具，并用本仓库的解析器即时验证。网络可达时跑
// 一次，即可确认「需求列表」「事项操作」的页面结构假设是否成立。
//
// 用法（在仓库根目录）：
//
//	go run ./cmd/zentaoctl -base http://192.168.2.225/biz/ \
//		-account 账号 -password 密码
//
// 可选：
//
//	-form task:start:108   抓取一条任务的操作表单页（默认只抓取，不提交）
//	-submit                配合 -form 真正提交操作（会写禅道，谨慎使用）
//	-out testdata/live     夹具输出目录（默认 testdata/live）
//
// 企业版伪静态路径有两种写法，工具会逐个抓取并分别存为 my-bug.html、
// my-bug-2.html，同时抓取「我的」窗口用的 my-work-*.html。
//
// 解析失败时以非零码退出，并在输出里指明哪一页结构不符合假设。
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"chandao/zentaotray/internal/domain"
	"chandao/zentaotray/internal/infrastructure/zentao"
)

func main() {
	base := flag.String("base", "http://192.168.2.225/biz/", "禅道基础地址")
	account := flag.String("account", "", "禅道账号")
	password := flag.String("password", "", "禅道密码")
	out := flag.String("out", filepath.Join("testdata", "live"), "夹具输出目录")
	formSpec := flag.String("form", "", "抓取操作表单页，格式 objectType:action:id，如 task:start:108")
	submit := flag.Bool("submit", false, "配合 -form 真正提交操作（默认只抓表单不提交）")
	apiProbe := flag.Bool("api", false, "只读探测 REST API 能力（token、列表、动作路由）")
	flag.Parse()

	if *account == "" || *password == "" {
		fmt.Fprintln(os.Stderr, "需要 -account 与 -password")
		os.Exit(2)
	}
	failures := 0
	fail := func(format string, args ...any) {
		failures++
		fmt.Printf("  ✗ "+format+"\n", args...)
	}
	ok := func(format string, args ...any) {
		fmt.Printf("  ✓ "+format+"\n", args...)
	}

	if err := os.MkdirAll(*out, 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "创建输出目录: %v\n", err)
		os.Exit(2)
	}
	client, err := zentao.New(*base, *account, *password)
	if err != nil {
		fmt.Fprintf(os.Stderr, "构造客户端: %v\n", err)
		os.Exit(2)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	fmt.Println("登录…")
	if err := client.Login(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "登录失败（检查地址/账号/网络）: %v\n", err)
		os.Exit(1)
	}
	ok("登录成功")

	if *apiProbe {
		fmt.Println("探测 REST API…")
		report := zentao.ProbeAPI(ctx, client)
		if !report.TokenOK {
			fmt.Println("  ✗ token 换取失败：", report.Err)
			fmt.Println("  · 应用会自动回退网页抓取")
		} else {
			ok("token 换取成功")
			for _, kind := range []domain.ItemType{domain.ItemTask, domain.ItemBug, domain.ItemStory} {
				if path := report.Lists[kind]; path != "" {
					ok("%s 列表：%s", kind, path)
				} else {
					fmt.Println("  ✗ 列表：候选端点均未通过", kind)
				}
			}
			if report.Incremental {
				ok("已列出的 API 支持增量扫描，其余类别使用网页")
			} else {
				fmt.Println("  ✗ 增量能力不可用；应用会回退网页抓取")
			}
			for key, available := range report.Actions {
				mark := "✓"
				if !available {
					mark = "✗（该动作将使用网页表单）"
				}
				fmt.Println("  ", mark, "动作", key)
			}
			if report.Err != "" {
				fmt.Println("  ·", report.Err)
			}
		}
	}

	// 指派列表三件套：企业版伪静态路径有两种写法，逐个候选抓取，原始页都
	// 存下来，以第一个能被真实解析器解析的写法为准。
	baseURL := strings.TrimRight(*base, "/") + "/"
	lists := []struct {
		kind  domain.ItemType
		parse func([]byte, string) ([]domain.Item, error)
	}{
		{domain.ItemTask, zentao.ParseAssignedTasks},
		{domain.ItemBug, zentao.ParseAssignedBugs},
		{domain.ItemStory, zentao.ParseAssignedStories},
	}
	for _, lc := range lists {
		objectType := string(lc.kind)
		for index, pagePath := range client.AssignedPageCandidates(objectType, "id_desc", 1, 100) {
			name := "my-" + objectType
			if index > 0 {
				name = fmt.Sprintf("%s-%d", name, index+1)
			}
			fmt.Printf("抓取 %s（%s）…\n", name, pagePath)
			body, err := client.FetchAssignedPagePath(ctx, pagePath)
			if err != nil {
				fail("%s 抓取失败: %v", name, err)
				continue
			}
			path := filepath.Join(*out, name+".html")
			if err := os.WriteFile(path, body, 0o600); err != nil {
				fail("%s 写夹具失败: %v", name, err)
				continue
			}
			items, err := lc.parse(body, baseURL+pagePath)
			paging := errors.Is(err, zentao.ErrPaginationRequired)
			if err != nil && !paging {
				// 原始错误原样输出：应用界面只会显示归类后的固定文案。
				fail("%s 解析失败: %v（页面已存 %s）", name, err, path)
				continue
			}
			summary := "空"
			if len(items) > 0 {
				summary = fmt.Sprintf("首条 %s", items[0].Key())
			}
			note := ""
			if paging {
				note = "（首页解析成功；列表还有后续页，本工具只校验首页 ≤100 条）"
			}
			ok("%s 解析出 %d 条（%s），夹具 %s%s", name, len(items), summary, path, note)
			break
		}
	}

	// 「我的」窗口读的是 /my-work-* 列表：同样存原始页并用真实解析器验证。
	for _, kind := range []domain.ItemType{domain.ItemTask, domain.ItemBug, domain.ItemStory} {
		name := "my-work-" + string(kind)
		fmt.Printf("抓取 %s…\n", name)
		body, err := client.FetchMyWorkPage(ctx, kind)
		if err != nil {
			fail("%s 抓取失败: %v", name, err)
			continue
		}
		path := filepath.Join(*out, name+".html")
		if err := os.WriteFile(path, body, 0o600); err != nil {
			fail("%s 写夹具失败: %v", name, err)
			continue
		}
		items, err := parseMyWork(kind, body, baseURL+name+".html")
		if err != nil {
			fail("%s 解析失败: %v（页面已存 %s）", name, err, path)
			continue
		}
		summary := "空"
		if len(items) > 0 {
			summary = fmt.Sprintf("首条 %s", items[0].Key())
		}
		ok("%s 解析出 %d 条（%s），夹具 %s", name, len(items), summary, path)
	}

	// 操作表单页：默认只抓取并解析出字段，不提交。
	if *formSpec != "" {
		parts := strings.Split(*formSpec, ":")
		if len(parts) != 3 {
			fmt.Fprintln(os.Stderr, "-form 格式应为 objectType:action:id")
			os.Exit(2)
		}
		objectType, action, id := parts[0], parts[1], parts[2]
		fmt.Printf("抓取操作表单 %s…\n", *formSpec)
		form, err := client.FetchActionForm(ctx, objectType, action, id)
		if err != nil {
			fail("操作表单抓取/解析失败——操作页结构与 actions.go 假设不一致: %v", err)
		} else {
			path := filepath.Join(*out, fmt.Sprintf("action-%s-%s-%s.html", objectType, action, id))
			fmt.Printf("  ✓ 表单 %s，字段 %d 个:", form.Path, len(form.Fields))
			for key, value := range form.Fields {
				fmt.Printf(" %s=%q", key, value)
			}
			fmt.Printf("（页面已存 %s）\n", path)
			if *submit {
				if _, err := client.SubmitAction(ctx, form, nil); err != nil {
					fail("提交失败: %v", err)
				} else {
					ok("已提交 %s %s %s（去禅道页面核对结果）", objectType, id, action)
				}
			} else {
				fmt.Println("  · 未提交（加 -submit 才会真正写入禅道）")
			}
		}
	}

	if failures > 0 {
		fmt.Printf("\n%d 项不通过：把 testdata/live/ 下的页面与输出发给维护者即可修复解析器。\n", failures)
		os.Exit(1)
	}
	fmt.Println("\n全部通过：列表与操作页的结构假设成立。")
}

// parseMyWork 用仓库里「我的」窗口的解析器解析一页 /my-work-* 列表。
func parseMyWork(kind domain.ItemType, body []byte, pageURL string) ([]domain.Item, error) {
	switch kind {
	case domain.ItemTask:
		return zentao.ParseMyWorkTasks(body, pageURL)
	case domain.ItemBug:
		return zentao.ParseMyWorkBugs(body, pageURL)
	case domain.ItemStory:
		return zentao.ParseMyWorkStories(body, pageURL)
	}
	return nil, fmt.Errorf("invalid my-work item type %q", kind)
}
