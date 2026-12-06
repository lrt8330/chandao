//go:build windows

package desktopshortcut

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	ole32            = windows.NewLazySystemDLL("ole32.dll")
	shell32          = windows.NewLazySystemDLL("shell32.dll")
	coInitializeEx   = ole32.NewProc("CoInitializeEx")
	coUninitialize   = ole32.NewProc("CoUninitialize")
	coCreateInstance = ole32.NewProc("CoCreateInstance")
	shGetFolderPathW = shell32.NewProc("SHGetFolderPathW")

	classShellLink     = windows.GUID{Data1: 0x00021401, Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
	interfaceShellLink = windows.GUID{Data1: 0x000214f9, Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
	interfacePersist   = windows.GUID{Data1: 0x0000010b, Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
)

// IUnknown 的三个方法（0–2）之后，IShellLinkW 与 IPersistFile 各自的方法在
// vtable 里的下标。
const (
	methodQueryInterface      = 0
	methodRelease             = 2
	methodGetPath             = 3
	methodLoad                = 5
	methodSave                = 6
	methodSetWorkingDirectory = 9
	methodSetIconLocation     = 17
	methodSetPath             = 20
)

// comObject 是 COM 接口指针：对象开头是 vtable，方法按 vtable 下标调用。
type comObject struct{ vtable *[21]uintptr }

// callN 按下标调用方法。指针参数到 syscall 的实参表达式里才转成 uintptr，
// 编译机据此保证它指向的对象在调用期间不被回收、不被移动；所以每个参数
// 个数写一个，不走 ...uintptr。
func (o *comObject) call0(index int) error {
	hr, _, _ := syscall.SyscallN(o.vtable[index], uintptr(unsafe.Pointer(o)))
	return comError(index, hr)
}

func (o *comObject) call1(index int, a unsafe.Pointer) error {
	hr, _, _ := syscall.SyscallN(o.vtable[index], uintptr(unsafe.Pointer(o)), uintptr(a))
	return comError(index, hr)
}

func (o *comObject) call2(index int, a unsafe.Pointer, b uintptr) error {
	hr, _, _ := syscall.SyscallN(o.vtable[index], uintptr(unsafe.Pointer(o)), uintptr(a), b)
	return comError(index, hr)
}

func (o *comObject) call2p(index int, a, b unsafe.Pointer) error {
	hr, _, _ := syscall.SyscallN(o.vtable[index], uintptr(unsafe.Pointer(o)), uintptr(a), uintptr(b))
	return comError(index, hr)
}

func (o *comObject) call4(index int, a unsafe.Pointer, b, c, d uintptr) error {
	hr, _, _ := syscall.SyscallN(o.vtable[index], uintptr(unsafe.Pointer(o)), uintptr(a), b, c, d)
	return comError(index, hr)
}

// comError 把失败的 HRESULT（负数）转成错误；指针位里的高 32 位不算。
func comError(method int, hr uintptr) error {
	if int32(hr) < 0 {
		return fmt.Errorf("COM 方法 %d: HRESULT 0x%08x", method, uint32(hr))
	}
	return nil
}

func wide(text string) (unsafe.Pointer, error) {
	value, err := windows.UTF16PtrFromString(text)
	if err != nil {
		return nil, err
	}
	return unsafe.Pointer(value), nil
}

// withCOM 在调用它的线程上初始化 COM（ShellLink 要求单线程套间），用完注销。
func withCOM(fn func() error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hr, _, _ := coInitializeEx.Call(0, 2) // COINIT_APARTMENTTHREADED
	if hr != 0 && hr != 1 {               // S_OK / S_FALSE
		return fmt.Errorf("CoInitializeEx: HRESULT 0x%08x", uint32(hr))
	}
	defer coUninitialize.Call()
	return fn()
}

func newShellLink() (link, persist *comObject, err error) {
	hr, _, _ := coCreateInstance.Call(
		uintptr(unsafe.Pointer(&classShellLink)), 0, 1, // CLSCTX_INPROC_SERVER
		uintptr(unsafe.Pointer(&interfaceShellLink)), uintptr(unsafe.Pointer(&link)))
	if int32(hr) < 0 {
		return nil, nil, fmt.Errorf("CoCreateInstance: HRESULT 0x%08x", uint32(hr))
	}
	if err := link.call2p(methodQueryInterface, unsafe.Pointer(&interfacePersist), unsafe.Pointer(&persist)); err != nil {
		link.call0(methodRelease)
		return nil, nil, err
	}
	return link, persist, nil
}

// systemDesktop 返回资源管理器实际使用的桌面目录。
func systemDesktop() (string, error) {
	var path [260]uint16
	hr, _, _ := shGetFolderPathW.Call(0, 0x10 /* CSIDL_DESKTOP */, 0, 0, uintptr(unsafe.Pointer(&path[0])))
	if int32(hr) < 0 {
		return "", fmt.Errorf("SHGetFolderPathW: HRESULT 0x%08x", uint32(hr))
	}
	return syscall.UTF16ToString(path[:]), nil
}

// writeShortcut 写出指向 target 的快捷方式：工作目录是程序所在目录，图标取
// 程序自带的，与安装程序建的图标一致，卸载时它才认得出并一并删掉。
func writeShortcut(file, target string) error {
	return withCOM(func() error {
		link, persist, err := newShellLink()
		if err != nil {
			return err
		}
		defer persist.call0(methodRelease)
		defer link.call0(methodRelease)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			return err
		}
		path, err := wide(target)
		if err != nil {
			return err
		}
		dir, err := wide(filepath.Dir(target))
		if err != nil {
			return err
		}
		if err := link.call1(methodSetPath, path); err != nil {
			return err
		}
		if err := link.call1(methodSetWorkingDirectory, dir); err != nil {
			return err
		}
		if err := link.call2(methodSetIconLocation, path, 0); err != nil {
			return err
		}
		name, err := wide(file)
		if err != nil {
			return err
		}
		return persist.call2(methodSave, name, 1)
	})
}

// shortcutTarget 读快捷方式指向的程序；文件不是快捷方式时返回错误。
func shortcutTarget(file string) (string, error) {
	var target string
	err := withCOM(func() error {
		link, persist, err := newShellLink()
		if err != nil {
			return err
		}
		defer persist.call0(methodRelease)
		defer link.call0(methodRelease)
		name, err := wide(file)
		if err != nil {
			return err
		}
		if err := persist.call2(methodLoad, name, 0); err != nil {
			return err
		}
		var path [1024]uint16
		if err := link.call4(methodGetPath, unsafe.Pointer(&path[0]), uintptr(len(path)), 0, 4 /* SLGP_RAWPATH */); err != nil {
			return err
		}
		target = syscall.UTF16ToString(path[:])
		return nil
	})
	return target, err
}
