//go:build windows

// Package uia 是最小 Windows UI Automation 桥：按可访问性名称查找元素并
// Invoke/聚焦。用于在 ZCode 桌面端「按名字点按钮」（如「新的任务」），
// 避免依赖会被 webview 吞掉的全局快捷键与坐标点击。
package uia

import (
	"fmt"
	"syscall"
	"unsafe"
)

var (
	user32          = syscall.NewLazyDLL("user32.dll")
	ole32           = syscall.NewLazyDLL("ole32.dll")
	oleaut32        = syscall.NewLazyDLL("oleaut32.dll")
	kernel32        = syscall.NewLazyDLL("kernel32.dll")
	ntdll           = syscall.NewLazyDLL("ntdll.dll")
	procCoInit      = ole32.NewProc("CoInitializeEx")
	procCoCreate    = ole32.NewProc("CoCreateInstance")
	procSysAllocStr = oleaut32.NewProc("SysAllocString")
	procSysFreeStr  = oleaut32.NewProc("SysFreeString")
	procRtlMove     = ntdll.NewProc("RtlMoveMemory")
	procLstrlenW    = kernel32.NewProc("lstrlenW")
)

// readPtr 用 RtlMoveMemory 读取内存里的指针值，避免 uintptr→unsafe.Pointer
// 转换（go vet unsafeptr）。
// pressEnter 向当前焦点发送一次回车（激活聚焦的按钮/链接）。
func pressEnter() {
	const vkReturn = 0x0D
	procKeybdEvent.Call(vkReturn, 0, 0, 0)
	procKeybdEvent.Call(vkReturn, 0, 2, 0) // KEYEVENTF_KEYUP
}

var procKeybdEvent = user32.NewProc("keybd_event")

func readPtr(src uintptr) uintptr {
	var out uintptr
	procRtlMove.Call(uintptr(unsafe.Pointer(&out)), src, unsafe.Sizeof(out))
	return out
}

// readUTF16 从 BSTR 指针拷贝出字符串（lstrlenW 定长 + RtlMoveMemory）。
func readUTF16(src uintptr) string {
	if src == 0 {
		return ""
	}
	length, _, _ := procLstrlenW.Call(src)
	if length == 0 || length > 1<<20 {
		return ""
	}
	buf := make([]uint16, length+1)
	procRtlMove.Call(uintptr(unsafe.Pointer(&buf[0])), src, (length+1)*2)
	return syscall.UTF16ToString(buf)
}

type guid struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

var (
	clsidCUIAutomation = guid{0xff48dba4, 0x60ef, 0x4201, [8]byte{0xaa, 0x87, 0x54, 0x10, 0x3e, 0xef, 0x59, 0x4e}}
	iidIUIAutomation   = guid{0x30cbe57d, 0xd9d0, 0x452a, [8]byte{0xab, 0x13, 0x7a, 0xc5, 0xac, 0x48, 0x25, 0xee}}
)

const (
	coinitApartmentThreaded = 0x2
	clsctxInprocServer      = 0x1
	treeScopeDescendants    = 0x4

	uiaNamePropertyId        = 30005
	uiaControlTypePropertyId = 30003
	uiaValueValuePropertyId  = 30045
	uiaInvokePatternId       = 10000
	uiaValuePatternId        = 10002
	uiaLegacyPatternId       = 10020
	vtBstr                   = 8
	vtI4                     = 3

	controlTypeButton    = 50000
	controlTypeEdit      = 50004
	controlTypeHyperlink = 50005
	controlTypeMenuItem  = 50012
	controlTypeTabItem   = 50019
	controlTypeDocument  = 50030

	// IUIAutomation 方法序号（IUnknown 3 + 之后）
	vtElementFromHandle    = 6
	vtGetFocusedElement    = 8
	vtGetControlViewWalker = 14
	vtCreateTrueCondition  = 21
	// IUIAutomationElement 方法序号
	vtElementFindAll     = 6
	vtElementGetProperty = 10
	vtElementGetPattern  = 16
	vtElementSetFocus    = 3
	// IUIAutomationTreeWalker
	vtWalkerGetParent = 3
	// IUIAutomationElementArray
	vtArrayLength     = 3
	vtArrayGetElement = 4
	// IUIAutomationInvokePattern
	vtInvoke = 3
	// IUIAutomationValuePattern
	vtValueSetValue = 3
)

func hrFailed(hr uintptr) bool { return int32(hr) < 0 }

func comCall(obj uintptr, index int, args ...uintptr) (uintptr, error) {
	if obj == 0 {
		return 0, fmt.Errorf("uia: nil interface")
	}
	vtable := readPtr(obj)
	method := readPtr(vtable + uintptr(index)*unsafe.Sizeof(uintptr(0)))
	callArgs := make([]uintptr, 0, len(args)+1)
	callArgs = append(callArgs, obj)
	callArgs = append(callArgs, args...)
	r1, _, _ := syscall.SyscallN(method, callArgs...)
	if hrFailed(r1) {
		return r1, fmt.Errorf("uia: COM call %d failed: 0x%x", index, uint32(r1))
	}
	return r1, nil
}

// variant 是 24 字节的 VARIANT（x64），只用到 VT_BSTR / VT_I4。
type variant struct {
	vt       uint16
	reserved [3]uint16
	value    uintptr
	_        [8]byte
}

func newBstr(s string) (uintptr, func()) {
	ptr, err := syscall.UTF16PtrFromString(s)
	if err != nil {
		return 0, func() {}
	}
	bstr, _, _ := procSysAllocStr.Call(uintptr(unsafe.Pointer(ptr)))
	return bstr, func() { procSysFreeStr.Call(bstr) }
}

// automation 持有 IUIAutomation 指针，用完必须 Release。
type automation struct{ ptr uintptr }

func newAutomation() (*automation, error) {
	procCoInit.Call(0, coinitApartmentThreaded)
	var ptr uintptr
	hr, _, _ := procCoCreate.Call(
		uintptr(unsafe.Pointer(&clsidCUIAutomation)),
		0, uintptr(clsctxInprocServer),
		uintptr(unsafe.Pointer(&iidIUIAutomation)),
		uintptr(unsafe.Pointer(&ptr)))
	if hrFailed(hr) || ptr == 0 {
		return nil, fmt.Errorf("uia: create IUIAutomation failed: 0x%x", uint32(hr))
	}
	return &automation{ptr: ptr}, nil
}

func (a *automation) release() { _ = release(a.ptr) }

func release(obj uintptr) error {
	_, err := comCall(obj, 2)
	return err
}

// Names 返回窗口子树里前 limit 个非空可访问性名称（诊断用）。
func Names(hwnd uintptr, limit int) ([]string, int, error) {
	a, err := newAutomation()
	if err != nil {
		return nil, 0, err
	}
	defer a.release()
	var root uintptr
	if _, err := comCall(a.ptr, vtElementFromHandle, hwnd, uintptr(unsafe.Pointer(&root))); err != nil {
		return nil, 0, err
	}
	defer release(root)
	var cond uintptr
	if _, err := comCall(a.ptr, vtCreateTrueCondition, uintptr(unsafe.Pointer(&cond))); err != nil {
		return nil, 0, err
	}
	defer release(cond)
	var found uintptr
	if _, err := comCall(root, vtElementFindAll, treeScopeDescendants, cond, uintptr(unsafe.Pointer(&found))); err != nil {
		return nil, 0, err
	}
	if found == 0 {
		return nil, 0, nil
	}
	defer release(found)
	var length int32
	if _, err := comCall(found, vtArrayLength, uintptr(unsafe.Pointer(&length))); err != nil {
		return nil, 0, err
	}
	total := int(length)
	var names []string
	for i := 0; i < total && len(names) < limit; i++ {
		var element uintptr
		if _, err := comCall(found, vtArrayGetElement, uintptr(i), uintptr(unsafe.Pointer(&element))); err != nil || element == 0 {
			continue
		}
		if name := currentName(element); name != "" {
			names = append(names, name)
		}
		release(element)
	}
	return names, total, nil
}

// InvokeByName 在窗口子树里找到可访问性名称包含 namePart 的元素并 Invoke
// （或退而 SetFocus）。返回命中的完整名称，便于日志。
func InvokeByName(hwnd uintptr, namePart string) (string, error) {
	a, err := newAutomation()
	if err != nil {
		return "", err
	}
	defer a.release()

	var root uintptr
	if _, err := comCall(a.ptr, vtElementFromHandle, hwnd, uintptr(unsafe.Pointer(&root))); err != nil {
		return "", err
	}
	defer release(root)

	var cond uintptr
	if _, err := comCall(a.ptr, vtCreateTrueCondition, uintptr(unsafe.Pointer(&cond))); err != nil {
		return "", err
	}
	defer release(cond)

	var found uintptr
	if _, err := comCall(root, vtElementFindAll, treeScopeDescendants, cond, uintptr(unsafe.Pointer(&found))); err != nil {
		return "", err
	}
	if found == 0 {
		return "", fmt.Errorf("uia: no elements")
	}
	defer release(found)

	var length int32
	if _, err := comCall(found, vtArrayLength, uintptr(unsafe.Pointer(&length))); err != nil {
		return "", err
	}
	count := int(length)
	var best uintptr
	var bestName string
	bestScore := 0
	for i := 0; i < count; i++ {
		var element uintptr
		if _, err := comCall(found, vtArrayGetElement, uintptr(i), uintptr(unsafe.Pointer(&element))); err != nil || element == 0 {
			continue
		}
		name := currentName(element)
		score := nameMatchScore(name, namePart)
		if score > 0 && interactiveType(controlType(element)) {
			score++
		}
		if score == 0 || score <= bestScore {
			release(element)
			continue
		}
		if best != 0 {
			release(best)
		}
		best, bestName, bestScore = element, name, score
	}
	if best == 0 {
		return "", fmt.Errorf("uia: element %q not found", namePart)
	}
	if err := invokeElement(best); err != nil {
		if err := legacyDefaultAction(best); err != nil {
			// 最终回退：可交互类型聚焦后发 Enter（链接/按钮的标准键盘激活）。
			switch controlType(best) {
			case controlTypeButton, controlTypeHyperlink, controlTypeMenuItem, controlTypeTabItem:
				_, _ = comCall(best, vtElementSetFocus)
				pressEnter()
			default:
				release(best)
				return "", fmt.Errorf("uia: element %q cannot be activated (type %d)", bestName, controlType(best))
			}
		}
	}
	release(best)
	return bestName, nil
}

// InvokeInRow 在侧栏某一行内点击操作按钮。ZCode 4 的每个项目行都有一组
// 同名操作按钮（更多/查看文件/新建任务），全局按名称查找会落到别的项目；
// 这里先用行名称（项目名）定位行锚点，再沿控件视图父节点进入行容器，
// 只在该容器内找按钮。
func InvokeInRow(hwnd uintptr, rowName, buttonName string) (string, error) {
	a, err := newAutomation()
	if err != nil {
		return "", err
	}
	defer a.release()

	var root uintptr
	if _, err := comCall(a.ptr, vtElementFromHandle, hwnd, uintptr(unsafe.Pointer(&root))); err != nil {
		return "", err
	}
	defer release(root)

	anchor, err := findExactButton(a, root, rowName)
	if err != nil {
		return "", err
	}
	if anchor == 0 {
		return "", fmt.Errorf("uia: row %q not found", rowName)
	}
	defer release(anchor)

	var walker uintptr
	if _, err := comCall(a.ptr, vtGetControlViewWalker, uintptr(unsafe.Pointer(&walker))); err != nil {
		return "", err
	}
	if walker == 0 {
		return "", fmt.Errorf("uia: tree walker unavailable")
	}
	defer release(walker)

	// 行容器可能包一层到两层；在最多三个祖先里找按钮。
	parent := anchor
	for depth := 0; depth < 3; depth++ {
		var next uintptr
		if _, err := comCall(walker, vtWalkerGetParent, parent, uintptr(unsafe.Pointer(&next))); err != nil || next == 0 {
			break
		}
		if depth > 0 {
			release(parent)
		}
		parent = next
		target, targetName, err := findInvokable(a, parent, buttonName)
		if err != nil {
			continue
		}
		if target == 0 {
			continue
		}
		if err := invokeElement(target); err != nil {
			if err := legacyDefaultAction(target); err != nil {
				switch controlType(target) {
				case controlTypeButton, controlTypeHyperlink, controlTypeMenuItem, controlTypeTabItem:
					_, _ = comCall(target, vtElementSetFocus)
					pressEnter()
				default:
					release(target)
					continue
				}
			}
		}
		release(target)
		if parent != anchor {
			release(parent)
		}
		return targetName, nil
	}
	if parent != anchor {
		release(parent)
	}
	return "", fmt.Errorf("uia: %q not found in row %q", buttonName, rowName)
}

// findExactButton 找到名称完全等于 want、且可点击的按钮（项目行锚点）。
func findExactButton(a *automation, root uintptr, want string) (uintptr, error) {
	var cond uintptr
	if _, err := comCall(a.ptr, vtCreateTrueCondition, uintptr(unsafe.Pointer(&cond))); err != nil {
		return 0, err
	}
	defer release(cond)
	var found uintptr
	if _, err := comCall(root, vtElementFindAll, treeScopeDescendants, cond, uintptr(unsafe.Pointer(&found))); err != nil {
		return 0, err
	}
	if found == 0 {
		return 0, nil
	}
	defer release(found)
	var length int32
	if _, err := comCall(found, vtArrayLength, uintptr(unsafe.Pointer(&length))); err != nil {
		return 0, err
	}
	for i := 0; i < int(length); i++ {
		var element uintptr
		if _, err := comCall(found, vtArrayGetElement, uintptr(i), uintptr(unsafe.Pointer(&element))); err != nil || element == 0 {
			continue
		}
		if interactiveType(controlType(element)) && trimSpace(currentName(element)) == trimSpace(want) {
			return element, nil
		}
		release(element)
	}
	return 0, nil
}

// findInvokable 在子树内按名称打分找可交互元素，返回元素与完整名称。
func findInvokable(a *automation, root uintptr, namePart string) (uintptr, string, error) {
	var cond uintptr
	if _, err := comCall(a.ptr, vtCreateTrueCondition, uintptr(unsafe.Pointer(&cond))); err != nil {
		return 0, "", err
	}
	defer release(cond)
	var found uintptr
	if _, err := comCall(root, vtElementFindAll, treeScopeDescendants, cond, uintptr(unsafe.Pointer(&found))); err != nil {
		return 0, "", err
	}
	if found == 0 {
		return 0, "", nil
	}
	defer release(found)
	var length int32
	if _, err := comCall(found, vtArrayLength, uintptr(unsafe.Pointer(&length))); err != nil {
		return 0, "", err
	}
	var best uintptr
	var bestName string
	bestScore := 0
	for i := 0; i < int(length); i++ {
		var element uintptr
		if _, err := comCall(found, vtArrayGetElement, uintptr(i), uintptr(unsafe.Pointer(&element))); err != nil || element == 0 {
			continue
		}
		name := currentName(element)
		score := nameMatchScore(name, namePart)
		if score > 0 && interactiveType(controlType(element)) {
			score++
		}
		if score == 0 || score <= bestScore {
			release(element)
			continue
		}
		if best != 0 {
			release(best)
		}
		best, bestName, bestScore = element, name, score
	}
	return best, bestName, nil
}

func currentName(element uintptr) string {
	var value variant
	if _, err := comCall(element, vtElementGetProperty, uiaNamePropertyId, uintptr(unsafe.Pointer(&value))); err != nil {
		return ""
	}
	if value.vt != vtBstr || value.value == 0 {
		return ""
	}
	return readUTF16(value.value)
}

// interactiveType 判断 ControlType 是否可点击。
func interactiveType(ct int) bool {
	switch ct {
	case controlTypeButton, controlTypeHyperlink, controlTypeMenuItem, controlTypeTabItem:
		return true
	}
	return false
}

// controlType 读取元素 ControlType。
func controlType(element uintptr) int {
	var value variant
	if _, err := comCall(element, vtElementGetProperty, uiaControlTypePropertyId, uintptr(unsafe.Pointer(&value))); err != nil {
		return 0
	}
	if value.vt != vtI4 {
		return 0
	}
	return int(int32(value.value))
}

// legacyDefaultAction 调用 LegacyIAccessiblePattern.DoDefaultAction。
func legacyDefaultAction(element uintptr) error {
	var pattern uintptr
	if _, err := comCall(element, vtElementGetPattern, uiaLegacyPatternId, uintptr(unsafe.Pointer(&pattern))); err != nil {
		return err
	}
	if pattern == 0 {
		return fmt.Errorf("uia: no legacy pattern")
	}
	defer release(pattern)
	_, err := comCall(pattern, 3) // DoDefaultAction
	return err
}

func invokeElement(element uintptr) error {
	var pattern uintptr
	if _, err := comCall(element, vtElementGetPattern, uiaInvokePatternId, uintptr(unsafe.Pointer(&pattern))); err != nil {
		return err
	}
	if pattern == 0 {
		return fmt.Errorf("uia: no invoke pattern")
	}
	defer release(pattern)
	_, err := comCall(pattern, vtInvoke)
	return err
}

// nameMatchScore 给可访问性名称与目标的匹配打分：
//
//	2 = 完全相同；1 = 目标+快捷键等短后缀；0 = 不匹配。
//
// 只在短名称（<= 目标+24 字节）上做前缀匹配，避免命中聊天正文里出现的
// 关键词（例如对话内容里提到「新建任务」）。
func nameMatchScore(name, want string) int {
	name = trimSpace(name)
	if name == "" {
		return 0
	}
	if name == want {
		return 2
	}
	if len(name) <= len(want)+24 && len(name) > len(want) && hasPrefixFold(name, want) {
		return 1
	}
	return 0
}

func hasPrefixFold(s, prefix string) bool {
	return len(s) >= len(prefix) && toLower(s[:len(prefix)]) == toLower(prefix)
}

func trimSpace(s string) string {
	for len(s) > 0 && (s[0] == ' ' || s[0] == '	') {
		s = s[1:]
	}
	for len(s) > 0 && (s[len(s)-1] == ' ' || s[len(s)-1] == '	') {
		s = s[:len(s)-1]
	}
	return s
}

func toLower(s string) string {
	b := []byte(s)
	for i := range b {
		if b[i] >= 'A' && b[i] <= 'Z' {
			b[i] += 'a' - 'A'
		}
	}
	return string(b)
}

// FocusFirstEdit 聚焦第一个可编辑控件（Edit/Document），用于新建任务后
// 把焦点交给输入框。返回命中的元素名称。
func FocusFirstEdit(hwnd uintptr) (string, error) {
	a, err := newAutomation()
	if err != nil {
		return "", err
	}
	defer a.release()
	var root uintptr
	if _, err := comCall(a.ptr, vtElementFromHandle, hwnd, uintptr(unsafe.Pointer(&root))); err != nil {
		return "", err
	}
	defer release(root)
	var cond uintptr
	if _, err := comCall(a.ptr, vtCreateTrueCondition, uintptr(unsafe.Pointer(&cond))); err != nil {
		return "", err
	}
	defer release(cond)
	var found uintptr
	if _, err := comCall(root, vtElementFindAll, treeScopeDescendants, cond, uintptr(unsafe.Pointer(&found))); err != nil {
		return "", err
	}
	if found == 0 {
		return "", fmt.Errorf("uia: no elements")
	}
	defer release(found)
	var length int32
	if _, err := comCall(found, vtArrayLength, uintptr(unsafe.Pointer(&length))); err != nil {
		return "", err
	}
	for i := 0; i < int(length); i++ {
		var element uintptr
		if _, err := comCall(found, vtArrayGetElement, uintptr(i), uintptr(unsafe.Pointer(&element))); err != nil || element == 0 {
			continue
		}
		ct := controlType(element)
		if ct == controlTypeEdit || ct == controlTypeDocument {
			name := currentName(element)
			_, _ = comCall(element, vtElementSetFocus)
			release(element)
			return name, nil
		}
		release(element)
	}
	return "", fmt.Errorf("uia: no editable element")
}

// FocusByContains 聚焦名称包含 part 且长度不超过 part+maxExtra 的元素。
// 用于按输入框占位文案聚焦（Chromium 的 Edit 名称常是占位文本）。
func FocusByContains(hwnd uintptr, part string, maxExtra int) (string, error) {
	a, err := newAutomation()
	if err != nil {
		return "", err
	}
	defer a.release()
	var root uintptr
	if _, err := comCall(a.ptr, vtElementFromHandle, hwnd, uintptr(unsafe.Pointer(&root))); err != nil {
		return "", err
	}
	defer release(root)
	var cond uintptr
	if _, err := comCall(a.ptr, vtCreateTrueCondition, uintptr(unsafe.Pointer(&cond))); err != nil {
		return "", err
	}
	defer release(cond)
	var found uintptr
	if _, err := comCall(root, vtElementFindAll, treeScopeDescendants, cond, uintptr(unsafe.Pointer(&found))); err != nil {
		return "", err
	}
	if found == 0 {
		return "", fmt.Errorf("uia: no elements")
	}
	defer release(found)
	var length int32
	if _, err := comCall(found, vtArrayLength, uintptr(unsafe.Pointer(&length))); err != nil {
		return "", err
	}
	for i := 0; i < int(length); i++ {
		var element uintptr
		if _, err := comCall(found, vtArrayGetElement, uintptr(i), uintptr(unsafe.Pointer(&element))); err != nil || element == 0 {
			continue
		}
		name := currentName(element)
		ct := controlType(element)
		if containsFold(name, part) && len(name) <= len(part)+maxExtra && (ct == controlTypeEdit || ct == controlTypeDocument) {
			_, _ = comCall(element, vtElementSetFocus)
			release(element)
			return name, nil
		}
		release(element)
	}
	return "", fmt.Errorf("uia: editable containing %q not found", part)
}

// FocusedEditValue 读取当前焦点元素的文本（粘贴校验用，不会误读其它输入框）。
func FocusedEditValue(hwnd uintptr) (string, bool) {
	a, err := newAutomation()
	if err != nil {
		return "", false
	}
	defer a.release()
	var element uintptr
	if _, err := comCall(a.ptr, vtGetFocusedElement, uintptr(unsafe.Pointer(&element))); err != nil || element == 0 {
		return "", false
	}
	defer release(element)
	ct := controlType(element)
	if ct != controlTypeEdit && ct != controlTypeDocument {
		return "", false
	}
	var value variant
	if _, err := comCall(element, vtElementGetProperty, uiaValueValuePropertyId, uintptr(unsafe.Pointer(&value))); err != nil {
		return "", false
	}
	if value.vt != vtBstr || value.value == 0 {
		return "", true
	}
	return readUTF16(value.value), true
}

// FirstEditValue 读取第一个可编辑控件当前的文本（ValuePattern/Value 属性）。
// 用于粘贴后验证内容是否真的落进输入框。
func FirstEditValue(hwnd uintptr) (string, bool) {
	a, err := newAutomation()
	if err != nil {
		return "", false
	}
	defer a.release()
	var root uintptr
	if _, err := comCall(a.ptr, vtElementFromHandle, hwnd, uintptr(unsafe.Pointer(&root))); err != nil {
		return "", false
	}
	defer release(root)
	var cond uintptr
	if _, err := comCall(a.ptr, vtCreateTrueCondition, uintptr(unsafe.Pointer(&cond))); err != nil {
		return "", false
	}
	defer release(cond)
	var found uintptr
	if _, err := comCall(root, vtElementFindAll, treeScopeDescendants, cond, uintptr(unsafe.Pointer(&found))); err != nil {
		return "", false
	}
	if found == 0 {
		return "", false
	}
	defer release(found)
	var length int32
	if _, err := comCall(found, vtArrayLength, uintptr(unsafe.Pointer(&length))); err != nil {
		return "", false
	}
	for i := 0; i < int(length); i++ {
		var element uintptr
		if _, err := comCall(found, vtArrayGetElement, uintptr(i), uintptr(unsafe.Pointer(&element))); err != nil || element == 0 {
			continue
		}
		ct := controlType(element)
		if ct != controlTypeEdit && ct != controlTypeDocument {
			release(element)
			continue
		}
		var value variant
		if _, err := comCall(element, vtElementGetProperty, uiaValueValuePropertyId, uintptr(unsafe.Pointer(&value))); err == nil && value.vt == vtBstr && value.value != 0 {
			text := readUTF16(value.value)
			release(element)
			return text, true
		}
		release(element)
	}
	return "", false
}

// FocusByName 把名称匹配 namePart 的元素设为焦点（不点击）。用于把键盘
// 焦点从内嵌 webview 移回应用侧栏，再发送应用级快捷键。
func FocusByName(hwnd uintptr, namePart string) (string, error) {
	a, err := newAutomation()
	if err != nil {
		return "", err
	}
	defer a.release()
	var root uintptr
	if _, err := comCall(a.ptr, vtElementFromHandle, hwnd, uintptr(unsafe.Pointer(&root))); err != nil {
		return "", err
	}
	defer release(root)
	var cond uintptr
	if _, err := comCall(a.ptr, vtCreateTrueCondition, uintptr(unsafe.Pointer(&cond))); err != nil {
		return "", err
	}
	defer release(cond)
	var found uintptr
	if _, err := comCall(root, vtElementFindAll, treeScopeDescendants, cond, uintptr(unsafe.Pointer(&found))); err != nil {
		return "", err
	}
	if found == 0 {
		return "", fmt.Errorf("uia: no elements")
	}
	defer release(found)
	var length int32
	if _, err := comCall(found, vtArrayLength, uintptr(unsafe.Pointer(&length))); err != nil {
		return "", err
	}
	bestScore := 0
	var best uintptr
	var bestName string
	for i := 0; i < int(length); i++ {
		var element uintptr
		if _, err := comCall(found, vtArrayGetElement, uintptr(i), uintptr(unsafe.Pointer(&element))); err != nil || element == 0 {
			continue
		}
		name := currentName(element)
		score := nameMatchScore(name, namePart)
		if score > bestScore {
			if best != 0 {
				release(best)
			}
			best, bestName, bestScore = element, name, score
		} else {
			release(element)
		}
	}
	if best == 0 {
		return "", fmt.Errorf("uia: element %q not found", namePart)
	}
	defer release(best)
	_, _ = comCall(best, vtElementSetFocus)
	return bestName, nil
}

// EditValues 列出当前窗口里所有可编辑控件的序号、名称与文本（诊断用）。
func EditValues(hwnd uintptr) ([]string, error) {
	elements, err := editElements(hwnd)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(elements))
	for index, element := range elements {
		out = append(out, fmt.Sprintf("%d|%s|%s", index, currentName(element), elementValue(element)))
		release(element)
	}
	return out, nil
}

// SetValueByEditIndex 按可编辑控件的枚举顺序设置文本，适合没有可访问
// 名称的输入框（例如只有标签的日期框）。
func SetValueByEditIndex(hwnd uintptr, index int, value string) error {
	elements, err := editElements(hwnd)
	if err != nil {
		return err
	}
	defer func() {
		for _, element := range elements {
			release(element)
		}
	}()
	if index < 0 || index >= len(elements) {
		return fmt.Errorf("uia: edit index %d out of range (%d)", index, len(elements))
	}
	element := elements[index]
	var pattern uintptr
	if _, err := comCall(element, vtElementGetPattern, uiaValuePatternId, uintptr(unsafe.Pointer(&pattern))); err != nil {
		return err
	}
	defer release(pattern)
	bstr, free := newBstr(value)
	defer free()
	_, err = comCall(pattern, vtValueSetValue, bstr)
	return err
}

func editElements(hwnd uintptr) ([]uintptr, error) {
	a, err := newAutomation()
	if err != nil {
		return nil, err
	}
	defer a.release()
	var root uintptr
	if _, err := comCall(a.ptr, vtElementFromHandle, hwnd, uintptr(unsafe.Pointer(&root))); err != nil {
		return nil, err
	}
	defer release(root)
	var cond uintptr
	if _, err := comCall(a.ptr, vtCreateTrueCondition, uintptr(unsafe.Pointer(&cond))); err != nil {
		return nil, err
	}
	defer release(cond)
	var found uintptr
	if _, err := comCall(root, vtElementFindAll, treeScopeDescendants, cond, uintptr(unsafe.Pointer(&found))); err != nil {
		return nil, err
	}
	if found == 0 {
		return nil, fmt.Errorf("uia: no elements")
	}
	defer release(found)
	var length int32
	if _, err := comCall(found, vtArrayLength, uintptr(unsafe.Pointer(&length))); err != nil {
		return nil, err
	}
	var elements []uintptr
	for i := 0; i < int(length); i++ {
		var element uintptr
		if _, err := comCall(found, vtArrayGetElement, uintptr(i), uintptr(unsafe.Pointer(&element))); err != nil || element == 0 {
			continue
		}
		if controlType(element) != controlTypeEdit {
			release(element)
			continue
		}
		elements = append(elements, element)
	}
	return elements, nil
}

func elementValue(element uintptr) string {
	var value variant
	if _, err := comCall(element, vtElementGetProperty, uiaValueValuePropertyId, uintptr(unsafe.Pointer(&value))); err != nil {
		return ""
	}
	if value.vt != vtBstr || value.value == 0 {
		return ""
	}
	return readUTF16(value.value)
}

// containsFold 大小写不敏感子串判断。
func containsFold(haystack, needle string) bool {
	h, n := toLower(haystack), toLower(needle)
	if n == "" {
		return true
	}
	for i := 0; i+len(n) <= len(h); i++ {
		if h[i:i+len(n)] == n {
			return true
		}
	}
	return false
}

// DescribeByName 列出名称匹配 namePart 的候选元素（诊断用）：
// 返回 "name|controlType|invoke|legacy" 描述。
func DescribeByName(hwnd uintptr, namePart string, limit int) ([]string, error) {
	a, err := newAutomation()
	if err != nil {
		return nil, err
	}
	defer a.release()
	var root uintptr
	if _, err := comCall(a.ptr, vtElementFromHandle, hwnd, uintptr(unsafe.Pointer(&root))); err != nil {
		return nil, err
	}
	defer release(root)
	var cond uintptr
	if _, err := comCall(a.ptr, vtCreateTrueCondition, uintptr(unsafe.Pointer(&cond))); err != nil {
		return nil, err
	}
	defer release(cond)
	var found uintptr
	if _, err := comCall(root, vtElementFindAll, treeScopeDescendants, cond, uintptr(unsafe.Pointer(&found))); err != nil {
		return nil, err
	}
	if found == 0 {
		return nil, nil
	}
	defer release(found)
	var length int32
	if _, err := comCall(found, vtArrayLength, uintptr(unsafe.Pointer(&length))); err != nil {
		return nil, err
	}
	var out []string
	for i := 0; i < int(length) && len(out) < limit; i++ {
		var element uintptr
		if _, err := comCall(found, vtArrayGetElement, uintptr(i), uintptr(unsafe.Pointer(&element))); err != nil || element == 0 {
			continue
		}
		name := currentName(element)
		if nameMatchScore(name, namePart) == 0 {
			release(element)
			continue
		}
		invokeOK, legacyOK := "no", "no"
		if err := patternOK(element, uiaInvokePatternId); err == nil {
			invokeOK = "yes"
		}
		if err := patternOK(element, uiaLegacyPatternId); err == nil {
			legacyOK = "yes"
		}
		out = append(out, fmt.Sprintf("%s|type=%d|invoke=%s|legacy=%s", name, controlType(element), invokeOK, legacyOK))
		release(element)
	}
	return out, nil
}

func patternOK(element uintptr, patternId int) error {
	var pattern uintptr
	if _, err := comCall(element, vtElementGetPattern, uintptr(patternId), uintptr(unsafe.Pointer(&pattern))); err != nil {
		return err
	}
	if pattern == 0 {
		return fmt.Errorf("uia: nil pattern")
	}
	release(pattern)
	return nil
}
