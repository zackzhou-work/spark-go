package main

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/zackzhou-work/spark-go/internal/monitor"
)

func TestWidgetSettingsRoundTripAndRecovery(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "widget.json")

	if got := loadWidgetSettings(path); got.Collapsed || got.Version != widgetSettingsVersion {
		t.Fatalf("missing file should default to expanded, got %+v", got)
	}

	var w widgetWriter
	w.save(path, widgetSettings{Collapsed: true, HasPosition: true, X: 1200, Y: 820}, true)
	w.wait()

	got, err := readWidgetSettings(path)
	if err != nil {
		t.Fatalf("read saved widget settings: %v", err)
	}
	if !got.Collapsed || !got.HasPosition || got.X != 1200 || got.Y != 820 || got.Version != widgetSettingsVersion {
		t.Fatalf("saved settings = %+v, want collapsed=true at (1200,820)", got)
	}

	if err := os.WriteFile(path, []byte(`{"version": 99}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if recovered := loadWidgetSettings(path); recovered.Collapsed || recovered.Version != widgetSettingsVersion {
		t.Fatalf("unsupported version should fall back to expanded, got %+v", recovered)
	}
}

func TestBuildWidgetSnapshotPriorityAndSnooze(t *testing.T) {
	now := time.Now()
	yesterday := now.Add(-48 * time.Hour)

	groups := []monitor.ProjectGroup{
		{
			ProjectName: "alpha",
			Sessions: []monitor.SessionItem{
				{ID: "local_1", Source: monitor.SourceClaude, Title: "Ask auth", State: monitor.Waiting, WaitReason: monitor.WaitQuestion, IsToday: true, ActivityAt: now.Add(-2 * time.Minute)},
				{ID: "local_2", Source: monitor.SourceClaude, Title: "Run tests", State: monitor.Waiting, WaitReason: monitor.WaitPermission, IsToday: true, ActivityAt: now.Add(-1 * time.Minute)},
			},
		},
		{
			ProjectName: "beta",
			Sessions: []monitor.SessionItem{
				{ID: "cx_1", Source: monitor.SourceCodex, Title: "Refactor", State: monitor.Running, IsToday: true, ActivityAt: now.Add(-3 * time.Minute)},
				{ID: "cx_2", Source: monitor.SourceCodex, Title: "Summary", State: monitor.Unread, IsToday: true, ActivityAt: now.Add(-4 * time.Minute)},
			},
		},
		{
			ProjectName: "gamma",
			Sessions: []monitor.SessionItem{
				{ID: "ag_1", Source: monitor.SourceAntigravity, Title: "Old task", State: monitor.Waiting, WaitReason: monitor.WaitPermission, IsToday: false, ActivityAt: yesterday},
				{ID: "ag_2", Source: monitor.SourceAntigravity, Title: "Done today", State: monitor.Completed, IsToday: true, ActivityAt: now.Add(-10 * time.Minute)},
			},
		},
	}

	snap := buildWidgetSnapshot(groups, nil)
	if snap.mood != moodNeedsYou || snap.prop.glyph != "!" || snap.prop.count != 1 {
		t.Fatalf("got mood=%v prop=%+v, want NeedsYou glyph=! count=1", snap.mood, snap.prop)
	}
	if len(snap.visibleAlerts) != 2 || snap.visibleAlerts[0].session.ID != "local_2" {
		t.Fatalf("alerts should sort newest first, got %+v", snap.visibleAlerts)
	}
	if snap.caughtUpCount != 1 {
		t.Fatalf("caughtUpCount = %d, want 1", snap.caughtUpCount)
	}

	snoozed := map[string]time.Time{
		sessionKey(groups[0].Sessions[0]): groups[0].Sessions[0].ActivityAt,
		sessionKey(groups[0].Sessions[1]): groups[0].Sessions[1].ActivityAt,
	}

	// Snoozing both waits drops Master Bot down to Working (from beta).
	snapSnoozed := buildWidgetSnapshot(groups, snoozed)
	if snapSnoozed.mood != moodWorking || len(snapSnoozed.visibleAlerts) != 0 {
		t.Fatalf("snoozed waits should drop mood to Working, got mood=%v alerts=%d", snapSnoozed.mood, len(snapSnoozed.visibleAlerts))
	}

	// New activity wakes the snoozed alert back up.
	groups[0].Sessions[0].ActivityAt = now
	snapWoken := buildWidgetSnapshot(groups, snoozed)
	if snapWoken.mood != moodNeedsYou || snapWoken.prop.glyph != "?" || len(snapWoken.visibleAlerts) != 1 {
		t.Fatalf("new activity should wake snoozed question, got mood=%v prop=%+v alerts=%d", snapWoken.mood, snapWoken.prop, len(snapWoken.visibleAlerts))
	}
}

func TestBuildWidgetSnapshotCapsAtThreeBubbles(t *testing.T) {
	now := time.Now()
	groups := []monitor.ProjectGroup{{
		ProjectName: "many",
		Sessions: []monitor.SessionItem{
			{ID: "local_1", Source: monitor.SourceClaude, Title: "One", State: monitor.Waiting, IsToday: true, ActivityAt: now.Add(-4 * time.Minute)},
			{ID: "local_2", Source: monitor.SourceClaude, Title: "Two", State: monitor.Waiting, IsToday: true, ActivityAt: now.Add(-3 * time.Minute)},
			{ID: "local_3", Source: monitor.SourceClaude, Title: "Three", State: monitor.Waiting, IsToday: true, ActivityAt: now.Add(-2 * time.Minute)},
			{ID: "local_4", Source: monitor.SourceClaude, Title: "Four", State: monitor.Waiting, IsToday: true, ActivityAt: now.Add(-1 * time.Minute)},
		},
	}}
	snap := buildWidgetSnapshot(groups, nil)
	if len(snap.visibleAlerts) != 3 || snap.overflowAlerts != 1 {
		t.Fatalf("got visible=%d overflow=%d, want 3 and 1", len(snap.visibleAlerts), snap.overflowAlerts)
	}
	if snap.visibleAlerts[0].session.ID != "local_4" {
		t.Fatalf("newest alert should be first, got %q", snap.visibleAlerts[0].session.ID)
	}
}

func TestLayoutOverlayBoundsAndEdgeFlipping(t *testing.T) {
	workArea := mygo.Rectangle{X: 0, Y: 25, Width: 1440, Height: 875}

	// Bottom-right corner: overlay sits above and right-aligned.
	bottomRight := mygo.Rectangle{X: 1320, Y: 780, Width: widgetWinSize, Height: widgetWinSize}
	b, above, tailRight := layoutOverlayBounds(bottomRight, workArea, 308, 120)
	if !above {
		t.Fatal("bottom-right widget should place overlay above")
	}
	if b.X+b.Width-overlayShadowPad > workArea.X+workArea.Width-overlayScreenPad {
		t.Fatalf("overlay right edge %d exceeds workArea", b.X+b.Width-overlayShadowPad)
	}
	if tailRight < 16 || tailRight > 308-16-bubbleTailSize {
		t.Fatalf("tailRight out of bounds: %v", tailRight)
	}

	// Top-left corner: overlay flips below and clamps inside left margin.
	topLeft := mygo.Rectangle{X: -10, Y: 25, Width: widgetWinSize, Height: widgetWinSize}
	b2, above2, _ := layoutOverlayBounds(topLeft, workArea, 308, 160)
	if above2 {
		t.Fatal("top-edge widget should flip overlay below")
	}
	if b2.X+overlayShadowPad < workArea.X+overlayScreenPad {
		t.Fatalf("left-clamped card X = %d, want >= %d", b2.X+overlayShadowPad, workArea.X+overlayScreenPad)
	}
}

func TestWidgetDragBoundsAllowsDockLevelBottomPlacement(t *testing.T) {
	display := mygo.Display{
		Bounds:   mygo.Rectangle{X: 0, Y: 0, Width: 1440, Height: 900},
		WorkArea: mygo.Rectangle{X: 0, Y: 25, Width: 1440, Height: 805}, // 70pt Dock excluded
	}
	bounds := widgetDragBounds(display)
	if bounds.Y != 25 || bounds.X != -widgetShadowOverhang || bounds.Width != 1440+2*widgetShadowOverhang || bounds.Y+bounds.Height != 900+widgetShadowOverhang {
		t.Fatalf("drag bounds = %+v", bounds)
	}
	dockSide := clampWindowPosition(mygo.Point{X: 1300, Y: 880}, bounds, widgetWinSize, widgetWinSize)
	bot := widgetBotScreenRect(mygo.Rectangle{X: dockSide.X, Y: dockSide.Y, Width: widgetWinSize, Height: widgetWinSize})
	if bot.Y+bot.Height != 900-widgetBotEdgeInset {
		t.Fatalf("dock-level bot bottom = %d, want %d", bot.Y+bot.Height, 900-widgetBotEdgeInset)
	}
	leftEdge := clampWindowPosition(mygo.Point{X: -40, Y: 10}, bounds, widgetWinSize, widgetWinSize)
	leftBot := widgetBotScreenRect(mygo.Rectangle{X: leftEdge.X, Y: leftEdge.Y, Width: widgetWinSize, Height: widgetWinSize})
	if leftBot.X != widgetBotEdgeInset || leftEdge.Y != 25 {
		t.Fatalf("top-left clamp = win:%+v bot:%+v, want bot.X=%d win.Y=25", leftEdge, leftBot, widgetBotEdgeInset)
	}
}

func TestWidgetCaughtUpStaysOpaque(t *testing.T) {
	a := demoApp()
	a.groups = nil
	a.widgetMode = true

	tt := ui.NewTester(a.widgetView, widgetWinSize, widgetWinSize)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	tt.Frame()

	center := tt.Image().RGBAAt(widgetWinSize/2, widgetWinSize/2)
	if center.A != 255 {
		t.Fatalf("caught-up widget center alpha = %d, want 255 (no idle fade)", center.A)
	}
}

func TestWidgetIgnoresPointerTracking(t *testing.T) {
	a := demoApp()
	a.groups = nil
	a.widgetMode = true

	// Render two widgetViews side-by-side in one frame so both share pt.Now().
	// Hovering over the left widget's edge would turn its face if pointer tracking were enabled.
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Row(c).Children(func() {
			a.widgetView(c)
			a.widgetView(c)
		})
	}, 2*widgetWinSize, widgetWinSize)
	tt.Frame()
	tt.Move(float32(widgetWinSize)-widgetBotInset+4, float32(widgetWinSize)/2)

	img := tt.Image()
	rowBytes := widgetWinSize * 4
	for y := range widgetWinSize {
		leftOff := y * img.Stride
		rightOff := y*img.Stride + widgetWinSize*4
		if !bytes.Equal(img.Pix[leftOff:leftOff+rowBytes], img.Pix[rightOff:rightOff+rowBytes]) {
			t.Fatalf("hovered floating widget at row %d differs from unhovered copy (pointer tracking still active)", y)
		}
	}
}

func TestCursorInWidgetOrOverlayBridge(t *testing.T) {
	wb := mygo.Rectangle{X: 1000, Y: 700, Width: widgetWinSize, Height: widgetWinSize}
	workArea := mygo.Rectangle{X: 0, Y: 25, Width: 1440, Height: 875}
	ob, _, _ := layoutOverlayBounds(wb, workArea, peekCardWidth, 200)

	bot := widgetBotScreenRect(wb)
	if !cursorInWidgetOrOverlay(mygo.Point{X: bot.X + 20, Y: bot.Y + 20}, wb, ob, false) {
		t.Fatal("cursor inside bot should hit")
	}
	// Cursor in the narrow bridge gap between Peek card and bot should stay hit when Peek is open.
	gapPoint := mygo.Point{X: bot.X + 20, Y: bot.Y - 4}
	if !cursorInWidgetOrOverlay(gapPoint, wb, ob, true) {
		t.Fatal("cursor in bridge gap should stay hit while Peek is open")
	}
	// Moving beside the bot under the wider card should NOT stay hit.
	cardLeft := ob.X + overlayShadowPad
	besideBot := mygo.Point{X: cardLeft + 20, Y: bot.Y + 20}
	if cursorInWidgetOrOverlay(besideBot, wb, ob, true) {
		t.Fatal("cursor beside bot under card should exit hover")
	}
	if cursorInWidgetOrOverlay(mygo.Point{X: 10, Y: 10}, wb, ob, true) {
		t.Fatal("far cursor should not hit")
	}
}

func TestTitleBarCollapseButtonTriggersCollapse(t *testing.T) {
	a := demoApp()
	collapsed := 0
	a.onCollapse = func() { collapsed++ }
	tt := newViewTester(a, 360, 640)

	if err := tt.Click("Collapse to widget"); err != nil {
		t.Fatalf("Collapse to widget button missing or unclickable: %v", err)
	}
	if collapsed != 1 {
		t.Fatalf("collapsed %d times, want 1", collapsed)
	}
}

func TestWidgetViewMoodsDragVsClickAndContextMenu(t *testing.T) {
	a := demoApp()
	tt := ui.NewTester(a.widgetView, widgetWinSize, widgetWinSize)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	tt.Frame()

	// Verify all 4 moods render cleanly across frames without panics.
	now := time.Now()
	moodGroups := [][]monitor.ProjectGroup{
		a.groups,
		{{ProjectName: "work", Sessions: []monitor.SessionItem{{ID: "cx_1", Source: monitor.SourceCodex, State: monitor.Running, IsToday: true, ActivityAt: now}}}},
		{{ProjectName: "read", Sessions: []monitor.SessionItem{{ID: "cx_2", Source: monitor.SourceCodex, State: monitor.Unread, IsToday: true, ActivityAt: now}}}},
		nil,
	}
	for _, mg := range moodGroups {
		a.groups = mg
		tt.Frame()
	}
	a.groups = moodGroups[0]
	tt.Frame()
	if _, ok := tt.Find("Spark floating widget"); !ok {
		t.Fatal("widget hit target should be labeled")
	}

	// Drag >= 4pt must NOT trigger click-to-expand.
	hit, ok := tt.Find("Spark floating widget")
	if !ok {
		t.Fatal("widget hit target not found")
	}
	cx, cy := hit.X+hit.W/2, hit.Y+hit.H/2
	a.widgetMode = true
	tt.Press(cx, cy)
	tt.Move(cx+14, cy+4)
	tt.Release(cx+14, cy+4)
	if !a.widgetMode {
		t.Fatal("dragging widget should keep widgetMode true")
	}

	// Click (< 4pt) must NOT expand out of widget mode.
	tt.ClickAt(cx, cy)
	if !a.widgetMode {
		t.Fatal("clicking widget without dragging should keep widgetMode true")
	}

	// Right-click opens native context menu with Open main window and Customize widget….
	a.widgetMode = true
	tt.Frame()
	if err := tt.RightClick("Spark floating widget"); err != nil {
		t.Fatalf("right click failed: %v", err)
	}
	wantMenu := []string{"Open main window", "Customize widget…", "-", "Quit Spark"}
	if got := tt.Menu(); !slices.Equal(got, wantMenu) {
		t.Fatalf("context menu = %v, want %v", got, wantMenu)
	}
	if err := tt.ChooseMenuItem("Open main window"); err != nil {
		t.Fatalf("choose Open main window failed: %v", err)
	}
	if a.widgetMode {
		t.Fatal("Open main window should expand from widget")
	}

	a.widgetMode = true
	tt.Frame()
	if err := tt.RightClick("Spark floating widget"); err != nil {
		t.Fatalf("second right click failed: %v", err)
	}
	if err := tt.ChooseMenuItem("Customize widget…"); err != nil {
		t.Fatalf("choose Customize widget failed: %v", err)
	}
	if a.widgetMode || a.editor == nil || !a.editor.widget {
		t.Fatalf("Customize widget should expand and open widget editor, got widgetMode=%v editor=%+v", a.widgetMode, a.editor)
	}
}

func TestOverlayPeekViewInteractions(t *testing.T) {
	a := demoApp()
	for i := range a.groups {
		for j := range a.groups[i].Sessions {
			if a.groups[i].Sessions[j].State == monitor.Waiting {
				a.groups[i].Sessions[j].State = monitor.Unread
			}
		}
	}
	a.widgetHoverPeek = true
	snap := a.widgetSnapshot()
	cw, ch := overlayCardSize(overlayPeek, snap)
	if cw != peekCardWidth {
		t.Fatalf("peek width = %d, want %d", cw, peekCardWidth)
	}
	tt := ui.NewTester(a.overlayView, cw+2*overlayShadowPad, ch+2*overlayShadowPad)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	tt.Frame()

	for _, want := range []string{"Agents", "acme-web", "data-pipeline", "search-api"} {
		if !tt.HasText(want) {
			t.Errorf("peek card missing %q; texts=%v", want, tt.Texts())
		}
	}
	for _, unwanted := range []string{"Today", "Open Spark ↗", "Click row to jump", "caught up", "Working ·", "to read"} {
		for _, got := range tt.Texts() {
			if strings.Contains(got, unwanted) {
				t.Errorf("peek card should not contain %q, found %q", unwanted, got)
			}
		}
	}

	a.widgetMode = true
	if err := tt.Click("acme-web"); err != nil {
		t.Fatal(err)
	}
	if len(tt.OpenedURLs()) != 1 || !strings.Contains(tt.OpenedURLs()[0], "local_1") {
		t.Fatalf("clicking acme-web should open running session URL, got %v", tt.OpenedURLs())
	}
	if !a.widgetMode || a.widgetHoverPeek {
		t.Fatalf("jumping from Peek should stay in widget mode and close Peek, got widgetMode=%v peek=%v", a.widgetMode, a.widgetHoverPeek)
	}

	// Home icon opens main window from active Peek.
	a.widgetHoverPeek = true
	tt.Frame()
	if err := tt.Click("Open main window"); err != nil {
		t.Fatalf("active peek Home icon click failed: %v", err)
	}
	if a.widgetMode {
		t.Fatal("clicking Home icon in active Peek should expand main window")
	}

	// Quiet state renders Option C centered All caught up with top-right Home icon and no secondary copy.
	a.groups = nil
	a.widgetMode = true
	a.widgetHoverPeek = true
	tt.Frame()
	if !tt.HasText("All caught up") {
		t.Fatalf("quiet peek missing All caught up, got %v", tt.Texts())
	}
	if tt.HasText("No agents waiting or running.") || tt.HasText("Agents") {
		t.Fatalf("quiet peek should not show secondary copy or Agents header, got %v", tt.Texts())
	}
	if err := tt.Click("Open main window"); err != nil {
		t.Fatalf("quiet peek Home icon click failed: %v", err)
	}
	if a.widgetMode {
		t.Fatal("clicking Home icon in quiet Peek should expand main window")
	}
}

func TestOverlayPeekScrollsBeyondFiveRows(t *testing.T) {
	now := time.Now()
	groups := []monitor.ProjectGroup{
		{ProjectName: "unread-1", Sessions: []monitor.SessionItem{{ID: "u1", Source: monitor.SourceClaude, State: monitor.Unread, IsToday: true, ActivityAt: now}}},
		{ProjectName: "run-1", Sessions: []monitor.SessionItem{{ID: "r1", Source: monitor.SourceCodex, State: monitor.Running, IsToday: true, ActivityAt: now.Add(-1 * time.Minute)}}},
		{ProjectName: "run-2", Sessions: []monitor.SessionItem{{ID: "r2", Source: monitor.SourceCodex, State: monitor.Running, IsToday: true, ActivityAt: now.Add(-2 * time.Minute)}}},
		{ProjectName: "run-3", Sessions: []monitor.SessionItem{{ID: "r3", Source: monitor.SourceCodex, State: monitor.Running, IsToday: true, ActivityAt: now.Add(-3 * time.Minute)}}},
		{ProjectName: "run-4", Sessions: []monitor.SessionItem{{ID: "r4", Source: monitor.SourceCodex, State: monitor.Running, IsToday: true, ActivityAt: now.Add(-4 * time.Minute)}}},
		{ProjectName: "run-5", Sessions: []monitor.SessionItem{{ID: "r5", Source: monitor.SourceCodex, State: monitor.Running, IsToday: true, ActivityAt: now.Add(-5 * time.Minute)}}},
		{ProjectName: "run-6", Sessions: []monitor.SessionItem{{ID: "r6", Source: monitor.SourceCodex, State: monitor.Running, IsToday: true, ActivityAt: now.Add(-6 * time.Minute)}}},
	}
	a := &app{groups: groups, widgetMode: true, widgetHoverPeek: true}
	snap := a.widgetSnapshot()
	if len(snap.peekRows) != 7 {
		t.Fatalf("peekRows = %d, want all 7 active rows preserved for scrolling", len(snap.peekRows))
	}
	contentH, viewportH := peekListHeight(snap.peekRows)
	wantViewportH := 5*peekCompactRowHeight + 4*peekRowGap
	if viewportH != wantViewportH || contentH <= viewportH {
		t.Fatalf("peekListHeight = (%d, %d), want contentH > viewportH == %d", contentH, viewportH, wantViewportH)
	}
	cw, ch := overlayCardSize(overlayPeek, snap)
	tt := ui.NewTester(a.overlayView, cw+2*overlayShadowPad, ch+2*overlayShadowPad)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	tt.Frame()
	if !tt.HasText("unread-1") || !tt.HasText("run-6") {
		t.Fatalf("scrollable peek should include both top and bottom rows in tree, got %v", tt.Texts())
	}
}

func TestOverlayBubblesTakePriorityOverHoverPeek(t *testing.T) {
	a := demoApp()
	a.widgetMode = true
	a.widgetHoverPeek = true
	a.overlayPlacedAbove = true
	snap := a.widgetSnapshot()
	if got := snap.activeOverlayMode(true); got != overlayBubbles {
		t.Fatalf("activeOverlayMode(true) with visibleAlerts = %v, want overlayBubbles", got)
	}

	cw, ch := overlayCardSize(overlayBubbles, snap)
	tt := ui.NewTester(a.overlayView, cw+2*overlayShadowPad, ch+2*overlayShadowPad)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	tt.Frame()

	if !tt.HasText("Respond") || tt.HasText("Agents") {
		t.Fatalf("callout bubbles should remain visible instead of Hover Peek; texts=%v", tt.Texts())
	}
}

func TestOverlayCalloutBubblesStackDismiss(t *testing.T) {
	now := time.Now()
	a := &app{
		widgetMode:         true,
		overlayPlacedAbove: true,
		overlayTailRight:   20,
		groups: []monitor.ProjectGroup{
			{ProjectName: "proj-a", Sessions: []monitor.SessionItem{{ID: "local_1", Source: monitor.SourceClaude, Title: "A", State: monitor.Waiting, WaitReason: monitor.WaitPermission, IsToday: true, ActivityAt: now.Add(-4 * time.Minute)}}},
			{ProjectName: "proj-b", Sessions: []monitor.SessionItem{{ID: "local_2", Source: monitor.SourceClaude, Title: "B", State: monitor.Waiting, WaitReason: monitor.WaitQuestion, IsToday: true, ActivityAt: now.Add(-3 * time.Minute)}}},
			{ProjectName: "proj-c", Sessions: []monitor.SessionItem{{ID: "local_3", Source: monitor.SourceClaude, Title: "C", State: monitor.Waiting, WaitReason: monitor.WaitPermission, IsToday: true, ActivityAt: now.Add(-2 * time.Minute)}}},
			{ProjectName: "proj-d", Sessions: []monitor.SessionItem{{ID: "local_4", Source: monitor.SourceClaude, Title: "D", State: monitor.Waiting, WaitReason: monitor.WaitPermission, IsToday: true, ActivityAt: now.Add(-1 * time.Minute)}}},
		},
	}
	snap := a.widgetSnapshot()
	cw, ch := overlayCardSize(overlayBubbles, snap)
	tt := ui.NewTester(a.overlayView, cw+2*overlayShadowPad, ch+2*overlayShadowPad)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	tt.Frame()

	for _, want := range []string{"+1 more ↗", "proj-d", "proj-c", "proj-b", "Wants permission · Claude", "Asked you a question · Claude", "Respond"} {
		if !tt.HasText(want) {
			t.Errorf("callout bubbles missing %q; texts=%v", want, tt.Texts())
		}
	}
	if tt.HasText("Respond in Claude") || tt.HasText("+1 more · Open Spark") {
		t.Errorf("callout bubbles should use simplified CTA and overflow copy, got %v", tt.Texts())
	}
	if tt.HasText("proj-a") {
		t.Error("4th oldest bubble should be collapsed into overflow")
	}

	// Dismissing snoozes the session (first match is the top of the stack, proj-b) and promotes proj-a.
	if err := tt.Click("Dismiss alert"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.HasText("proj-b") || !tt.HasText("proj-a") || tt.HasText("+1 more ↗") {
		t.Fatalf("Dismiss should snooze proj-b and pull proj-a into stack; texts=%v", tt.Texts())
	}

	// Dismissing again snoozes another session; the rest keep NeedsYou.
	if err := tt.Click("Dismiss alert"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if snapAfter := a.widgetSnapshot(); len(snapAfter.visibleAlerts) != 2 || snapAfter.mood != moodNeedsYou {
		t.Fatalf("dismissing one bubble should leave 2 alerts and keep NeedsYou, got alerts=%d mood=%v", len(snapAfter.visibleAlerts), snapAfter.mood)
	}
}

func TestWidgetCharacterEditorSavesAndStaysOpenWithoutProject(t *testing.T) {
	path := filepath.Join(t.TempDir(), "characters.json")
	a := demoApp()
	a.charactersAt = path
	a.openWidgetCharacterEditor()

	tt := newViewTester(a, 360, 640)
	if !tt.HasText("Custom character") || !tt.HasText("Floating widget") {
		t.Fatalf("widget editor should stay open with a.project==\"\" and show subtitle, got %v", tt.Texts())
	}
	if err := tt.Click("Cloud"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Pink"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Save"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.editor != nil {
		t.Fatal("editor should close after Save")
	}
	want := character{hue: colourIndex("pink"), shape: bodyIndex("cloud")}
	if got := a.widgetCharacter(); got != want {
		t.Fatalf("saved widget character = %v, want %v", got, want)
	}
	back, err := readCharacterSettings(path)
	if err != nil {
		t.Fatal(err)
	}
	if back.widgetCharacter() != want {
		t.Fatalf("on-disk widget character = %v, want %v", back.widgetCharacter(), want)
	}
}

func TestMainWindowNeedsYouShowsSourceSubtitle(t *testing.T) {
	a := demoApp()
	for _, width := range []int{640, 340} {
		tt := newViewTester(a, width, 640)
		if !tt.HasText("Wants permission · Claude") {
			t.Fatalf("main window width=%d missing source subtitle on Needs you card; texts=%v", width, tt.Texts())
		}
	}
}

func TestOverlayScreenAreaAndPeekAnchorGapDockLevel(t *testing.T) {
	display := mygo.Display{
		Bounds:   mygo.Rectangle{X: 0, Y: 0, Width: 1440, Height: 900},
		WorkArea: mygo.Rectangle{X: 0, Y: 25, Width: 1440, Height: 805},
	}
	area := overlayScreenArea(display)
	if area != (mygo.Rectangle{X: 0, Y: 25, Width: 1440, Height: 875}) {
		t.Fatalf("overlayScreenArea = %+v, want {0 25 1440 875}", area)
	}

	bounds := widgetDragBounds(display)
	dockPos := clampWindowPosition(mygo.Point{X: 1300, Y: 880}, bounds, widgetWinSize, widgetWinSize)
	wb := mygo.Rectangle{X: dockPos.X, Y: dockPos.Y, Width: widgetWinSize, Height: widgetWinSize}
	bot := widgetBotScreenRect(wb)

	peekH := 110
	ob, above, _ := layoutOverlayBoundsWithGap(wb, area, peekCardWidth, peekH, overlayAnchorGapForMode(overlayPeek))
	if !above {
		t.Fatal("dock-level peek should sit above widget")
	}
	cardBottom := ob.Y + ob.Height - overlayShadowPad
	if gap := bot.Y - cardBottom; gap != peekAnchorGap {
		t.Fatalf("dock-level peek gap = %d, want %d (bot.Y=%d cardBottom=%d)", gap, peekAnchorGap, bot.Y, cardBottom)
	}
	if got := overlayAnchorGapForMode(overlayBubbles); got != overlayAnchorGap {
		t.Fatalf("callout bubble gap = %d, want %d", got, overlayAnchorGap)
	}
}

func TestOverlayRevealEnterExitForPeekAndBubbles(t *testing.T) {
	var r overlayReveal
	t0 := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	snap := demoApp().widgetSnapshot()

	// Both Peek and event-triggered Callout Bubbles animate in and out cleanly.
	for _, mode := range []overlayMode{overlayPeek, overlayBubbles} {
		r = overlayReveal{}
		r.setTarget(mode, snap, t0)
		p0, anim0 := r.eval(t0, false)
		if !anim0 || p0 != 0 || r.mode != mode {
			t.Fatalf("mode %v enter start = (%v, %v, mode=%v), want (0, true)", mode, p0, anim0, r.mode)
		}
		pMid, animMid := r.eval(t0.Add(overlayEnterDuration/2), false)
		if !animMid || pMid <= 0 || pMid >= 1 {
			t.Fatalf("mode %v enter mid = (%v, %v), want 0<p<1 and animating", mode, pMid, animMid)
		}
		pEnd, animEnd := r.eval(t0.Add(overlayEnterDuration), false)
		if animEnd || pEnd != 1 || !r.active {
			t.Fatalf("mode %v enter end = (%v, %v, active=%v), want (1, false, true)", mode, pEnd, animEnd, r.active)
		}

		// Exit preserves exit snapshot/mode during fade, then clears once complete.
		tExit := t0.Add(200 * time.Millisecond)
		r.setTarget(overlayNone, widgetSnapshot{}, tExit)
		pExitMid, animExitMid := r.eval(tExit.Add(overlayExitDuration/2), false)
		if !animExitMid || pExitMid <= 0 || pExitMid >= 1 || r.mode != mode || len(r.snap.visibleAlerts) != len(snap.visibleAlerts) {
			t.Fatalf("mode %v exit mid = (%v, %v, mode=%v), want preserving snapshot during fade", mode, pExitMid, animExitMid, r.mode)
		}
		pExitEnd, animExitEnd := r.eval(tExit.Add(overlayExitDuration), false)
		if animExitEnd || pExitEnd != 0 || r.active || r.mode != overlayNone {
			t.Fatalf("mode %v exit end = (%v, %v, active=%v, mode=%v), want (0, false, false, none)", mode, pExitEnd, animExitEnd, r.active, r.mode)
		}
	}

	// ReduceMotion snaps immediately.
	r.setTarget(overlayBubbles, snap, t0)
	pSnap, animSnap := r.eval(t0, true)
	if animSnap || pSnap != 1 {
		t.Fatalf("reduce motion enter = (%v, %v), want (1, false)", pSnap, animSnap)
	}
}

func TestWidgetRevealScalingAndOpacity(t *testing.T) {
	a := demoApp()
	a.widgetMode = true

	// Zero-value widgetReveal renders at full scale & opacity.
	tt := ui.NewTester(a.widgetView, widgetWinSize, widgetWinSize)
	tt.Frame()
	if tt.Image().RGBAAt(widgetWinSize/2, widgetWinSize/2).A != 255 {
		t.Fatal("default widgetReveal should render opaque center")
	}

	// Hidden reveal (opacity <= 0.005) renders transparent stage.
	a.widgetAnim = widgetReveal{active: true, scale: widgetMinScale, opacity: 0}
	tt.Frame()
	if got := tt.Image().RGBAAt(widgetWinSize/2, widgetWinSize/2).A; got != 0 {
		t.Fatalf("hidden widgetReveal alpha = %d, want 0", got)
	}

	// Mid-collapse reveal renders smaller translucent avatar cleanly inside stage.
	a.widgetAnim = widgetReveal{active: true, scale: 0.75, opacity: 0.5}
	tt.Frame()
	if got := tt.Image().RGBAAt(widgetWinSize/2, widgetWinSize/2).A; got == 0 || got == 255 {
		t.Fatalf("mid widgetReveal center alpha = %d, want translucent 0<alpha<255", got)
	}
}

func TestOverlayPeekHoverHighlightsWhenWindowUnfocused(t *testing.T) {
	a := demoApp()
	for i := range a.groups {
		for j := range a.groups[i].Sessions {
			if a.groups[i].Sessions[j].State == monitor.Waiting {
				a.groups[i].Sessions[j].State = monitor.Unread
			}
		}
	}
	a.widgetHoverPeek = true
	a.overlayPlacedAbove = true
	snap := a.widgetSnapshot()
	cw, ch := overlayCardSize(overlayPeek, snap)
	tt := ui.NewTester(a.overlayView, cw+2*overlayShadowPad, ch+2*overlayShadowPad)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	tt.SetFocused(false)
	tt.Frame()

	homeRect, ok := tt.Find("Open main window")
	if !ok {
		t.Fatal("missing Open main window button")
	}
	rowRect, ok := tt.Find("search-api")
	if !ok {
		t.Fatal("missing search-api row")
	}

	rectBytes := func(img []byte, stride int, r ui.Rect) []byte {
		x0, y0 := int(r.X), int(r.Y)
		x1, y1 := int(r.X+r.W), int(r.Y+r.H)
		var out []byte
		for y := y0; y < y1; y++ {
			off := y*stride + x0*4
			out = append(out, img[off:off+(x1-x0)*4]...)
		}
		return out
	}

	baseImg := tt.Image()
	homeBefore := rectBytes(baseImg.Pix, baseImg.Stride, homeRect)
	rowBefore := rectBytes(baseImg.Pix, baseImg.Stride, rowRect)

	// Hover home icon while overlay window is unfocused.
	tt.Move(homeRect.X+homeRect.W/2, homeRect.Y+homeRect.H/2)
	if tt.Cursor() != ui.CursorPointer {
		t.Fatalf("home icon hover cursor = %v, want CursorPointer", tt.Cursor())
	}
	homeAfter := rectBytes(tt.Image().Pix, tt.Image().Stride, homeRect)
	if bytes.Equal(homeBefore, homeAfter) {
		t.Fatal("hovering Open main window icon in unfocused overlay produced no visual change")
	}

	// Hover session row while overlay window is unfocused.
	tt.Move(rowRect.X+rowRect.W/2, rowRect.Y+rowRect.H/2)
	if tt.Cursor() != ui.CursorPointer {
		t.Fatalf("session row hover cursor = %v, want CursorPointer", tt.Cursor())
	}
	rowAfter := rectBytes(tt.Image().Pix, tt.Image().Stride, rowRect)
	if bytes.Equal(rowBefore, rowAfter) {
		t.Fatal("hovering session row in unfocused overlay produced no visual change")
	}
}
