//go:build !windows

package uia

import "errors"

// InvokeByName 非 Windows 平台不可用。
func InvokeByName(hwnd uintptr, namePart string) (string, error) {
	return "", errors.New("uia: only supported on windows")
}

// InvokeInRow 非 Windows 平台不可用。
func InvokeInRow(hwnd uintptr, rowName, buttonName string) (string, error) {
	return "", errors.New("uia: only supported on windows")
}
