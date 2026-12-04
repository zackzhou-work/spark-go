package main

import (
	"fmt"
	"math"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/zackzhou-work/spark-go/internal/monitor"
)

func (a *app) currentPalette(c *ui.Context) palette {
	if c.Theme().Dark {
		return darkPalette
	}
	return lightPalette
}

func (a *app) widgetSnapshot() widgetSnapshot {
	snap := buildWidgetSnapshot(a.groups, a.snoozed)
	a.widgetHasAlerts = len(snap.visibleAlerts) > 0
	return snap
}

func (a *app) invalidateWidget() {
	if a.widgetWin != nil {
		a.widgetWin.Invalidate()
	}
	if a.overlayWin != nil {
		a.overlayWin.Invalidate()
	}
}

// syncWidget refreshes both floating windows when widget mode is active.
func (a *app) syncWidget() {
	if !a.widgetMode {
		return
	}
	a.invalidateWidget()
	a.syncOverlay()
}

// widgetView draws the borderless Master Bot floating window, handling drag positioning
// and the native context menu.
func (a *app) widgetView(c *ui.Context) {
	c.Root().Background(ui.Transparent)
	a.reduceMotion = c.Preferences().ReduceMotion
	p := a.currentPalette(c)
	snap := a.widgetSnapshot()
	ch := a.widgetCharacter()

	scale, opacity := a.widgetAnim.current()
	if opacity <= 0.005 {
		return
	}

	stroke := ui.Hex("#FFFFFF")
	dropShadow := ui.Hex("#000000").Alpha(0.24)
	if c.Theme().Dark {
		stroke = ui.Hex("#F7F6F2")
		dropShadow = ui.Hex("#000000").Alpha(0.55)
	}

	pr := snap.prop
	pr.ring = stroke
	pr.fill = p.primary
	pr.ink = p.onPrimary
	pr.sep = stroke
	pr.sepScale = 0.08
	pr.shadow = dropShadow

	stage := ui.Box(c).Size(widgetWinSize, widgetWinSize).Center()

	stage.Children(func() {
		hit := ui.Box(c).Key("widget-hit").Size(68, 68).Center().Opacity(opacity).
			Label("Spark floating widget")

		hit.HandleInput(func(ev ui.InputEvent) bool {
			if ev.Button != 0 {
				return false
			}
			switch ev.Kind {
			case ui.InputPointerDown:
				a.widgetDragging = true
				a.dragMoved = false
				a.dragStartLocalX, a.dragStartLocalY = ev.X, ev.Y
				if a.widgetWin != nil {
					a.dragStartCursor = mygo.Screen.CursorScreenPoint()
					x, y := a.widgetWin.Position()
					a.dragStartPos = mygo.Point{X: x, Y: y}
					a.dragLastPos = a.dragStartPos
					a.dragBounds = widgetDragBounds(mygo.Screen.DisplayNearestPoint(a.dragStartCursor))
				}
				return true
			case ui.InputPointerMove:
				if !a.widgetDragging {
					return false
				}
				if a.widgetWin != nil {
					cur := mygo.Screen.CursorScreenPoint()
					offX := cur.X - a.dragStartCursor.X
					offY := cur.Y - a.dragStartCursor.Y
					if !a.dragMoved && math.Hypot(float64(offX), float64(offY)) >= widgetDragThreshold {
						a.dragMoved = true
						a.widgetHoverPeek = false
						a.overlayAnim = overlayReveal{}
						if a.overlayWin != nil && a.overlayWin.IsVisible() {
							a.overlayWin.Hide()
						}
					}
					if a.dragMoved {
						if !rectContainsPoint(a.dragBounds, cur, 0) {
							a.dragBounds = widgetDragBounds(mygo.Screen.DisplayNearestPoint(cur))
						}
						next := clampWindowPosition(mygo.Point{X: a.dragStartPos.X + offX, Y: a.dragStartPos.Y + offY}, a.dragBounds, widgetWinSize, widgetWinSize)
						if next != a.dragLastPos {
							a.dragLastPos = next
							a.widgetWin.SetBounds(mygo.Rectangle{X: next.X, Y: next.Y, Width: widgetWinSize, Height: widgetWinSize})
						}
					}
				} else if math.Hypot(float64(ev.X-a.dragStartLocalX), float64(ev.Y-a.dragStartLocalY)) >= widgetDragThreshold {
					a.dragMoved = true
				}
				return true
			case ui.InputPointerUp:
				if !a.widgetDragging {
					return false
				}
				wasDrag := a.dragMoved
				a.widgetDragging = false
				a.dragMoved = false
				if wasDrag {
					if a.widgetWin != nil {
						x, y := a.widgetWin.Position()
						a.saveWidgetPosition(x, y)
					}
					a.syncOverlay()
				}
				return true
			}
			return false
		})

		hit.ContextMenu(func(m *ui.Menu) {
			if m.Item("Open main window").Chosen() {
				a.expandFromWidget()
			}
			if m.Item("Customize widget…").Chosen() {
				a.expandFromWidget()
				a.openWidgetCharacterEditor()
			}
			m.Separator()
			if m.Item("Quit Spark").Chosen() {
				a.quitApp()
			}
		})

		hit.Children(func() {
			trackedAvatar(c, &a.widgetMoods, "widget", "Spark widget, "+widgetMoodLabel(snap.mood), ch, widgetSeed, snap.mood, pr, widgetAvatarSize*scale, false)
		})
	})
}

func widgetMoodLabel(m mood) string {
	switch m {
	case moodNeedsYou:
		return "Needs you"
	case moodWorking:
		return "Running"
	case moodToRead:
		return "Unread"
	default:
		return "All caught up"
	}
}

const (
	bubbleHeaderHeight    = 34
	bubbleActionHeight    = 32
	bubblePadding         = 12
	bubbleSectionGap      = 10
	bubbleBorder          = 2
	secondaryBubbleHeight = 56
)

// primaryBubbleHeight grows by an action row only when the session can be jumped to.
func primaryBubbleHeight(alert widgetAlert) int {
	h := 2*bubblePadding + bubbleHeaderHeight + bubbleBorder
	if alert.session.Jumpable() {
		h += bubbleSectionGap + bubbleActionHeight
	}
	return h
}

func overlayCardSize(mode overlayMode, snap widgetSnapshot) (w, h int) {
	switch mode {
	case overlayPeek:
		w = peekCardWidth
		if len(snap.peekRows) == 0 {
			return w, peekEmptyHeight
		}
		_, listH := peekListHeight(snap.peekRows)
		return w, 18 + peekHeaderHeight + 2 + listH
	case overlayBubbles:
		w = bubbleCardWidth
		n := len(snap.visibleAlerts)
		if n == 0 {
			return w, 0
		}
		h = primaryBubbleHeight(snap.visibleAlerts[0])
		if n > 1 {
			h += (n - 1) * (secondaryBubbleHeight + 8)
		}
		if snap.overflowAlerts > 0 {
			h += 26 + 8
		}
		return w, h
	default:
		return 0, 0
	}
}

const (
	overlayEnterDuration = 160 * time.Millisecond
	overlayExitDuration  = 120 * time.Millisecond
	overlaySlideOffset   = float32(8)

	winCollapseDuration    = 140 * time.Millisecond
	winExpandDuration      = 180 * time.Millisecond
	widgetCollapseDuration = 200 * time.Millisecond
	widgetCollapseDelay    = 30 * time.Millisecond
	widgetExpandDuration   = 110 * time.Millisecond
	winSlideDistance       = 10
	widgetMinScale         = float32(0.62)
)

// widgetReveal scales and fades the floating bot inside its transparent stage during
// collapse and expand transitions. Zero value renders at full size and opacity.
type widgetReveal struct {
	active  bool
	scale   float32
	opacity float32
}

func (r widgetReveal) current() (scale, opacity float32) {
	if !r.active {
		return 1, 1
	}
	return r.scale, r.opacity
}

func easeOutBackSoft(t float32) float32 {
	const c1 = 1.1
	const c3 = c1 + 1
	u := t - 1
	return 1 + c3*u*u*u + c1*u*u
}

func clamp01(v float32) float32 {
	return min(max(v, 0), 1)
}

// overlayReveal drives both Hover Peek cards and Needs-You callout bubbles through
// smooth enter and exit transitions across overlay window show/hide boundaries.
type overlayReveal struct {
	open   bool
	active bool
	mode   overlayMode
	snap   widgetSnapshot
	from   float32
	value  float32
	start  time.Time
	dur    time.Duration
}

func (r *overlayReveal) setTarget(mode overlayMode, snap widgetSnapshot, now time.Time) {
	if mode != overlayNone {
		prevMode := r.mode
		r.mode = mode
		r.snap = snap
		if r.open && prevMode == mode {
			if !r.active {
				r.active = true
				r.from = r.value
				r.start = now
				r.dur = overlayEnterDuration
			}
			return
		}
		cur := float32(0)
		if r.open && prevMode == mode {
			cur, _ = r.eval(now, false)
		} else if prevMode == overlayNone && r.active {
			cur, _ = r.eval(now, false)
		}
		r.open = true
		r.active = true
		r.from = cur
		r.start = now
		r.dur = overlayEnterDuration
		return
	}
	if !r.open {
		return
	}
	cur, _ := r.eval(now, false)
	r.open = false
	r.from = cur
	r.start = now
	r.dur = overlayExitDuration
	r.active = cur > 0.005
	if !r.active {
		r.mode = overlayNone
		r.snap = widgetSnapshot{}
	}
}

func (r *overlayReveal) eval(now time.Time, reduceMotion bool) (progress float32, animating bool) {
	if reduceMotion {
		if r.open {
			r.value = 1
			r.active = true
		} else {
			r.value = 0
			r.active = false
			r.mode = overlayNone
			r.snap = widgetSnapshot{}
		}
		return r.value, false
	}
	if !r.active {
		return r.value, false
	}
	to := bool01(r.open)
	t := float32(now.Sub(r.start)) / float32(max(r.dur, time.Millisecond))
	if t >= 1 {
		r.value = to
		if !r.open {
			r.active = false
			r.mode = overlayNone
			r.snap = widgetSnapshot{}
		}
		return r.value, false
	}
	if t < 0 {
		t = 0
	}
	r.value = r.from + (to-r.from)*ui.EaseOut(t)
	return r.value, true
}

func overlayShadowColor(dark bool) ui.Color {
	if dark {
		return ui.Hex("#000000").Alpha(0.38)
	}
	return ui.Hex("#000000").Alpha(0.08)
}

// syncOverlay positions and toggles the shared overlay window (Hover Peek or Callout
// Bubbles) without stealing keyboard focus from the user's active application.
func (a *app) syncOverlay() {
	if a.overlayWin == nil || a.widgetWin == nil || !a.widgetMode {
		return
	}
	snap := a.widgetSnapshot()
	mode := snap.activeOverlayMode(a.widgetHoverPeek)
	if mode == overlayBubbles {
		a.widgetHoverPeek = false
	}
	if a.widgetDragging && a.dragMoved {
		a.overlayAnim = overlayReveal{}
		if a.overlayWin.IsVisible() {
			a.overlayWin.Hide()
		}
		return
	}
	if mode == overlayNone {
		a.overlayAnim.setTarget(overlayNone, widgetSnapshot{}, time.Now())
		if a.overlayAnim.active && a.overlayWin.IsVisible() {
			a.overlayWin.Invalidate()
			return
		}
		if a.overlayWin.IsVisible() {
			a.overlayWin.Hide()
			a.overlayWin.SetOpacity(1)
		}
		return
	}

	a.overlayAnim.setTarget(mode, snap, time.Now())

	cw, ch := overlayCardSize(mode, snap)
	if cw <= 0 || ch <= 0 {
		a.overlayAnim = overlayReveal{}
		if a.overlayWin.IsVisible() {
			a.overlayWin.Hide()
		}
		return
	}

	wb := a.widgetWin.Bounds()
	workArea := overlayScreenArea(mygo.Screen.DisplayMatching(wb))
	bounds, placedAbove, tailRight := layoutOverlayBoundsWithGap(wb, workArea, cw, ch, overlayAnchorGapForMode(mode))
	a.overlayPlacedAbove = placedAbove
	a.overlayTailRight = tailRight

	a.overlayWin.SetOpacity(1)
	a.overlayWin.SetBounds(bounds)
	a.overlayWin.Invalidate()
	if !a.overlayWin.IsVisible() {
		a.overlayWin.ShowInactive()
	}
	orderOverlayBelowWidget(a.overlayWin, a.widgetWin)
}

// overlayView renders either the Hover Peek Card or the Stacked Needs-You Callout Bubbles
// inside the transparent padded overlay window.
func (a *app) overlayView(c *ui.Context) {
	c.Root().Background(ui.Transparent)
	a.reduceMotion = c.Preferences().ReduceMotion
	p := a.currentPalette(c)
	snap := a.widgetSnapshot()
	a.cast = castCharacters(a.groups, a.characters)
	mode := snap.activeOverlayMode(a.widgetHoverPeek)
	shadowCol := overlayShadowColor(c.Theme().Dark)

	if mode == overlayNone {
		if !a.overlayAnim.active || a.overlayAnim.mode == overlayNone {
			return
		}
		progress, animating := a.overlayAnim.eval(c.Now(), a.reduceMotion)
		exitMode := a.overlayAnim.mode
		exitSnap := a.overlayAnim.snap
		if animating {
			c.AnimationFrame()
		} else if a.overlayWin != nil && a.overlayWin.IsVisible() {
			mygo.RunOnMain(func() {
				if a.overlayWin != nil && a.widgetSnapshot().activeOverlayMode(a.widgetHoverPeek) == overlayNone && !a.overlayAnim.active && a.overlayWin.IsVisible() {
					a.overlayWin.Hide()
					a.overlayWin.SetOpacity(1)
				}
			})
		}
		if progress <= 0.005 || exitMode == overlayNone {
			return
		}
		cw, _ := overlayCardSize(exitMode, exitSnap)
		a.renderOverlayContent(c, p, exitSnap, cw, shadowCol, exitMode, progress, true)
		return
	}

	if !a.overlayAnim.open || a.overlayAnim.mode != mode {
		a.overlayAnim.setTarget(mode, snap, c.Now())
	} else {
		a.overlayAnim.snap = snap
	}
	progress, animating := a.overlayAnim.eval(c.Now(), a.reduceMotion)
	if animating {
		c.AnimationFrame()
	}
	cw, _ := overlayCardSize(mode, snap)
	a.renderOverlayContent(c, p, snap, cw, shadowCol, mode, progress, false)
}

func (a *app) renderOverlayContent(c *ui.Context, p palette, snap widgetSnapshot, width int, shadowCol ui.Color, mode overlayMode, progress float32, exiting bool) {
	offset := overlaySlideOffset * (1 - progress)
	dy := offset
	if !a.overlayPlacedAbove {
		dy = -offset
	}
	wrap := ui.Column(c).Fill().Padding(overlayShadowPad+dy, overlayShadowPad, overlayShadowPad-dy, overlayShadowPad)
	if exiting {
		wrap.PassThrough()
	}
	wrap.Children(func() {
		switch mode {
		case overlayPeek:
			a.peekCardView(c, p, snap, width, shadowCol, progress)
		case overlayBubbles:
			a.calloutBubblesView(c, p, snap, width, shadowCol, progress)
		}
	})
}

func (a *app) peekCardView(c *ui.Context, p palette, snap widgetSnapshot, width int, shadowCol ui.Color, opacity float32) {
	if len(snap.peekRows) == 0 {
		box := ui.Box(c).Key("peek-card").Width(float32(width)).Height(peekEmptyHeight).Radius(18).
			Border(1, p.edge).Background(p.bg).Shadow(0, 4, 14, 0, shadowCol).Opacity(opacity)
		box.Children(func() {
			ui.Column(c).Fill().Center().Gap(7).Children(func() {
				ui.Box(c).Size(26, 26).Radius(13).Background(p.fill).Center().Children(func() {
					ui.Icon(c, checkIcon).Size(13, 13).TextColor(p.strong)
				})
				ui.Text(c, "All caught up").FontSize(13).FontWeight(580).TextColor(p.strong)
			})
			ui.Box(c).Absolute().Top(8).Right(8).Children(func() {
				a.peekHomeButton(c, p)
			})
		})
		return
	}

	box := ui.Column(c).Key("peek-card").Width(float32(width)).Radius(18).
		Border(1, p.edge).Background(p.bg).Shadow(0, 4, 14, 0, shadowCol).Padding(8).Gap(2).Opacity(opacity)

	box.Children(func() {
		ui.Row(c).Height(peekHeaderHeight).FillWidth().Padding(0, 2, 4, 8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "Agents").Grow(1).FontSize(12).FontWeight(600).TextColor(p.sec)
			a.peekHomeButton(c, p)
		})

		renderRows := func() {
			ui.Column(c).FillWidth().Gap(peekRowGap).Children(func() {
				for _, row := range snap.peekRows {
					a.peekRowView(c.Key("peek:"+row.project), p, row)
				}
			})
		}

		contentH, viewportH := peekListHeight(snap.peekRows)
		if contentH > viewportH {
			scroller(c.Key("peek-scroll")).FillWidth().Height(float32(viewportH)).Children(renderRows)
		} else {
			renderRows()
		}
	})
}

func (a *app) peekHomeButton(c *ui.Context, p palette) {
	btn := ui.ButtonBase(c).Size(24, 24).Radius(12).Center().Cursor(ui.CursorPointer).
		Label("Open main window").Tooltip("Open main window")
	hoverInk := btn.Animate("peek-open:ink", bool01(btn.Hovered()), rowHoverFade)
	btn.Background(animatedStateColor(btn, "peek-open", ui.Transparent, p.fillHover, p.fillPress, true))
	btn.OnClick(func() { a.expandFromWidget() })
	btn.Children(func() {
		ui.Icon(c, homeIcon).Size(14, 14).TextColor(p.sec.Mix(p.strong, hoverInk))
	})
}

func (a *app) peekRowView(c *ui.Context, p palette, row widgetPeekRow) {
	s := row.session
	hot := row.mood == moodNeedsYou
	baseBg, hoverBg, pressBg := ui.Transparent, p.fill, p.fillPress
	rowH := float32(peekRowHeight(row))
	radius := float32(11)
	avatarSize := float32(24)
	label := row.project + ", " + widgetMoodLabel(row.mood)
	if hot {
		baseBg, hoverBg, pressBg = p.tileHot, p.tileHotHover, p.tileHotPress
		radius = 12
		avatarSize = 26
		label = row.project + ", " + waitSubtitle(s)
	}
	tile := ui.Row(c).Height(rowH).FillWidth().Radius(radius).Padding(0, 8).Gap(9).AlignItems(ui.Center).
		Label(label)
	tileBg := animatedStateColor(tile, "peek-row", baseBg, hoverBg, pressBg, s.Jumpable())
	tile.Background(tileBg)
	if s.Jumpable() {
		tile.Cursor(ui.CursorPointer)
		tile.OnClick(func() {
			a.widgetHoverPeek = false
			a.syncOverlay()
			jumpToSession(c, s)
		})
	} else if reason := noJumpReason(s); reason != "" {
		tile.Tooltip(reason)
	}

	tile.Children(func() {
		ground := p.bg
		if hot {
			ground = tileBg
		}
		a.avatar(c, row.project, row.mood, dressed(row.prop, p, ground), avatarSize)
		if hot {
			ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
				ui.Text(c, row.project).SingleLine().FontSize(13).FontWeight(590).TextColor(p.strong)
				ui.Text(c, waitSubtitle(s)).SingleLine().FontSize(11).TextColor(p.sec)
			})
		} else {
			ui.Text(c, row.project).SingleLine().Grow(1).MinWidth(0).FontSize(13).FontWeight(550).TextColor(p.strong)
		}
		switch row.mood {
		case moodNeedsYou:
			if s.Jumpable() {
				label, primary := "Respond", true
				if s.WaitReason == monitor.WaitQuestion {
					label, primary = "Answer", false
				}
				pillButton(c, p, label, primary, 24, 11).Shrink(0).OnClick(func() {
					a.widgetHoverPeek = false
					a.syncOverlay()
					jumpToSession(c, s)
				})
			}
		case moodWorking:
			ui.Row(c).Width(16).Center().Shrink(0).Children(func() { marker(c, p, monitor.Running) })
		case moodToRead:
			newPill(c, p, 20)
		}
	})
}

func (a *app) calloutBubblesView(c *ui.Context, p palette, snap widgetSnapshot, width int, shadowCol ui.Color, opacity float32) {
	if len(snap.visibleAlerts) == 0 {
		return
	}
	col := ui.Column(c).Width(float32(width)).Gap(8).AlignItems(ui.End).Opacity(opacity)
	col.Children(func() {
		renderOverflow := func() {
			if snap.overflowAlerts <= 0 {
				return
			}
			pill := ui.Row(c).Key("bubble-overflow").Height(26).Padding(0, 12).Radius(13).Center().
				Border(1, p.edge).Shadow(0, 3, 8, 0, shadowCol).Cursor(ui.CursorPointer).
				Label(fmt.Sprintf("+%d more waiting", snap.overflowAlerts))
			pill.Background(animatedStateColor(pill, "overflow", p.bg, p.tileHover, p.tilePress, true))
			pill.OnClick(func() { a.expandFromWidget() })
			pill.Children(func() {
				ui.Text(c, fmt.Sprintf("+%d more ↗", snap.overflowAlerts)).FontSize(11).FontWeight(550).TextColor(p.ink)
			})
		}

		renderStack := func() {
			if a.overlayPlacedAbove {
				for i := len(snap.visibleAlerts) - 1; i >= 1; i-- {
					a.secondaryBubbleView(c.Key("bubble:"+sessionKey(snap.visibleAlerts[i].session)), p, snap.visibleAlerts[i], width, shadowCol)
				}
				a.primaryBubbleView(c.Key("bubble:"+sessionKey(snap.visibleAlerts[0].session)), p, snap.visibleAlerts[0], width, shadowCol)
				return
			}
			a.primaryBubbleView(c.Key("bubble:"+sessionKey(snap.visibleAlerts[0].session)), p, snap.visibleAlerts[0], width, shadowCol)
			for i := 1; i < len(snap.visibleAlerts); i++ {
				a.secondaryBubbleView(c.Key("bubble:"+sessionKey(snap.visibleAlerts[i].session)), p, snap.visibleAlerts[i], width, shadowCol)
			}
		}

		if a.overlayPlacedAbove {
			renderOverflow()
			renderStack()
		} else {
			renderStack()
			renderOverflow()
		}
	})
}

func (a *app) primaryBubbleView(c *ui.Context, p palette, alert widgetAlert, width int, shadowCol ui.Color) {
	s := alert.session
	box := ui.Box(c).Width(float32(width))
	box.Children(func() {
		cardBox := ui.Column(c).Width(float32(width)).Radius(17).Border(1, p.edge).Background(p.bg).
			Shadow(0, 4, 14, 0, shadowCol).Padding(12).Gap(10)
		cardBox.Children(func() {
			ui.Row(c).Height(34).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
				a.staticAvatar(c, alert.project, moodNeedsYou, dressed(prop{glyph: alert.glyph}, p, p.bg), 30)
				ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
					ui.Text(c, alert.project).SingleLine().FontSize(13).FontWeight(600).TextColor(p.strong)
					ui.Text(c, waitSubtitle(s)).SingleLine().FontSize(11).TextColor(p.sec)
				})
				a.bubbleDismissButton(c, p, s, 24)
			})
			if s.Jumpable() {
				label, isPrimary := "Respond", true
				if s.WaitReason == monitor.WaitQuestion {
					label, isPrimary = "Answer", false
				}
				pillButton(c, p, label, isPrimary, bubbleActionHeight, 12).FillWidth().OnClick(func() {
					jumpToSession(c, s)
				})
			}
		})

		tailTop := float32(-7)
		if a.overlayPlacedAbove {
			tailTop = float32(primaryBubbleHeight(alert) - 1) // minus 1px border overlap
		}
		tailLeft := float32(width) - a.overlayTailRight - bubbleTailSize
		ui.Box(c).Absolute().Left(tailLeft).Top(tailTop).Size(bubbleTailSize, 8).PassThrough().
			Draw(func(pt *ui.Painter, r ui.Rect) {
				paintCalloutTail(pt, r, p, a.overlayPlacedAbove)
			})
	})
}

func paintCalloutTail(pt *ui.Painter, r ui.Rect, p palette, down bool) {
	midX := r.X + r.W/2
	var fill ui.Path
	var edge ui.Path
	if down {
		fill.MoveTo(r.X, r.Y)
		fill.LineTo(r.X+r.W, r.Y)
		fill.LineTo(midX, r.Y+r.H-1)
		fill.Close()

		edge.MoveTo(r.X, r.Y+1)
		edge.LineTo(midX, r.Y+r.H-1)
		edge.LineTo(r.X+r.W, r.Y+1)
	} else {
		fill.MoveTo(r.X, r.Y+r.H)
		fill.LineTo(midX, r.Y+1)
		fill.LineTo(r.X+r.W, r.Y+r.H)
		fill.Close()

		edge.MoveTo(r.X, r.Y+r.H-1)
		edge.LineTo(midX, r.Y+1)
		edge.LineTo(r.X+r.W, r.Y+r.H-1)
	}
	pt.FillPath(&fill, p.bg)
	pt.StrokePath(&edge, 1, p.edge)
}

func (a *app) secondaryBubbleView(c *ui.Context, p palette, alert widgetAlert, width int, shadowCol ui.Color) {
	s := alert.session
	ui.Row(c).Width(float32(width)).Height(secondaryBubbleHeight).Radius(15).Border(1, p.edge).Background(p.bg).
		Shadow(0, 4, 12, 0, shadowCol).Padding(0, 12).Gap(10).AlignItems(ui.Center).Children(func() {
		a.staticAvatar(c, alert.project, moodNeedsYou, dressed(prop{glyph: alert.glyph}, p, p.bg), 26)
		ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
			ui.Text(c, alert.project).SingleLine().FontSize(13).FontWeight(590).TextColor(p.strong)
			ui.Text(c, waitSubtitle(s)).SingleLine().FontSize(11).TextColor(p.sec)
		})
		if s.Jumpable() {
			label, primary := "Respond", true
			if s.WaitReason == monitor.WaitQuestion {
				label, primary = "Answer", false
			}
			pillButton(c, p, label, primary, 26, 11).Shrink(0).OnClick(func() {
				jumpToSession(c, s)
			})
		}
		a.bubbleDismissButton(c, p, s, 22)
	})
}

func (a *app) bubbleDismissButton(c *ui.Context, p palette, s monitor.SessionItem, size float32) {
	btn := ui.ButtonBase(c).Size(size, size).Radius(size / 2).Center().Cursor(ui.CursorPointer).Label("Dismiss alert")
	btn.Background(animatedStateColor(btn, "dismiss", ui.Transparent, p.fill, p.fillPress, true))
	btn.OnClick(func() { a.snoozeSession(s) })
	btn.Children(func() {
		ui.Icon(c, closeIcon).Size(10, 10).TextColor(p.sec)
	})
}

func (a *app) stopModeTransition() {
	if a.transitionStop != nil {
		close(a.transitionStop)
		a.transitionStop = nil
	}
}

func (a *app) startModeTransition(step func(elapsed time.Duration) (done bool)) {
	a.stopModeTransition()
	stop := make(chan struct{})
	a.transitionStop = stop
	start := time.Now()
	if step(0) {
		a.stopModeTransition()
		return
	}
	go func() {
		ticker := time.NewTicker(16 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case now := <-ticker.C:
				mygo.RunOnMain(func() {
					select {
					case <-stop:
						return
					default:
					}
					if step(now.Sub(start)) {
						if a.transitionStop == stop {
							close(stop)
							a.transitionStop = nil
						}
					}
				})
			}
		}
	}()
}

func (a *app) collapseToWidget() {
	if a.onCollapse != nil {
		a.onCollapse()
	}
	if a.widgetWin == nil {
		return
	}
	a.stopModeTransition()
	a.widgetMode = true
	a.widgetHoverPeek = false
	a.overlayAnim = overlayReveal{}
	a.closeCharacterEditor()
	a.saveWidgetCollapsed(true)

	if a.reduceMotion {
		a.widgetAnim = widgetReveal{}
		if a.win != nil && a.win.IsVisible() {
			a.win.Hide()
			if a.hasWinOrig {
				a.win.SetPosition(a.winOrigX, a.winOrigY)
				a.hasWinOrig = false
			}
			a.win.SetOpacity(1)
		}
		a.widgetWin.Invalidate()
		if !a.widgetWin.IsVisible() {
			a.widgetWin.ShowInactive()
		}
		a.syncOverlay()
		a.startHoverWatcher()
		return
	}

	var fadeWin bool
	var startOpacity float32
	var startOffset int
	if a.win != nil && a.win.IsVisible() {
		fadeWin = true
		if !a.hasWinOrig {
			x, y := a.win.Position()
			a.winOrigX, a.winOrigY, a.hasWinOrig = x, y, true
		}
		startOpacity = float32(a.win.Opacity())
		_, curY := a.win.Position()
		startOffset = curY - a.winOrigY
	}

	a.widgetAnim = widgetReveal{active: true, scale: widgetMinScale, opacity: 0}
	a.widgetWin.Invalidate()
	if !a.widgetWin.IsVisible() {
		a.widgetWin.ShowInactive()
	}
	a.syncOverlay()
	a.startHoverWatcher()

	a.startModeTransition(func(elapsed time.Duration) bool {
		winDone := !fadeWin
		if fadeWin && a.win != nil {
			u := clamp01(float32(elapsed) / float32(winCollapseDuration))
			e := ui.EaseOut(u)
			if u < 1 {
				a.win.SetOpacity(float64(startOpacity * (1 - e)))
				y := a.winOrigY + startOffset + int(math.Round(float64(winSlideDistance-startOffset)*float64(e)))
				a.win.SetPosition(a.winOrigX, y)
			} else {
				if a.win.IsVisible() {
					a.win.Hide()
				}
				a.win.SetPosition(a.winOrigX, a.winOrigY)
				a.win.SetOpacity(1)
				a.hasWinOrig = false
				winDone = true
			}
		}

		widgetDone := false
		wElapsed := elapsed - widgetCollapseDelay
		if wElapsed <= 0 {
			a.widgetAnim = widgetReveal{active: true, scale: widgetMinScale, opacity: 0}
		} else {
			wu := clamp01(float32(wElapsed) / float32(widgetCollapseDuration))
			scale := widgetMinScale + (1-widgetMinScale)*easeOutBackSoft(wu)
			opacity := ui.EaseOut(min(1, wu*1.4))
			if wu >= 1 {
				a.widgetAnim = widgetReveal{}
				widgetDone = true
			} else {
				a.widgetAnim = widgetReveal{active: true, scale: scale, opacity: opacity}
			}
		}
		if a.widgetWin != nil {
			a.widgetWin.Invalidate()
		}
		return winDone && widgetDone
	})
}

func (a *app) enterWidgetModeOnStartup() {
	if a.widgetWin == nil {
		return
	}
	a.widgetMode = true
	a.widgetAnim = widgetReveal{}
	a.widgetWin.Invalidate()
	a.widgetWin.ShowInactive()
	a.syncOverlay()
	a.startHoverWatcher()
}

func (a *app) expandFromWidget() {
	if !a.widgetMode && a.win != nil && a.win.IsVisible() && a.transitionStop == nil {
		a.win.Show()
		a.win.Focus()
		return
	}
	a.stopModeTransition()
	a.widgetMode = false
	a.widgetHoverPeek = false
	a.overlayAnim = overlayReveal{}
	a.widgetDragging = false
	a.dragMoved = false
	a.stopHoverWatcher()
	a.saveWidgetCollapsed(false)

	if a.reduceMotion || a.win == nil {
		a.widgetAnim = widgetReveal{}
		if a.overlayWin != nil && a.overlayWin.IsVisible() {
			a.overlayWin.Hide()
			a.overlayWin.SetOpacity(1)
		}
		if a.widgetWin != nil && a.widgetWin.IsVisible() {
			a.widgetWin.Hide()
		}
		if a.win != nil {
			if a.hasWinOrig {
				a.win.SetPosition(a.winOrigX, a.winOrigY)
				a.hasWinOrig = false
			}
			a.win.SetOpacity(1)
			a.win.Invalidate()
			a.win.Show()
			a.win.Focus()
		}
		return
	}

	if !a.hasWinOrig {
		x, y := a.win.Position()
		a.winOrigX, a.winOrigY, a.hasWinOrig = x, y, true
	}
	var startOpacity float32
	var startOffset int
	if !a.win.IsVisible() {
		a.win.SetOpacity(0)
		a.win.SetPosition(a.winOrigX, a.winOrigY+winSlideDistance)
		a.win.Invalidate()
		a.win.Show()
		a.win.Focus()
		startOpacity = 0
		startOffset = winSlideDistance
	} else {
		startOpacity = float32(a.win.Opacity())
		_, curY := a.win.Position()
		startOffset = curY - a.winOrigY
		a.win.Focus()
	}

	startScale, startWidgetOpacity := a.widgetAnim.current()
	widgetVisible := a.widgetWin != nil && a.widgetWin.IsVisible()
	overlayVisible := a.overlayWin != nil && a.overlayWin.IsVisible()

	a.startModeTransition(func(elapsed time.Duration) bool {
		outDone := true
		wu := clamp01(float32(elapsed) / float32(widgetExpandDuration))
		we := ui.EaseOut(wu)
		if widgetVisible && a.widgetWin != nil && a.widgetWin.IsVisible() {
			if wu < 1 {
				outDone = false
				a.widgetAnim = widgetReveal{
					active:  true,
					scale:   startScale + (widgetMinScale-startScale)*we,
					opacity: startWidgetOpacity * (1 - we),
				}
				a.widgetWin.Invalidate()
			} else {
				a.widgetWin.Hide()
				a.widgetAnim = widgetReveal{}
			}
		}
		if overlayVisible && a.overlayWin != nil && a.overlayWin.IsVisible() {
			if wu < 1 {
				outDone = false
				a.overlayWin.SetOpacity(float64(1 - we))
			} else {
				a.overlayWin.Hide()
				a.overlayWin.SetOpacity(1)
			}
		}

		u := clamp01(float32(elapsed) / float32(winExpandDuration))
		e := ui.EaseOut(u)
		winDone := false
		if u < 1 {
			a.win.SetOpacity(float64(startOpacity + (1-startOpacity)*e))
			y := a.winOrigY + int(math.Round(float64(startOffset)*float64(1-e)))
			a.win.SetPosition(a.winOrigX, y)
		} else {
			a.win.SetOpacity(1)
			a.win.SetPosition(a.winOrigX, a.winOrigY)
			a.hasWinOrig = false
			winDone = true
		}
		return outDone && winDone
	})
}

func (a *app) saveWidgetCollapsed(collapsed bool) {
	a.widgetSettings.Collapsed = collapsed
	a.widgetSave.save(a.widgetSettingsAt, a.widgetSettings, a.win != nil)
}

func (a *app) saveWidgetPosition(x, y int) {
	a.widgetSettings.HasPosition = true
	a.widgetSettings.X = x
	a.widgetSettings.Y = y
	a.widgetSave.save(a.widgetSettingsAt, a.widgetSettings, a.win != nil)
}

func (a *app) quitApp() {
	a.quitting = true
	a.stopModeTransition()
	a.stopHoverWatcher()
	mygo.App.Quit()
}

func (a *app) startHoverWatcher() {
	a.stopHoverWatcher()
	if a.widgetWin == nil {
		return
	}
	stop := make(chan struct{})
	a.hoverStop = stop
	win := a.widgetWin
	overlay := a.overlayWin

	go func() {
		interval := widgetHoverIdlePollEvery
		ticker := time.NewTicker(interval)
		defer ticker.Stop()

		var insideSince, outsideSince time.Time
		hovering := false
		peekOpen := false

		for {
			select {
			case <-stop:
				return
			case now := <-ticker.C:
				mygo.RunOnMain(func() {
					select {
					case <-stop:
						return
					default:
					}
					if !a.widgetMode || a.widgetDragging || a.widgetHasAlerts {
						hovering = false
						peekOpen = false
						a.widgetHoverPeek = false
						insideSince = time.Time{}
						outsideSince = time.Time{}
						if interval != widgetHoverIdlePollEvery {
							interval = widgetHoverIdlePollEvery
							ticker.Reset(interval)
						}
						return
					}
					peekOpen = a.widgetHoverPeek
					cursor := mygo.Screen.CursorScreenPoint()
					wb := win.Bounds()
					var ob mygo.Rectangle
					if overlay != nil && overlay.IsVisible() {
						ob = overlay.Bounds()
					}
					hit := cursorInWidgetOrOverlay(cursor, wb, ob, peekOpen && ob.Width > 0)
					if hit {
						outsideSince = time.Time{}
						if !hovering {
							hovering = true
							insideSince = now
						} else if !peekOpen && !insideSince.IsZero() && now.Sub(insideSince) >= widgetHoverEnterDelay {
							peekOpen = true
							a.widgetHoverPeek = true
							a.syncOverlay()
						}
					} else {
						insideSince = time.Time{}
						if hovering && outsideSince.IsZero() {
							outsideSince = now
						}
						if hovering && now.Sub(outsideSince) >= widgetHoverExitDelay {
							hovering = false
							peekOpen = false
							a.widgetHoverPeek = false
							a.syncOverlay()
						}
					}
					want := widgetHoverIdlePollEvery
					if hovering || peekOpen {
						want = widgetHoverPollEvery
					}
					if want != interval {
						interval = want
						ticker.Reset(interval)
					}
				})
			}
		}
	}()
}

func (a *app) stopHoverWatcher() {
	if a.hoverStop != nil {
		close(a.hoverStop)
		a.hoverStop = nil
	}
}
