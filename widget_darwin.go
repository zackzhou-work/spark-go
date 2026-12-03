//go:build darwin

package main

import (
	"sync"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
	"github.com/egoist/mygo"
)

type nsPoint struct{ X, Y float64 }
type nsSize struct{ Width, Height float64 }
type nsRect struct {
	Origin nsPoint
	Size   nsSize
}

var (
	darwinHoverOnce   sync.Once
	msgInitTrackingFn func(obj objc.ID, sel objc.SEL, r nsRect, options uint, owner, info objc.ID) objc.ID
)

func initDarwinTracking() {
	darwinHoverOnce.Do(func() {
		libObjC, err := purego.Dlopen("/usr/lib/libobjc.A.dylib", purego.RTLD_GLOBAL|purego.RTLD_NOW)
		if err != nil {
			return
		}
		addr, err := purego.Dlsym(libObjC, "objc_msgSend")
		if err != nil {
			return
		}
		purego.RegisterFunc(&msgInitTrackingFn, addr)
	})
}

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

// configureFloatingOverlayWindow removes AppKit's titled frame constraint and switches
// the overlay surface's tracking area to NSTrackingActiveAlways so hover states and
// pointer cursors respond even when Spark is not the active foreground app.
func configureFloatingOverlayWindow(win *mygo.Window) {
	configureFloatingWidgetWindow(win)
	if win == nil {
		return
	}
	h := win.NativeHandle()
	if h == 0 {
		return
	}
	nsWin := objc.ID(h)
	nsWin.Send(objc.RegisterName("setAcceptsMouseMovedEvents:"), uintptr(1))

	initDarwinTracking()
	if msgInitTrackingFn == nil {
		return
	}
	surfaceClass := objc.GetClass("MyGoSurfaceView")
	trackingClass := objc.GetClass("NSTrackingArea")
	if surfaceClass == 0 || trackingClass == 0 {
		return
	}
	contentView := nsWin.Send(objc.RegisterName("contentView"))
	if contentView == 0 {
		return
	}
	subviews := contentView.Send(objc.RegisterName("subviews"))
	if subviews == 0 {
		return
	}
	isKindSel := objc.RegisterName("isKindOfClass:")
	countSel := objc.RegisterName("count")
	objAtSel := objc.RegisterName("objectAtIndex:")
	trackingAreasSel := objc.RegisterName("trackingAreas")
	removeTrackingSel := objc.RegisterName("removeTrackingArea:")
	addTrackingSel := objc.RegisterName("addTrackingArea:")

	const activeAlwaysOptions = 0x01 | 0x02 | 0x04 | 0x80 | 0x200
	subCount := int(subviews.Send(countSel))
	for i := range subCount {
		sub := subviews.Send(objAtSel, uintptr(i))
		if sub == 0 || sub.Send(isKindSel, uintptr(surfaceClass)) == 0 {
			continue
		}
		areas := sub.Send(trackingAreasSel)
		areaCount := int(areas.Send(countSel))
		for j := areaCount - 1; j >= 0; j-- {
			existing := areas.Send(objAtSel, uintptr(j))
			sub.Send(removeTrackingSel, uintptr(existing))
		}
		area := msgInitTrackingFn(
			objc.ID(trackingClass).Send(objc.RegisterName("alloc")),
			objc.RegisterName("initWithRect:options:owner:userInfo:"),
			nsRect{},
			activeAlwaysOptions,
			sub,
			0,
		)
		if area != 0 {
			sub.Send(addTrackingSel, uintptr(area))
			area.Send(objc.RegisterName("release"))
		}
	}
}

// orderOverlayBelowWidget keeps the overlay window behind the floating widget window
// so the overlay's transparent shadow padding never intercepts drag clicks on the bot.
func orderOverlayBelowWidget(overlay, widget *mygo.Window) {
	if overlay == nil || widget == nil {
		return
	}
	oh, wh := overlay.NativeHandle(), widget.NativeHandle()
	if oh == 0 || wh == 0 {
		return
	}
	below := -1 // NSWindowBelow
	winNum := objc.ID(wh).Send(objc.RegisterName("windowNumber"))
	objc.ID(oh).Send(objc.RegisterName("orderWindow:relativeTo:"), uintptr(below), uintptr(winNum))
}
