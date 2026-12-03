//go:build darwin

package main

import (
	"github.com/ebitengine/purego/objc"
	"github.com/egoist/mygo"
)

// configureFloatingWidgetWindow drops AppKit's titled style mask on macOS so
// setFrame:display: is not clamped above the Dock by NSWindow's default
// constrainFrameRect:toScreen: rule.
func configureFloatingWidgetWindow(win *mygo.Window) {
	if win == nil {
		return
	}
	h := win.NativeHandle()
	if h == 0 {
		return
	}
	const nsWindowStyleMaskBorderless = 0
	objc.ID(h).Send(objc.RegisterName("setStyleMask:"), uintptr(nsWindowStyleMaskBorderless))
}
