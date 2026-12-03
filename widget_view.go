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
	return buildWidgetSnapshot(a.groups, a.snoozed, a.bubbleDismissed)
}

func (a *app) dismissBubble(s monitor.SessionItem) {
	if a.bubbleDismissed == nil {
		a.bubbleDismissed = map[string]time.Time{}
	}
	a.bubbleDismissed[sessionKey(s)] = s.ActivityAt
	a.syncOverlay()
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
	p := a.currentPalette(c)
	snap := a.widgetSnapshot()
	ch := a.widgetCharacter()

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
	pr.sepScale = 0.14
	pr.shadow = dropShadow

	stage := ui.Box(c).Size(widgetWinSize, widgetWinSize).Center()

	stage.Children(func() {
		hit := ui.Box(c).Key("widget-hit").Size(68, 68).Center().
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
			trackedAvatar(c, &a.widgetMoods, "widget", "Spark widget, "+widgetMoodLabel(snap.mood), ch, widgetSeed, snap.mood, pr, widgetAvatarSize, false)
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
		h = 102 // primary bubble
		if n > 1 {
			h += (n - 1) * (56 + 8)
		}
		if snap.overflowAlerts > 0 {
			h += 26 + 8
		}
		return w, h
	default:
		return 0, 0
	}
}

// syncOverlay positions and toggles the shared overlay window (Hover Peek or Callout
// Bubbles) without stealing keyboard focus from the user's active application.
func (a *app) syncOverlay() {
	if a.overlayWin == nil || a.widgetWin == nil || !a.widgetMode {
		return
	}
	snap := a.widgetSnapshot()
	mode := snap.activeOverlayMode(a.widgetHoverPeek)
	if mode == overlayNone || a.widgetDragging && a.dragMoved {
		if a.overlayWin.IsVisible() {
			a.overlayWin.Hide()
		}
		return
	}

	cw, ch := overlayCardSize(mode, snap)
	if cw <= 0 || ch <= 0 {
		if a.overlayWin.IsVisible() {
			a.overlayWin.Hide()
		}
		return
	}

	wb := a.widgetWin.Bounds()
	workArea := overlayScreenArea(mygo.Screen.DisplayMatching(wb))
	bounds, placedAbove, tailRight := layoutOverlayBounds(wb, workArea, cw, ch)
	a.overlayPlacedAbove = placedAbove
	a.overlayTailRight = tailRight

	a.overlayWin.SetBounds(bounds)
	a.overlayWin.Invalidate()
	if !a.overlayWin.IsVisible() {
		a.overlayWin.ShowInactive()
	}
}

// overlayView renders either the Hover Peek Card or the Stacked Needs-You Callout Bubbles
// inside the transparent padded overlay window.
func (a *app) overlayView(c *ui.Context) {
	c.Root().Background(ui.Transparent)
	p := a.currentPalette(c)
	snap := a.widgetSnapshot()
	a.cast = castCharacters(a.groups, a.characters)
	mode := snap.activeOverlayMode(a.widgetHoverPeek)

	if mode == overlayNone {
		return
	}

	cw, _ := overlayCardSize(mode, snap)
	shadowCol := ui.Hex("#000000").Alpha(0.08)
	if c.Theme().Dark {
		shadowCol = ui.Hex("#000000").Alpha(0.38)
	}

	wrap := ui.Column(c).Fill().Padding(overlayShadowPad).Children(func() {
		switch mode {
		case overlayPeek:
			a.peekCardView(c, p, snap, cw, shadowCol)
		case overlayBubbles:
			a.calloutBubblesView(c, p, snap, cw, shadowCol)
		}
	})
	_ = wrap
}

func (a *app) peekCardView(c *ui.Context, p palette, snap widgetSnapshot, width int, shadowCol ui.Color) {
	if len(snap.peekRows) == 0 {
		box := ui.Box(c).Key("peek-card").Width(float32(width)).Height(peekEmptyHeight).Radius(18).
			Border(1, p.edge).Background(p.bg).Shadow(0, 4, 14, 0, shadowCol)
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
		Border(1, p.edge).Background(p.bg).Shadow(0, 4, 14, 0, shadowCol).Padding(8).Gap(2)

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
	btn.Background(animatedStateColor(btn, "peek-open", ui.Transparent, p.fill, p.fillPress, true))
	btn.OnClick(func() { a.expandFromWidget() })
	btn.Children(func() {
		ui.Icon(c, homeIcon).Size(14, 14).TextColor(p.sec)
	})
}

func (a *app) peekRowView(c *ui.Context, p palette, row widgetPeekRow) {
	s := row.session
	hot := row.mood == moodNeedsYou
	baseBg, hoverBg, pressBg := ui.Transparent, p.rowHover, p.rowPress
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

func (a *app) calloutBubblesView(c *ui.Context, p palette, snap widgetSnapshot, width int, shadowCol ui.Color) {
	if len(snap.visibleAlerts) == 0 {
		return
	}
	col := ui.Column(c).Width(float32(width)).Gap(8).AlignItems(ui.End)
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
				a.avatar(c, alert.project, moodNeedsYou, dressed(prop{glyph: alert.glyph}, p, p.bg), 30)
				ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
					ui.Text(c, alert.project).SingleLine().FontSize(13).FontWeight(600).TextColor(p.strong)
					ui.Text(c, waitSubtitle(s)).SingleLine().FontSize(11).TextColor(p.sec)
				})
				a.bubbleDismissButton(c, p, s, 24)
			})
			ui.Row(c).Height(32).FillWidth().Gap(7).AlignItems(ui.Center).Children(func() {
				if s.Jumpable() {
					label, isPrimary := "Respond", true
					if s.WaitReason == monitor.WaitQuestion {
						label, isPrimary = "Answer", false
					}
					pillButton(c, p, label, isPrimary, 32, 12).Grow(1).OnClick(func() {
						jumpToSession(c, s)
					})
				} else {
					ui.Text(c, "In an unreachable terminal").SingleLine().Grow(1).MinWidth(0).FontSize(11).TextColor(p.sec)
				}
				pillButton(c, p, "Later", false, 32, 12).Shrink(0).OnClick(func() {
					a.snoozeSession(s)
				})
			})
		})

		tailTop := float32(-7)
		if a.overlayPlacedAbove {
			tailTop = 101 // primary bubble height (102) minus 1px border overlap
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
	ui.Row(c).Width(float32(width)).Height(56).Radius(15).Border(1, p.edge).Background(p.bg).
		Shadow(0, 4, 12, 0, shadowCol).Padding(0, 12).Gap(10).AlignItems(ui.Center).Children(func() {
		a.avatar(c, alert.project, moodNeedsYou, dressed(prop{glyph: alert.glyph}, p, p.bg), 26)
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
		} else {
			pillButton(c, p, "Later", false, 26, 11).Shrink(0).OnClick(func() {
				a.snoozeSession(s)
			})
		}
		a.bubbleDismissButton(c, p, s, 22)
	})
}

func (a *app) bubbleDismissButton(c *ui.Context, p palette, s monitor.SessionItem, size float32) {
	btn := ui.ButtonBase(c).Size(size, size).Radius(size / 2).Center().Cursor(ui.CursorPointer).Label("Dismiss alert")
	btn.Background(animatedStateColor(btn, "dismiss", ui.Transparent, p.fill, p.fillPress, true))
	btn.OnClick(func() { a.dismissBubble(s) })
	btn.Children(func() {
		ui.Icon(c, closeIcon).Size(10, 10).TextColor(p.sec)
	})
}

func (a *app) collapseToWidget() {
	if a.onCollapse != nil {
		a.onCollapse()
	}
	if a.widgetWin == nil {
		return
	}
	a.widgetMode = true
	a.widgetHoverPeek = false
	a.closeCharacterEditor()
	a.saveWidgetCollapsed(true)

	if a.win != nil && a.win.IsVisible() {
		a.win.Hide()
	}
	a.widgetWin.Invalidate()
	if !a.widgetWin.IsVisible() {
		a.widgetWin.ShowInactive()
	}
	a.syncOverlay()
	a.startHoverWatcher()
}

func (a *app) enterWidgetModeOnStartup() {
	if a.widgetWin == nil {
		return
	}
	a.widgetMode = true
	a.widgetWin.Invalidate()
	a.widgetWin.ShowInactive()
	a.syncOverlay()
	a.startHoverWatcher()
}

func (a *app) expandFromWidget() {
	if !a.widgetMode && a.win != nil && a.win.IsVisible() {
		a.win.Show()
		a.win.Focus()
		return
	}
	a.widgetMode = false
	a.widgetHoverPeek = false
	a.widgetDragging = false
	a.dragMoved = false
	a.stopHoverWatcher()
	a.saveWidgetCollapsed(false)

	if a.overlayWin != nil && a.overlayWin.IsVisible() {
		a.overlayWin.Hide()
	}
	if a.widgetWin != nil && a.widgetWin.IsVisible() {
		a.widgetWin.Hide()
	}
	if a.win != nil {
		a.win.Invalidate()
		a.win.Show()
		a.win.Focus()
	}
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
		ticker := time.NewTicker(widgetHoverPollEvery)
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
					if !a.widgetMode || a.widgetDragging {
						hovering = false
						peekOpen = false
						insideSince = time.Time{}
						outsideSince = time.Time{}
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
