//go:build windows

// Windows 平台的窗口注入实现：枚举窗口、聚焦、剪贴板粘贴。
package agentdispatch

import (
	"fmt"

	"chandao/zentaotray/internal/infrastructure/uia"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

func (s *Service) installPlatform() {
	s.processRunning = processRunningWin
	s.readClipboard = readClipboardWin
	s.launchApp = launchAppExec
	s.findWindow = findWindowByTitle
	s.focusWindow = focusWindowWin
	s.foreground = foregroundIs
	s.clickWindowAt = clickWindowAtWin
	s.setClipboard = setClipboardWin
	s.paste = pasteClipboardWin
	s.pressEnter = pressEnterWin
	s.pressCtrlEnter = pressCtrlEnterWin
	s.selectAll = pressSelectAllWin
	s.prepareSession = prepareQoderSession
	s.pressNewTask = pressNewTaskWin
	s.newTaskInProject = func(hwnd uintptr, projectName string) (string, error) {
		return uia.InvokeInRow(hwnd, projectName, "新建任务")
	}
	s.focusElement = uia.FocusByName
	s.focusComposer = uia.FocusFirstEdit
	s.invokeElement = uia.InvokeByName
	s.readComposer = uia.FocusedEditValue
	s.focusComposerByText = func(hwnd uintptr, placeholder string) (string, error) {
		return uia.FocusByContains(hwnd, placeholder, 80)
	}
}

// launchAppExec 按 spec 启动客户端：参数显式给出（ZCode 用
// --open-workspace，其他客户端传目录），同时把工作目录设为子进程 cwd。
func launchAppExec(spec launchSpec) error {
	cmd := exec.Command(spec.Exe, spec.Args...)
	if spec.Dir != "" {
		cmd.Dir = spec.Dir
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("启动 %s: %w", spec.Exe, err)
	}
	return nil
}

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	ntdll    = syscall.NewLazyDLL("ntdll.dll")

	procEnumWindows          = user32.NewProc("EnumWindows")
	procGetWindowTextW       = user32.NewProc("GetWindowTextW")
	procGetWindowTextLengthW = user32.NewProc("GetWindowTextLengthW")
	procIsWindowVisible      = user32.NewProc("IsWindowVisible")
	procIsIconic             = user32.NewProc("IsIconic")
	procShowWindow           = user32.NewProc("ShowWindow")
	procSetForegroundWindow  = user32.NewProc("SetForegroundWindow")
	procGetForegroundWindow  = user32.NewProc("GetForegroundWindow")
	procBringWindowToTop     = user32.NewProc("BringWindowToTop")
	procGetWindowThreadProc  = user32.NewProc("GetWindowThreadProcessId")
	procGetWindowRect        = user32.NewProc("GetWindowRect")

	procAttachThreadInput = user32.NewProc("AttachThreadInput")
	procSendInput         = user32.NewProc("SendInput")
	procGetSystemMetrics  = user32.NewProc("GetSystemMetrics")
	procCreateToolhelp    = kernel32.NewProc("CreateToolhelp32Snapshot")
	procProcess32First    = kernel32.NewProc("Process32FirstW")
	procProcess32Next     = kernel32.NewProc("Process32NextW")
	procOpenClipboard     = user32.NewProc("OpenClipboard")
	procCloseClipboard    = user32.NewProc("CloseClipboard")
	procEmptyClipboard    = user32.NewProc("EmptyClipboard")
	procSetClipboardData  = user32.NewProc("SetClipboardData")
	procGetClipboardData  = user32.NewProc("GetClipboardData")
	procIsClipboardFormat = user32.NewProc("IsClipboardFormatAvailable")

	procGetCurrentThreadId = kernel32.NewProc("GetCurrentThreadId")
	procGlobalAlloc        = kernel32.NewProc("GlobalAlloc")
	procGlobalLock         = kernel32.NewProc("GlobalLock")
	procGlobalUnlock       = kernel32.NewProc("GlobalUnlock")
	procGlobalSize         = kernel32.NewProc("GlobalSize")
	procCloseHandle        = kernel32.NewProc("CloseHandle")
	procRtlMoveMemory      = ntdll.NewProc("RtlMoveMemory")
)

const (
	swRestore      = 9
	cfUnicodeText  = 13
	gmemFixed      = 0x0000
	vkControl      = 0x11
	vkV            = 0x56
	vkA            = 0x41
	vkN            = 0x4E
	vkReturn       = 0x0D
	vkMenu         = 0x12
	keyeventfKeyup = 0x0002

	mouseeventfMove        = 0x0001
	mouseeventfLeftdown    = 0x0002
	mouseeventfLeftup      = 0x0004
	mouseeventfAbsolute    = 0x8000
	mouseeventfVirtualDesk = 0x4000

	// GetSystemMetrics 的虚拟桌面指标：左上角可为负（副屏在主屏左侧）。
	smXVirtualScreen  = 76
	smYVirtualScreen  = 77
	smCXVirtualScreen = 78
	smCYVirtualScreen = 79
)

type rect struct {
	Left, Top, Right, Bottom int32
}

type processEntry32W struct {
	Size            uint32
	CountUsage      uint32
	ProcessID       uint32
	DefaultHeapID   uintptr
	ModuleID        uint32
	Threads         uint32
	ParentProcessID uint32
	PriClassBase    int32
	Flags           uint32
	ExeFile         [260]uint16
}

// processRunningWin 遍历进程快照，按 exe 文件名（不分大小写）判断客户端
// 是否已在运行，避免重复打开第二个实例。
func processRunningWin(exePath string) bool {
	name := strings.ToLower(filepath.Base(strings.TrimSpace(exePath)))
	if name == "" {
		return false
	}
	const th32csSnapProcess = 0x2
	snapshot, _, _ := procCreateToolhelp.Call(uintptr(th32csSnapProcess), 0)
	if snapshot == 0 {
		return false
	}
	defer procCloseHandle.Call(snapshot)
	entry := processEntry32W{Size: uint32(unsafe.Sizeof(processEntry32W{}))}
	if !callBool(procProcess32First, snapshot, uintptr(unsafe.Pointer(&entry))) {
		return false
	}
	for {
		if strings.EqualFold(syscall.UTF16ToString(entry.ExeFile[:]), name) {
			return true
		}
		if !callBool(procProcess32Next, snapshot, uintptr(unsafe.Pointer(&entry))) {
			return false
		}
	}
}

// clickWindowAtWin 把窗口内相对位置 (rx, ry) 映射为虚拟桌面坐标后点击，
// 用于把键盘焦点交给 Electron 客户端的输入框。
//
// 必须按「虚拟桌面」而不是主屏换算：副屏挂在主屏左侧/上方时窗口坐标是负
// 值，用主屏宽高归一化会把点击送到别的屏幕。MOUSEEVENTF_VIRTUALDESK 让
// 0..65535 覆盖整个虚拟桌面。
func clickWindowAtWin(hwnd uintptr, rx, ry float64) bool {
	var r rect
	if !callBool(procGetWindowRect, hwnd, uintptr(unsafe.Pointer(&r))) {
		return false
	}
	width, height := r.Right-r.Left, r.Bottom-r.Top
	if width <= 0 || height <= 0 {
		return false
	}
	vLeft, _, _ := procGetSystemMetrics.Call(smXVirtualScreen)
	vTop, _, _ := procGetSystemMetrics.Call(smYVirtualScreen)
	vWidth, _, _ := procGetSystemMetrics.Call(smCXVirtualScreen)
	vHeight, _, _ := procGetSystemMetrics.Call(smCYVirtualScreen)
	left, top := int32(vLeft), int32(vTop)
	spanX, spanY := int32(vWidth), int32(vHeight)
	if spanX <= 1 || spanY <= 1 {
		return false
	}
	x := r.Left + int32(float64(width)*rx)
	y := r.Top + int32(float64(height)*ry)
	nx, ny := virtualDesktopNormalized(x, y, left, top, spanX, spanY)
	flags := uint32(mouseeventfAbsolute | mouseeventfVirtualDesk)
	inputs := []winMouseInput{
		{typ: inputMouse, mi: mouseInput{dx: nx, dy: ny, dwFlags: flags | mouseeventfMove}},
		{typ: inputMouse, mi: mouseInput{dx: nx, dy: ny, dwFlags: flags | mouseeventfLeftdown}},
		{typ: inputMouse, mi: mouseInput{dx: nx, dy: ny, dwFlags: flags | mouseeventfLeftup}},
	}
	sent, _, _ := procSendInput.Call(uintptr(len(inputs)), uintptr(unsafe.Pointer(&inputs[0])), uintptr(unsafe.Sizeof(winMouseInput{})))
	return int(sent) == len(inputs)
}

// virtualDesktopNormalized 把虚拟桌面绝对坐标换算成 SendInput 的 0..65535。
// 副屏在主屏左侧时 left/x 为负，全程用 int64 计算，避免负值经 uintptr 转换
// 变成天文数字把点击送错位置。
func virtualDesktopNormalized(x, y, left, top, spanX, spanY int32) (int32, int32) {
	return int32(int64(x-left) * 65535 / int64(spanX-1)),
		int32(int64(y-top) * 65535 / int64(spanY-1))
}

func callBool(proc *syscall.LazyProc, args ...uintptr) bool {
	r1, _, _ := proc.Call(args...)
	return r1 != 0
}

func findWindowByTitle(titleKeyword string, wait time.Duration) (uintptr, bool) {
	keyword := strings.ToLower(strings.TrimSpace(titleKeyword))
	if keyword == "" {
		return 0, false
	}
	deadline := time.Now().Add(wait)
	for {
		if hwnd := scanWindowByTitle(keyword); hwnd != 0 {
			return hwnd, true
		}
		if time.Now().After(deadline) {
			return 0, false
		}
		time.Sleep(300 * time.Millisecond)
	}
}

// 窗口枚举回调只注册一次并复用。syscall.NewCallback 每次调用都会占用
// Go 运行时回调表里的一个槽位（上限 cb_max=2000，进程内永不回收），而
// findWindowByTitle 每 300ms 轮询一次——按次新建的话，十几次调度就会把槽位
// 用光，随后进程以不可恢复的 fatal error（too many callback functions）
// 直接退出。因此改为包级回调 + 共享扫描状态。
var (
	windowScanMu      sync.Mutex
	windowScanKeyword string
	windowScanFound   uintptr
	windowScanProc    = syscall.NewCallback(func(hwnd uintptr, _ uintptr) uintptr {
		if windowScanFound != 0 {
			return 1
		}
		if !callBool(procIsWindowVisible, hwnd) {
			return 1
		}
		if strings.Contains(strings.ToLower(windowTitle(hwnd)), windowScanKeyword) {
			windowScanFound = hwnd
		}
		return 1
	})
)

// scanWindowByTitle 枚举可见顶层窗口，返回标题包含 keyword 的第一个句柄。
// 调用被 windowScanMu 串行化，共享状态只在该锁内读写。
func scanWindowByTitle(keyword string) uintptr {
	windowScanMu.Lock()
	defer windowScanMu.Unlock()
	windowScanKeyword = keyword
	windowScanFound = 0
	procEnumWindows.Call(windowScanProc, 0)
	found := windowScanFound
	windowScanFound = 0
	windowScanKeyword = ""
	return found
}

func windowTitle(hwnd uintptr) string {
	length, _, _ := procGetWindowTextLengthW.Call(hwnd)
	if length == 0 {
		return ""
	}
	buf := make([]uint16, length+1)
	procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(length+1))
	return syscall.UTF16ToString(buf)
}

func focusWindowWin(hwnd uintptr) bool {
	if callBool(procIsIconic, hwnd) {
		procShowWindow.Call(hwnd, uintptr(swRestore))
	}
	foreground, _, _ := procGetForegroundWindow.Call()
	ourThread, _, _ := procGetCurrentThreadId.Call()
	targetThread, _, _ := procGetWindowThreadProc.Call(foreground, 0)
	if foreground != 0 && foreground != hwnd && targetThread != 0 && targetThread != ourThread &&
		callBool(procAttachThreadInput, ourThread, targetThread, 1) {
		defer procAttachThreadInput.Call(ourThread, targetThread, 0)
	}
	procBringWindowToTop.Call(hwnd)
	procSetForegroundWindow.Call(hwnd)
	time.Sleep(120 * time.Millisecond)
	current, _, _ := procGetForegroundWindow.Call()
	return current == hwnd
}

// setClipboardWin 保存旧剪贴板内容，写入 text；restore() 恢复旧内容。
func setClipboardWin(text string) (func(), bool) {
	saved, hasSaved := readClipboardWin()
	if !writeClipboardWin(text) {
		return func() {}, false
	}
	restore := func() {
		if hasSaved {
			_ = writeClipboardWin(saved)
		} else {
			_ = writeClipboardWin("")
		}
	}
	return restore, true
}

func openClipboardWithRetry() bool {
	for attempt := 0; attempt < 5; attempt++ {
		if callBool(procOpenClipboard, 0) {
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return false
}

func readClipboardWin() (string, bool) {
	if !openClipboardWithRetry() {
		return "", false
	}
	defer procCloseClipboard.Call()
	if !callBool(procIsClipboardFormat, uintptr(cfUnicodeText)) {
		return "", false
	}
	handle, _, _ := procGetClipboardData.Call(uintptr(cfUnicodeText))
	if handle == 0 {
		return "", false
	}
	locked, _, _ := procGlobalLock.Call(handle)
	if locked == 0 {
		return "", false
	}
	defer procGlobalUnlock.Call(handle)
	size, _, _ := procGlobalSize.Call(handle)
	if size == 0 || size > 1<<24 {
		return "", false
	}
	buf := make([]uint16, size/2)
	procRtlMoveMemory.Call(uintptr(unsafe.Pointer(&buf[0])), locked, size)
	return syscall.UTF16ToString(buf), true
}

func writeClipboardWin(text string) bool {
	if !openClipboardWithRetry() {
		return false
	}
	defer procCloseClipboard.Call()
	procEmptyClipboard.Call()
	encoded, err := syscall.UTF16FromString(text)
	if err != nil {
		return false
	}
	size := uintptr(len(encoded) * 2)
	handle, _, _ := procGlobalAlloc.Call(uintptr(gmemFixed), size)
	if handle == 0 {
		return false
	}
	procRtlMoveMemory.Call(handle, uintptr(unsafe.Pointer(&encoded[0])), size)
	return callBool(procSetClipboardData, uintptr(cfUnicodeText), handle)
}

const (
	keyeventfUnicode   = 0x0004
	keyeventfUnicodeUp = 0x0008
	inputMouse         = 0
	inputKeyboard      = 1
)

type keyboardInput struct {
	wVk, wScan uint16
	dwFlags    uint32
	time       uint32
	extra      uintptr
}

type winInput struct {
	typ uint32
	_   [4]byte
	ki  keyboardInput
	// INPUT 是 type + 联合体，联合体大小取最大成员 MOUSEINPUT(32)，
	// 因此 64 位下 INPUT 固定 40 字节。SendInput 要求 cbSize 精确等于它，
	// 传 32 会直接返回 0（事件被丢弃），这里补齐到 40。
	_ [8]byte
}

// mouseInput 对应 MOUSEINPUT（32 字节）；winMouseInput 是带 union 对齐的 INPUT。
type mouseInput struct {
	dx, dy    int32
	mouseData uint32
	dwFlags   uint32
	time      uint32
	extra     uintptr
}

type winMouseInput struct {
	typ uint32
	_   [4]byte
	mi  mouseInput
}

// typeTextWin 用 SendInput 的 KEYEVENTF_UNICODE 直接把文本作为键盘输入
// 注入（绕过剪贴板与输入法）。文本较长时仍很快（每字符两个事件）。
// 与组合键一样，必须先确认目标窗口在前台。
func typeTextWin(hwnd uintptr, text string) bool {
	if !ensureForeground(hwnd) {
		return false
	}
	runes := []rune(text)
	inputs := make([]winInput, 0, len(runes)*2)
	for _, r := range runes {
		units := []uint16{uint16(r)}
		if r > 0xFFFF {
			r -= 0x10000
			units = []uint16{uint16(0xD800 + (r >> 10)), uint16(0xDC00 + (r & 0x3FF))}
		}
		for _, unit := range units {
			inputs = append(inputs,
				winInput{typ: inputKeyboard, ki: keyboardInput{wScan: unit, dwFlags: keyeventfUnicode}},
				winInput{typ: inputKeyboard, ki: keyboardInput{wScan: unit, dwFlags: keyeventfUnicode | keyeventfUnicodeUp}},
			)
		}
	}
	if len(inputs) == 0 {
		return true
	}
	sent, _, _ := procSendInput.Call(uintptr(len(inputs)), uintptr(unsafe.Pointer(&inputs[0])), uintptr(unsafe.Sizeof(winInput{})))
	return int(sent) == len(inputs)
}

// foregroundIs 判断 hwnd 是否当前前台窗口。键盘事件没有目标窗口参数，
// 只会进前台线程的输入队列，所以每次按键前都必须确认这一点。
func foregroundIs(hwnd uintptr) bool {
	if hwnd == 0 {
		return false
	}
	current, _, _ := procGetForegroundWindow.Call()
	return current == hwnd
}

// ensureForeground 确认 hwnd 是前台窗口；不是就尝试切一次再确认。
func ensureForeground(hwnd uintptr) bool {
	if foregroundIs(hwnd) {
		return true
	}
	if !focusWindowWin(hwnd) {
		return false
	}
	return foregroundIs(hwnd)
}

func keyInput(vk uint16, flags uint32) winInput {
	return winInput{typ: inputKeyboard, ki: keyboardInput{wVk: vk, dwFlags: flags}}
}

// releaseModifiers 补发修饰键抬起：投递不完整时防止 Ctrl 逻辑上一直按住
// （那样用户之后正常按 A 就变成了 Ctrl+A）。
func releaseModifiers(mods []uint16) {
	if len(mods) == 0 {
		return
	}
	inputs := make([]winInput, 0, len(mods))
	for index := len(mods) - 1; index >= 0; index-- {
		inputs = append(inputs, keyInput(mods[index], keyeventfKeyup))
	}
	procSendInput.Call(uintptr(len(inputs)), uintptr(unsafe.Pointer(&inputs[0])), uintptr(unsafe.Sizeof(winInput{})))
}

// sendKeyCombo 在目标窗口确实是前台窗口时，把「修饰键按下 → 键按下/抬起
// → 修饰键抬起」作为一次 SendInput 批量投递。
//
// 为什么必须这样：
//  1. 不校验前台就发键，按键会落到当时的前台窗口（别的应用、托盘面板、
//     输入法候选框），Ctrl+A 会全选别人的文字，Ctrl+N 会在编辑器里新建文件；
//  2. 修饰键与主键分多次调用时，中途进程退出或被钩子吞掉 keyup，Ctrl 会
//     一直处于按下状态，用户之后的普通按键就变成 Ctrl+组合键。
func sendKeyCombo(hwnd uintptr, vk uint16, mods ...uint16) bool {
	if !ensureForeground(hwnd) {
		return false
	}
	inputs := make([]winInput, 0, len(mods)*2+2)
	for _, mod := range mods {
		inputs = append(inputs, keyInput(mod, 0))
	}
	inputs = append(inputs, keyInput(vk, 0), keyInput(vk, keyeventfKeyup))
	for index := len(mods) - 1; index >= 0; index-- {
		inputs = append(inputs, keyInput(mods[index], keyeventfKeyup))
	}
	sent, _, _ := procSendInput.Call(uintptr(len(inputs)), uintptr(unsafe.Pointer(&inputs[0])), uintptr(unsafe.Sizeof(winInput{})))
	if int(sent) != len(inputs) {
		releaseModifiers(mods)
		return false
	}
	return true
}

// pasteClipboardWin 在目标窗口前台时发送 Ctrl+V。
func pasteClipboardWin(hwnd uintptr) bool { return sendKeyCombo(hwnd, vkV, vkControl) }

// pressEnterWin 在目标窗口前台时发送 Enter。
func pressEnterWin(hwnd uintptr) bool { return sendKeyCombo(hwnd, vkReturn) }

// pressSelectAllWin 在目标窗口前台时发送 Ctrl+A（输入框聚焦后全选旧草稿）。
func pressSelectAllWin(hwnd uintptr) bool { return sendKeyCombo(hwnd, vkA, vkControl) }

// pressNewTaskWin 发送 Ctrl+N：ZCode 新建会话（工作区已由
// --open-workspace 切换）。
func pressNewTaskWin(hwnd uintptr) bool { return sendKeyCombo(hwnd, vkN, vkControl) }

// pressCtrlEnterWin 发送 Ctrl+Enter（部分客户端以此发送）。
func pressCtrlEnterWin(hwnd uintptr) bool { return sendKeyCombo(hwnd, vkReturn, vkControl) }
