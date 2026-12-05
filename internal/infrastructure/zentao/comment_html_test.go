package zentao

import "testing"

// 备注按 HTML 写入：先转义，再分段，识别少量 Markdown 写法。
func TestCommentHTML(t *testing.T) {
	for _, tc := range []struct {
		name, text, want string
	}{
		{name: "换行保留成 <br>，不是折成一行", text: "第一行\n第二行\r\n第三行", want: "<p>第一行<br>第二行<br>第三行</p>"},
		{name: "空行分段", text: "结论：已修复。\n\n影响范围：登录页。", want: "<p>结论：已修复。</p>\n<p>影响范围：登录页。</p>"},
		{name: "尖括号与引号转义", text: `参数 <id> 不能为空，注意 "引号" 与 & 符号`, want: `<p>参数 &lt;id&gt; 不能为空，注意 &#34;引号&#34; 与 &amp; 符号</p>`},
		{name: "粗体与行内代码", text: "这是 **重点**，变量叫 `count`。", want: "<p>这是 <strong>重点</strong>，变量叫 <code>count</code>。</p>"},
		{name: "行内代码里不再替换", text: "`**a** https://a.example`", want: "<p><code>**a** https://a.example</code></p>"},
		{name: "命名链接，标签里可以有粗体", text: "见 [**文档**](https://a.example/doc?a=1&b=2)。", want: `<p>见 <a href="https://a.example/doc?a=1&amp;b=2"><strong>文档</strong></a>。</p>`},
		{name: "裸链接到标点为止", text: "详见 https://a.example/x?y=1&z=2，以及 https://b.example。", want: `<p>详见 <a href="https://a.example/x?y=1&amp;z=2">https://a.example/x?y=1&amp;z=2</a>，以及 <a href="https://b.example">https://b.example</a>。</p>`},
		{name: "地址里的 & 已转义", text: "详见 https://a.example/x?y=1&z=2。", want: `<p>详见 <a href="https://a.example/x?y=1&amp;z=2">https://a.example/x?y=1&amp;z=2</a>。</p>`},
		{name: "句末的英文点不算地址", text: "见 https://a.example/page.", want: `<p>见 <a href="https://a.example/page">https://a.example/page</a>.</p>`},
		{name: "无序列表", text: "- 第一项\n* 第二项 **加粗**\n\n后文", want: "<ul><li>第一项</li><li>第二项 <strong>加粗</strong></li></ul>\n<p>后文</p>"},
		{name: "有序列表", text: "1. 第一步\n2) 第二步", want: "<ol><li>第一步</li><li>第二步</li></ol>"},
		{name: "标题压成一行加粗", text: "## 结论\n已修复。", want: "<p><strong>结论</strong></p>\n<p>已修复。</p>"},
		{name: "围栏代码块原样转义", text: "示例：\n```\nif (a < b) {\n  **x**\n}\n```\n结束", want: "<p>示例：</p>\n<pre><code>if (a &lt; b) {\n  **x**\n}</code></pre>\n<p>结束</p>"},
		{name: "没闭合的围栏到结尾", text: "```\na < b", want: "<pre><code>a &lt; b</code></pre>"},
		{name: "占位符用的空字节先清掉", text: "a\x00b", want: "<p>ab</p>"},
		{name: "空文本", text: "  \n\n", want: ""},
	} {
		if got := commentHTML(tc.text); got != tc.want {
			t.Errorf("%s: commentHTML() =\n%s\nwant\n%s", tc.name, got, tc.want)
		}
	}
}
