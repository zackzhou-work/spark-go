package main

import (
	"slices"
	"time"

	"github.com/egoist/mygo"

	"github.com/zackzhou-work/spark-go/internal/monitor"
)

const (
	widgetWinSize        = 92
	widgetAvatarSize     = 52
	widgetBotInset       = (widgetWinSize - widgetAvatarSize) / 2
	widgetBotEdgeInset   = 8
	widgetShadowOverhang = widgetBotInset - widgetBotEdgeInset
	widgetSeed           = uint32(0x53706172) // "Spar"

	widgetHoverEnterDelay    = 180 * time.Millisecond
	widgetHoverExitDelay     = 80 * time.Millisecond
	widgetHoverPollEvery     = 40 * time.Millisecond
	widgetHoverIdlePollEvery = 120 * time.Millisecond
	widgetDragThreshold      = 4

	maxStackedBubbles    = 3
	maxVisiblePeekRows   = 5
	peekCardWidth        = 268
	peekHeaderHeight     = 28
	peekNeedsRowHeight   = 46
	peekCompactRowHeight = 38
	peekRowGap           = 2
	peekEmptyHeight      = 92
	bubbleCardWidth      = 308
	overlayShadowPad     = 28
	overlayAnchorGap     = 10
	peekAnchorGap        = 6
	overlayScreenPad     = 12
	bubbleTailSize       = 11
)

type overlayMode int

const (
	overlayNone overlayMode = iota
	overlayPeek
	overlayBubbles
)

type widgetAlert struct {
	project string
	session monitor.SessionItem
	glyph   string
}

type widgetPeekRow struct {
	project  string
	mood     mood
	prop     prop
	session  monitor.SessionItem
	running  int
	activity time.Time
}

// widgetSnapshot summarizes all Today activity for the floating Master Bot, Hover Peek
// card, and stacked Needs-You callout bubbles.
type widgetSnapshot struct {
	mood           mood
	prop           prop
	alerts         []widgetAlert
	visibleAlerts  []widgetAlert
	overflowAlerts int
	peekRows       []widgetPeekRow
	caughtUpCount  int
}

func sessionMarkedAt(s monitor.SessionItem, marks map[string]time.Time) bool {
	if len(marks) == 0 {
		return false
	}
	at, ok := marks[sessionKey(s)]
	return ok && at.Equal(s.ActivityAt)
}

func buildWidgetSnapshot(groups []monitor.ProjectGroup, snoozed map[string]time.Time) widgetSnapshot {
	today := monitor.TodayGroups(groups)
	snap := widgetSnapshot{mood: moodCaughtUp}

	var hasPermission, hasQuestion bool
	for _, g := range today {
		row := widgetPeekRow{project: g.ProjectName, mood: moodCaughtUp}
		var waitSession, runSession, unreadSession monitor.SessionItem
		for _, s := range g.Sessions {
			if s.ActivityAt.After(row.activity) {
				row.activity = s.ActivityAt
			}
			switch s.State {
			case monitor.Waiting:
				if sessionMarkedAt(s, snoozed) {
					continue
				}
				if s.WaitReason == monitor.WaitQuestion {
					hasQuestion = true
				} else {
					hasPermission = true
				}
				if row.mood != moodNeedsYou {
					row.mood = moodNeedsYou
					row.prop.glyph = waitGlyph(s.WaitReason)
					waitSession = s
				}
				snap.alerts = append(snap.alerts, widgetAlert{
					project: g.ProjectName,
					session: s,
					glyph:   waitGlyph(s.WaitReason),
				})
			case monitor.Running:
				row.running++
				if row.mood != moodNeedsYou {
					row.mood = moodWorking
				}
				if runSession.ID == "" {
					runSession = s
				}
			case monitor.Unread:
				row.prop.count++
				snap.prop.count++
				if row.mood == moodCaughtUp || row.mood == moodUnknown {
					row.mood = moodToRead
				}
				if unreadSession.ID == "" {
					unreadSession = s
				}
			case monitor.Unknown:
				if row.mood == moodCaughtUp {
					row.mood = moodUnknown
				}
			}
		}

		switch row.mood {
		case moodNeedsYou:
			row.session = waitSession
			snap.peekRows = append(snap.peekRows, row)
		case moodWorking:
			row.session = runSession
			snap.peekRows = append(snap.peekRows, row)
		case moodToRead:
			row.session = unreadSession
			snap.peekRows = append(snap.peekRows, row)
		default:
			snap.caughtUpCount++
		}
	}

	switch {
	case hasPermission || hasQuestion:
		snap.mood = moodNeedsYou
		if hasPermission {
			snap.prop.glyph = "!"
		} else {
			snap.prop.glyph = "?"
		}
	case len(snap.peekRows) > 0:
		for _, r := range snap.peekRows {
			if r.mood == moodWorking {
				snap.mood = moodWorking
				break
			}
		}
		if snap.mood != moodWorking {
			snap.mood = moodToRead
		}
	}

	slices.SortStableFunc(snap.alerts, func(x, y widgetAlert) int {
		if c := y.session.ActivityAt.Compare(x.session.ActivityAt); c != 0 {
			return c
		}
		if x.session.WaitReason != y.session.WaitReason {
			if x.session.WaitReason != monitor.WaitQuestion {
				return -1
			}
			return 1
		}
		if x.project != y.project {
			if x.project < y.project {
				return -1
			}
			return 1
		}
		if x.session.ID < y.session.ID {
			return -1
		}
		if x.session.ID > y.session.ID {
			return 1
		}
		return 0
	})

	if len(snap.alerts) > maxStackedBubbles {
		snap.visibleAlerts = snap.alerts[:maxStackedBubbles]
		snap.overflowAlerts = len(snap.alerts) - maxStackedBubbles
	} else {
		snap.visibleAlerts = snap.alerts
	}

	slices.SortStableFunc(snap.peekRows, func(x, y widgetPeekRow) int {
		if x.mood != y.mood {
			return int(x.mood) - int(y.mood)
		}
		return y.activity.Compare(x.activity)
	})
	return snap
}

func peekRowHeight(row widgetPeekRow) int {
	if row.mood == moodNeedsYou {
		return peekNeedsRowHeight
	}
	return peekCompactRowHeight
}

func peekListHeight(rows []widgetPeekRow) (contentH, viewportH int) {
	for i, row := range rows {
		rh := peekRowHeight(row)
		if i > 0 {
			contentH += peekRowGap
		}
		contentH += rh
		if i < maxVisiblePeekRows {
			if i > 0 {
				viewportH += peekRowGap
			}
			viewportH += rh
		}
	}
	return contentH, viewportH
}

func (s widgetSnapshot) activeOverlayMode(hoverPeek bool) overlayMode {
	if len(s.visibleAlerts) > 0 {
		return overlayBubbles
	}
	if hoverPeek {
		return overlayPeek
	}
	return overlayNone
}

func defaultWidgetPosition(workArea mygo.Rectangle, w, h int) mygo.Point {
	const edgeMargin = 24
	if workArea.Width <= 0 || workArea.Height <= 0 {
		return mygo.Point{X: 100, Y: 100}
	}
	x := workArea.X + workArea.Width - w - edgeMargin
	y := workArea.Y + workArea.Height - h - edgeMargin
	return clampWindowPosition(mygo.Point{X: x, Y: y}, workArea, w, h)
}

// widgetDragBounds allows the visible Master Bot inside the transparent window frame
// to be dragged within widgetBotEdgeInset of the screen sides and bottom (level with the Dock)
// while keeping the window below the top menu bar.
func widgetDragBounds(d mygo.Display) mygo.Rectangle {
	b := d.Bounds
	if b.Width <= 0 || b.Height <= 0 {
		return d.WorkArea
	}
	top := max(b.Y, d.WorkArea.Y)
	return mygo.Rectangle{
		X:      b.X - widgetShadowOverhang,
		Y:      top,
		Width:  b.Width + 2*widgetShadowOverhang,
		Height: max(0, b.Y+b.Height-top) + widgetShadowOverhang,
	}
}

// overlayScreenArea keeps the overlay below the top menu bar while allowing it to
// anchor tightly beside a widget placed at Dock level.
func overlayScreenArea(d mygo.Display) mygo.Rectangle {
	b := d.Bounds
	if b.Width <= 0 || b.Height <= 0 {
		return d.WorkArea
	}
	top := max(b.Y, d.WorkArea.Y)
	return mygo.Rectangle{
		X:      b.X,
		Y:      top,
		Width:  b.Width,
		Height: max(0, b.Y+b.Height-top),
	}
}

func clampWindowPosition(pos mygo.Point, bounds mygo.Rectangle, w, h int) mygo.Point {
	if bounds.Width <= 0 || bounds.Height <= 0 {
		return pos
	}
	minX := bounds.X
	maxX := max(bounds.X, bounds.X+bounds.Width-w)
	minY := bounds.Y
	maxY := max(bounds.Y, bounds.Y+bounds.Height-h)
	return mygo.Point{
		X: min(max(pos.X, minX), maxX),
		Y: min(max(pos.Y, minY), maxY),
	}
}

func widgetBotScreenRect(widgetBounds mygo.Rectangle) mygo.Rectangle {
	return mygo.Rectangle{
		X:      widgetBounds.X + widgetBotInset,
		Y:      widgetBounds.Y + widgetBotInset,
		Width:  widgetAvatarSize,
		Height: widgetAvatarSize,
	}
}

func overlayAnchorGapForMode(mode overlayMode) int {
	if mode == overlayPeek {
		return peekAnchorGap
	}
	return overlayAnchorGap
}

// layoutOverlayBounds places an overlay card of size (contentW, contentH) above or below the
// visible Master Bot inside workArea, returning the padded window bounds, whether the card
// sits above the bot, and the pointer tail's distance from the card's right edge.
func layoutOverlayBounds(widgetBounds, workArea mygo.Rectangle, contentW, contentH int) (bounds mygo.Rectangle, placedAbove bool, tailRight float32) {
	return layoutOverlayBoundsWithGap(widgetBounds, workArea, contentW, contentH, overlayAnchorGap)
}

func layoutOverlayBoundsWithGap(widgetBounds, workArea mygo.Rectangle, contentW, contentH, anchorGap int) (bounds mygo.Rectangle, placedAbove bool, tailRight float32) {
	bot := widgetBotScreenRect(widgetBounds)
	botCenterX := bot.X + bot.Width/2

	cardX := bot.X
	if workArea.Width <= 0 || botCenterX >= workArea.X+workArea.Width/2 {
		cardX = bot.X + bot.Width - contentW
	}
	if workArea.Width > 0 {
		minX := workArea.X + overlayScreenPad
		maxX := workArea.X + workArea.Width - overlayScreenPad - contentW
		if maxX < minX {
			cardX = workArea.X + (workArea.Width-contentW)/2
		} else {
			cardX = min(max(cardX, minX), maxX)
		}
	}

	aboveY := bot.Y - anchorGap - contentH
	belowY := bot.Y + bot.Height + anchorGap
	placedAbove = true
	cardY := aboveY

	if workArea.Height > 0 {
		minY := workArea.Y + overlayScreenPad
		maxY := workArea.Y + workArea.Height - overlayScreenPad - contentH
		fitsAbove := aboveY >= minY
		fitsBelow := belowY+contentH <= workArea.Y+workArea.Height-overlayScreenPad
		switch {
		case fitsAbove:
			placedAbove = true
			cardY = aboveY
		case fitsBelow:
			placedAbove = false
			cardY = belowY
		default:
			roomAbove := bot.Y - overlayScreenPad - anchorGap
			roomBelow := (workArea.Y + workArea.Height - overlayScreenPad) - (bot.Y + bot.Height + anchorGap)
			if roomBelow > roomAbove {
				placedAbove = false
				cardY = belowY
			} else {
				placedAbove = true
				cardY = aboveY
			}
			if maxY < minY {
				cardY = workArea.Y + (workArea.Height-contentH)/2
			} else {
				cardY = min(max(cardY, minY), maxY)
			}
		}
	}

	rawTailRight := float32(cardX+contentW-botCenterX) - bubbleTailSize/2
	tailRight = min(max(rawTailRight, 16), float32(contentW)-16-bubbleTailSize)

	bounds = mygo.Rectangle{
		X:      cardX - overlayShadowPad,
		Y:      cardY - overlayShadowPad,
		Width:  contentW + 2*overlayShadowPad,
		Height: contentH + 2*overlayShadowPad,
	}
	return bounds, placedAbove, tailRight
}

func rectContainsPoint(r mygo.Rectangle, p mygo.Point, pad int) bool {
	return p.X >= r.X-pad && p.X <= r.X+r.Width+pad && p.Y >= r.Y-pad && p.Y <= r.Y+r.Height+pad
}

// cursorInWidgetOrOverlay checks whether cursor lies over the Master Bot, an open Peek
// card, or the gap bridging the two so moving from the bot into Peek never flickers closed.
func cursorInWidgetOrOverlay(cursor mygo.Point, widgetBounds, overlayBounds mygo.Rectangle, peekOpen bool) bool {
	bot := widgetBotScreenRect(widgetBounds)
	if rectContainsPoint(bot, cursor, 4) {
		return true
	}
	if !peekOpen || overlayBounds.Width <= 0 || overlayBounds.Height <= 0 {
		return false
	}
	card := mygo.Rectangle{
		X:      overlayBounds.X + overlayShadowPad,
		Y:      overlayBounds.Y + overlayShadowPad,
		Width:  overlayBounds.Width - 2*overlayShadowPad,
		Height: overlayBounds.Height - 2*overlayShadowPad,
	}
	if rectContainsPoint(card, cursor, 2) {
		return true
	}
	var bridgeTop, bridgeBottom int
	switch {
	case card.Y+card.Height <= bot.Y:
		bridgeTop = card.Y + card.Height
		bridgeBottom = bot.Y
	case bot.Y+bot.Height <= card.Y:
		bridgeTop = bot.Y + bot.Height
		bridgeBottom = card.Y
	default:
		return false
	}
	bridgeLeft := max(card.X, bot.X-4)
	bridgeRight := min(card.X+card.Width, bot.X+bot.Width+4)
	if bridgeLeft > bridgeRight {
		bridgeLeft, bridgeRight = bot.X, bot.X+bot.Width
	}
	return cursor.X >= bridgeLeft && cursor.X <= bridgeRight && cursor.Y >= bridgeTop && cursor.Y <= bridgeBottom
}
