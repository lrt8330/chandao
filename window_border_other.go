//go:build !windows

package main

import "context"

// animateWindowBorder 只在 Windows 上改 DWM 边框色；其它平台是空实现。
func animateWindowBorder(context.Context, bool) uintptr { return 0 }
