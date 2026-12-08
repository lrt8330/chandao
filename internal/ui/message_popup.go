package ui

import (
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"chandao/zentaotray/internal/domain"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

const (
	messagePopupWidth  = 388
	messagePopupHeight = 124
	messagePopupGap    = 8
	messagePopupMargin = 16
	maxMessagePopups   = 4
	// summaryPopupThreshold 单批变化超过该数量时只弹一个摘要卡，
	// 避免大批次连续开合上千个面板。
	summaryPopupThreshold = 20
	// acknowledgeSuppressWindow 是用户已经关掉的提醒的抑制窗口。主列表轮询
	// 与「我的工作」轮询各自算各自的变化，同一个事项会被两边各报一次；没有
	// 这层抑制就会出现「刚点关闭，同一个 Bug 又弹出来」。
	acknowledgeSuppressWindow = 5 * time.Minute
)

type messagePopup struct {
	id string
	// ids 是被这张卡片代表的变化标识（domain.Change.NotificationID）：用户关掉
	// 或点开后，这些变化不再提醒。
	ids       []string
	window    *desktop.Window
	timer     *time.Timer
	remaining time.Duration
	started   time.Time
	hovered   bool
	closing   bool
}

type MessagePopupManager struct {
	cx *core.Scope
	// onPress 收到被点击弹窗对应的事项本身。事项可能已经不在当前列表页
	// （翻到别的页、只在 /my 工作台里、或是重启后补弹的待确认提醒），
	// 只传 key 会让详情无处可查，因此连事项一起交出去。
	onPress         func(domain.Item)
	onOpenWorkbench func()
	onAcknowledge   func([]string)
	active          []*messagePopup
	// acknowledged 记着用户已经关掉（或点开）的提醒及其时间：同一变化在
	// 抑制窗口内再报时不再弹，避免两个轮询通道把同一件事各弹一次。真正管
	// 长期的是控制器里那份持久化的「已确认」记录，这里只挡住确认还没落盘
	// 的那一小段时间。
	acknowledged map[string]time.Time
	disposed     atomic.Bool
}

func NewMessagePopupManager(cx *core.Scope, onPress func(domain.Item), onOpenWorkbench func()) *MessagePopupManager {
	return &MessagePopupManager{cx: cx, onPress: onPress, onOpenWorkbench: onOpenWorkbench}
}

// SetOnAcknowledge registers what hears the item keys of a popup the user has
// seen: clicked, closed, or timed out. Dispose does not acknowledge.
func (m *MessagePopupManager) SetOnAcknowledge(fn func([]string)) {
	if m == nil {
		return
	}
	m.onAcknowledge = fn
}

func (m *MessagePopupManager) Show(changes []domain.Change, seconds int) {
	if m == nil || m.cx == nil || len(changes) == 0 || m.disposed.Load() {
		return
	}
	m.cx.Post(func() {
		if m.disposed.Load() {
			return
		}
		changes = m.dropAcknowledged(changes)
		if len(changes) == 0 {
			return
		}
		if len(changes) > summaryPopupThreshold {
			m.showSummary(changes, seconds)
			return
		}
		duration := time.Duration(seconds) * time.Second
		for _, change := range changes {
			m.show(change, duration)
		}
	})
}

// dropAcknowledged 去掉用户已经关掉的提醒，顺带清掉过期的记录。只在主线程
// 调用（Show 的 Post 回调里），acknowledged 不会被并发读写。
func (m *MessagePopupManager) dropAcknowledged(changes []domain.Change) []domain.Change {
	if len(m.acknowledged) == 0 {
		return changes
	}
	now := time.Now()
	for key, at := range m.acknowledged {
		if now.Sub(at) >= acknowledgeSuppressWindow {
			delete(m.acknowledged, key)
		}
	}
	kept := make([]domain.Change, 0, len(changes))
	for _, change := range changes {
		if _, done := m.acknowledged[change.NotificationID()]; done {
			continue
		}
		kept = append(kept, change)
	}
	return kept
}

// rememberAcknowledged 记下刚关掉的提醒，抑制窗口内不再为它们开面板。
func (m *MessagePopupManager) rememberAcknowledged(ids []string) {
	if len(ids) == 0 {
		return
	}
	if m.acknowledged == nil {
		m.acknowledged = make(map[string]time.Time, len(ids))
	}
	now := time.Now()
	for _, id := range ids {
		if id != "" {
			m.acknowledged[id] = now
		}
	}
}

// Dispose 丢弃已排队但未展示的通知并关闭现有弹窗（切换账号时调用）。
func (m *MessagePopupManager) Dispose() {
	if m == nil {
		return
	}
	m.disposed.Store(true)
	active := m.active
	m.active = nil
	for _, popup := range active {
		popup.stopTimer()
		if popup.window != nil {
			popup.window.Close()
		}
	}
}

// summarizeCounts 统计一批变化的新增与状态变化数量。
func summarizeCounts(changes []domain.Change) (newCount, statusCount int) {
	for _, change := range changes {
		switch change.Kind {
		case domain.ChangeNew:
			newCount++
		case domain.ChangeStatus:
			statusCount++
		}
	}
	return newCount, statusCount
}

// showSummary 为大批次弹一张汇总卡：计数 + 打开工作台的入口，
// 点击卡片即打开工作台（工作台的「仅看本轮变化」可查看全部明细）。
func (m *MessagePopupManager) showSummary(changes []domain.Change, seconds int) {
	if m.disposed.Load() {
		return
	}
	if len(m.active) >= maxMessagePopups {
		m.close(m.active[0])
	}
	duration := time.Duration(seconds) * time.Second
	panel := &messagePopup{id: "summary", ids: changeIDs(changes), remaining: duration}
	panel.window = m.openPanel(panel, summaryNotification(changes), func() {
		m.close(panel)
		if m.onOpenWorkbench != nil {
			m.onOpenWorkbench()
		}
	})
	if panel.window == nil {
		return
	}
	m.active = append(m.active, panel)
	m.layout()
}

func (m *MessagePopupManager) show(change domain.Change, duration time.Duration) {
	if m.disposed.Load() {
		return
	}
	for _, active := range m.active {
		if active.id == change.Item.Key() {
			// 同一事项已经在弹：不再关掉重开，否则用户会看到面板闪一下又出来。
			return
		}
	}
	for len(m.active) >= maxMessagePopups {
		m.close(m.active[0])
	}

	popup := &messagePopup{id: change.Item.Key(), ids: []string{change.NotificationID()}, remaining: duration}
	popup.window = m.openPanel(popup, itemNotification(change), func() { m.press(popup, change.Item) })
	if popup.window == nil {
		return
	}
	m.active = append(m.active, popup)
	m.layout()
}

func (m *MessagePopupManager) openPanel(popup *messagePopup, content notificationContent, open func()) *desktop.Window {
	return desktop.OpenPanel(m.cx, desktop.PanelOptions{
		Width: messagePopupWidth, Height: messagePopupHeight, Transparent: true, NoActivate: true,
	}, func(cx *core.Scope) core.Node {
		// 消息弹窗固定置顶，避免被前台应用或主窗体盖住。
		desktop.SetWindowLevel(cx, desktop.WindowLevelFloating)
		if popup.remaining > 0 {
			popup.started = time.Now()
			popup.timer = time.AfterFunc(popup.remaining, func() { m.cx.Post(func() { m.close(popup) }) })
			cx.Cleanup(popup.stopTimer)
		}
		return notificationCard(cx, content, open, func() { m.close(popup) }, func(entered bool) { m.hover(popup, entered) })
	})
}

func (m *MessagePopupManager) close(popup *messagePopup) {
	if popup == nil || popup.closing {
		return
	}
	if m.disposed.Load() {
		popup.closing = true
		popup.stopTimer()
		return
	}
	popup.closing = true
	popup.stopTimer()
	for index, active := range m.active {
		if active == popup {
			m.active = append(m.active[:index], m.active[index+1:]...)
			break
		}
	}
	// 面板可能根本没开出来（窗口创建失败），此时定时器仍可能回调到这里。
	if popup.window != nil {
		popup.window.Close()
	}
	m.layout()
	if len(popup.ids) > 0 && m.onAcknowledge != nil {
		m.onAcknowledge(append([]string(nil), popup.ids...))
	}
	if len(popup.ids) > 0 {
		m.rememberAcknowledged(popup.ids)
	}
}

func changeIDs(changes []domain.Change) []string {
	ids := make([]string, 0, len(changes))
	for _, change := range changes {
		if id := change.NotificationID(); id != "" {
			ids = append(ids, id)
		}
	}
	return ids
}

func (m *MessagePopupManager) press(popup *messagePopup, item domain.Item) {
	m.close(popup)
	if m.onPress != nil {
		m.onPress(item)
	}
}

func (m *MessagePopupManager) hover(popup *messagePopup, entered bool) {
	if popup == nil || popup.closing || popup.timer == nil || popup.hovered == entered {
		return
	}
	popup.hovered = entered
	if entered {
		if popup.timer.Stop() {
			popup.remaining -= time.Since(popup.started)
			if popup.remaining < 0 {
				popup.remaining = 0
			}
		}
		return
	}
	if popup.remaining <= 0 {
		m.close(popup)
		return
	}
	popup.started = time.Now()
	popup.timer = time.AfterFunc(popup.remaining, func() {
		m.cx.Post(func() { m.close(popup) })
	})
}

func (p *messagePopup) stopTimer() {
	if p.timer != nil {
		p.timer.Stop()
		p.timer = nil
	}
}

func (m *MessagePopupManager) layout() {
	display := primaryDisplay(m.cx.Env().Displays())
	area := display.VisibleFrame
	if area.Size.Width == 0 || area.Size.Height == 0 {
		area = core.Bounds{Size: core.Size{Width: 1200, Height: 800}}
	}
	right := area.Origin.X + area.Size.Width
	bottom := area.Origin.Y + area.Size.Height
	for index, popup := range m.active {
		anchor := core.Bounds{Origin: core.Point{
			X: right - core.Points(messagePopupMargin) - core.Points(messagePopupWidth)/2,
			Y: bottom - core.Points(messagePopupMargin) + core.Points(6) - core.Points(index*(messagePopupHeight+messagePopupGap)),
		}}
		_ = popup.window.ShowAt(anchor, core.PlaceTop)
	}
}

func primaryDisplay(displays []core.DisplayInfo) core.DisplayInfo {
	for _, display := range displays {
		if display.Main {
			return display
		}
	}
	if len(displays) > 0 {
		return displays[0]
	}
	return core.DisplayInfo{}
}

type notificationContent struct {
	id, category, number, title, detail, destination string
	tone                                             chipTone
	drawing                                          *core.SVG
}

func itemNotification(change domain.Change) notificationContent {
	item := change.Item
	content := notificationContent{
		id: item.Key(), category: "新增" + itemTypeLabel(item.Type),
		title: item.Title, tone: itemTone(item.Type), drawing: popupChecklist, destination: "打开事项详情",
	}
	if item.ID != "" {
		content.number = "#" + item.ID
	}
	switch item.Type {
	case domain.ItemStory:
		content.drawing = popupBook
	case domain.ItemBug:
		content.drawing = popupLens
	}
	status := item.Status
	if change.Kind == domain.ChangeStatus {
		content.category = itemTypeLabel(item.Type) + "状态变化"
		if change.New != "" {
			status = change.New
		}
		if change.Old != "" && status != "" {
			status = change.Old + " → " + status
		}
	}
	content.detail = status
	if item.Project != "" {
		if content.detail != "" {
			content.detail += "  ·  "
		}
		content.detail += item.Project
	}
	return content
}

func summaryNotification(changes []domain.Change) notificationContent {
	added, updated := summarizeCounts(changes)
	return notificationContent{
		id: "summary", category: "禅道助手 · 更新汇总", title: fmt.Sprintf("共 %d 条变化", len(changes)),
		detail: fmt.Sprintf("新增 %d  ·  状态变化 %d", added, updated), destination: "打开工作台",
		tone: itemTone(domain.ItemTask), drawing: popupMail,
	}
}

func notificationCard(cx *core.Scope, content notificationContent, open, close func(), hover func(bool)) core.Node {
	useWorkbenchTheme(cx)
	colors := ui.ColorsOf(cx)
	cardID := "message-popup-" + content.id
	if content.id == "summary" {
		cardID = "popup-summary"
	}
	titleStyle := ui.TypeTitle.Merge(core.Style{FontFamily: "Microsoft YaHei UI", FontSize: 16, LineHeight: 21, FontWeight: ui.Semibold})
	meta := core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Edges{Right: 22}}, Children: []core.Node{
		core.Text{Content: content.category, MaxLines: 1, Style: ui.TypeCaption.Merge(core.Style{FontFamily: "Microsoft YaHei UI", Color: core.RGB(content.tone.ink), FontWeight: ui.Semibold})},
	}}
	if content.number != "" {
		meta.Children = append(meta.Children, core.Text{Content: content.number, MaxLines: 1, Style: ui.TypeCaption.Merge(core.Style{FontFamily: Mono, FlexShrink: 1, MinWidth: core.Pt(0)}), StyleFunc: ui.Colored(colors.Faint)})
	}
	body := core.View{Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), Gap: 4}, Children: []core.Node{
		meta,
		core.Text{Content: content.title, MaxLines: 2, TestID: "popup-title", Style: titleStyle, StyleFunc: ui.Colored(colors.Text)},
	}}
	if content.detail != "" {
		body.Children = append(body.Children, core.View{Style: core.Style{Direction: core.Row, Gap: 6, AlignItems: core.AlignCenter}, Children: []core.Node{
			core.Text{Content: content.detail, TestID: "popup-detail", MaxLines: 1, Style: ui.TypeCaption.Merge(core.Style{FontFamily: "Microsoft YaHei UI", FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)}), StyleFunc: ui.Colored(colors.Muted)},
			core.Icon{SVG: lucide.ChevronRight(), Style: core.Style{FontSize: 13}, StyleFunc: ui.Colored(colors.Muted)},
		}})
	}
	// The close button is a sibling of the card action so dismissing never opens the item.
	return core.View{
		Style:        core.Style{FlexGrow: 1, Padding: core.All(4)},
		OnMouseEnter: func(core.MouseEvent) { hover(true) }, OnMouseLeave: func(core.MouseEvent) { hover(false) },
		Children: []core.Node{
			core.View{TestID: cardID, Role: core.RoleButton,
				Label:   strings.TrimSpace(strings.Join([]string{content.category, content.number, content.title, content.detail, content.destination}, " ")),
				OnPress: func(core.PressEvent) { open() },
				Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Direction: core.Row, AlignItems: core.AlignCenter, Gap: 13,
					Padding: core.Edges{Left: 10, Right: 12, Top: 8, Bottom: 8}, CornerRadius: 16, BorderCurve: core.BorderCurveContinuous,
					Background: colors.Surface(), Gradients: []core.Gradient{core.LinearGradient(110, core.RGBA(content.tone.fill, 0.62), core.RGBA(surfaceWhite, 0))},
					BorderWidth: 1, BorderColor: core.RGB(content.tone.line), Shadows: []core.BoxShadow{ui.Shadow(0, 2, 4, 0, core.RGBA(textInk, 0.12))},
					Cursor: core.CursorPointer, Hover: &core.Style{BorderColor: core.RGBA(accent, 0.55)},
				},
				Children: []core.Node{
					illustration("popup-art", content.drawing, 80, 92),
					body,
				},
			},
			core.View{Style: core.Style{Position: core.Absolute, Top: core.Pt(8), Right: core.Pt(8)}, Children: []core.Node{
				ui.IconButton{Icon: lucide.X, Label: "关闭消息", Size: 24, IconSize: 13, Tint: colors.Muted, TestID: "close-" + content.id, OnPress: close},
			}},
		},
	}
}
