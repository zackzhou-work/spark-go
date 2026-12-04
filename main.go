package main

import (
	"flag"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/zackzhou-work/spark-go/internal/monitor"
)

// sideState is everything the window shows besides its session groups: the hooks each agent
// needs and what pi's setup line goes by, all of it read from disk
type sideState struct {
	hooked        bool
	codexHooked   bool
	piState       monitor.PiExtensionState
	piInstalledAt time.Time
	piInstallID   string
	piReported    bool
	piInstalled   bool

	// cursorState is what spark's own Cursor hooks look like on disk, cursorDetected keeps the
	// subject out of the window for people who don't run Cursor, and cursorReported says whether
	// the installed helper has actually written an event
	cursorState    monitor.CursorHookState
	cursorMeta     monitor.CursorInstallMeta
	cursorDetected bool
	cursorReported bool
}

func readSideState(home string) sideState {
	side := sideState{
		hooked:      monitor.HookInstalled(home),
		codexHooked: monitor.CodexHooksInstalled(home),
		piState:     monitor.PiExtensionOnDisk(home),
		piReported:  monitor.PiReported(home),
	}
	side.piInstalledAt = monitor.PiInstalledAt(home)
	side.piInstallID = monitor.PiInstalledID(home)
	side.piInstalled = side.piState == monitor.PiExtensionCurrent
	side.cursorState = monitor.CursorHooksOnDisk(home)
	side.cursorDetected = monitor.CursorPresent(home)
	if meta, ok := monitor.ReadCursorInstallMeta(home); ok {
		side.cursorMeta = meta
	}
	return side
}

// readSideStateFor adds what only the scanner knows: whether Cursor's helper has ever reported
func readSideStateFor(scanner *monitor.Scanner, home string) sideState {
	side := readSideState(home)
	side.cursorReported = scanner.CursorReported()
	return side
}

type sideStateStamp [9][2]int64

type sideStateCache struct {
	home  string
	stamp sideStateStamp
	side  sideState
	valid bool
}

func (c *sideStateCache) readFor(scanner *monitor.Scanner) sideState {
	stamp := statSideState(c.home)
	if !c.valid || stamp != c.stamp {
		c.side = readSideState(c.home)
		c.stamp = stamp
		c.valid = true
	}
	side := c.side
	side.cursorReported = scanner.CursorReported()
	return side
}

func statSideState(home string) sideStateStamp {
	paths := [9]string{
		filepath.Join(home, ".claude", "settings.json"),
		monitor.CodexHooksPath(home),
		monitor.PiExtensionPath(home),
		monitor.PiReceiptDir(home),
		monitor.CursorHooksPath(home),
		monitor.CursorHelperPath(home),
		monitor.CursorInstallPath(home),
		monitor.CursorAppPath(),
		monitor.CursorGlobalDBPath(home),
	}
	var out sideStateStamp
	for i, p := range paths {
		if info, err := os.Stat(p); err == nil {
			out[i] = [2]int64{info.ModTime().UnixNano(), info.Size()}
		}
	}
	return out
}

func main() {
	// Cursor runs this executable as a hook. That path must not touch flags, the scanner or
	// the app, so it comes first and returns
	if isCursorHookRun(os.Args) {
		os.Exit(runCursorHook(os.Stdin))
	}
	if isCursorInstallRun(os.Args) {
		os.Exit(runCursorInstall())
	}
	if isCursorUninstallRun(os.Args) {
		os.Exit(runCursorUninstall())
	}

	avatars := flag.Bool("avatars", false, "open the character preview instead of the monitor")
	flag.Parse()
	if *avatars {
		runAvatarGallery()
		return
	}

	scanner := monitor.NewScanner()
	home, _ := os.UserHomeDir()
	// The saved characters are read once here, not in the view: a build must not touch the
	// disk, and a file that can't be read has to stay unread rather than be written over
	charactersAt := charactersPath(home)
	characters, charactersErr := readCharacterSettings(charactersAt)
	if charactersErr != nil {
		log.Printf("[Characters] reading %s failed, saving stays off: %v", charactersAt, charactersErr)
	}
	noticesAt := noticesPath(home)
	notices := loadNoticeSettings(noticesAt)
	widgetAt := widgetSettingsPath(home)
	widgetCfg := loadWidgetSettings(widgetAt)
	a := &app{
		scanner:          scanner,
		pinned:           true,
		groups:           scanner.ScanAll(),
		characters:       characters,
		charactersErr:    charactersErr,
		charactersAt:     charactersAt,
		notices:          notices,
		noticesAt:        noticesAt,
		widgetSettings:   widgetCfg,
		widgetSettingsAt: widgetAt,
	}
	// The state the window starts with is also the watcher's baseline, so the two cannot
	// disagree about what has already been published
	sideCache := &sideStateCache{home: home}
	side := sideCache.readFor(scanner)
	a.applySideState(side)

	mygo.App.WhenReady(func() {
		win := mygo.NewWindow(mygo.WindowOptions{
			Width:     360,
			Height:    640,
			MinWidth:  minWidth,
			MinHeight: 300,
			Hidden:    widgetCfg.Collapsed,
			StateKey:  "main",
			// Traffic light offset from the window's top-left: x lines up with the title
			// bar's left inset, y puts the three buttons on the same centre line as the pin
			TitleBarStyle:        mygo.TitleBarHidden,
			TrafficLightPosition: &mygo.Point{X: 14, Y: 18},
			Transparent:          true,
			AlwaysOnTop:          true,
			Content:              ui.View(a.view),
		})
		a.win = win
		// A remembered window size isn't subject to MinWidth, so a window narrowed earlier is
		// widened back here
		if w, h := win.Size(); w < minWidth {
			win.SetSize(minWidth, h)
		}

		defPos := defaultWidgetPosition(mygo.Screen.PrimaryDisplay().WorkArea, widgetWinSize, widgetWinSize)
		if widgetCfg.HasPosition {
			saved := mygo.Point{X: widgetCfg.X, Y: widgetCfg.Y}
			dragBounds := widgetDragBounds(mygo.Screen.DisplayNearestPoint(saved))
			defPos = clampWindowPosition(saved, dragBounds, widgetWinSize, widgetWinSize)
		}
		widgetWin := mygo.NewWindow(mygo.WindowOptions{
			Title:         "Spark Widget",
			Width:         widgetWinSize,
			Height:        widgetWinSize,
			X:             defPos.X,
			Y:             defPos.Y,
			Hidden:        true,
			Frameless:     true,
			DisableResize: true,
			DisableShadow: true,
			AlwaysOnTop:   true,
			Transparent:   true,
			Content:       ui.View(a.widgetView),
		})
		configureFloatingWidgetWindow(widgetWin)
		if w, h := widgetWin.Size(); w != widgetWinSize || h != widgetWinSize {
			widgetWin.SetSize(widgetWinSize, widgetWinSize)
		}
		widgetWin.SetVisibleOnAllWorkspaces(true)
		a.widgetWin = widgetWin

		overlayWin := mygo.NewWindow(mygo.WindowOptions{
			Title:         "Spark Overlay",
			Width:         peekCardWidth + 2*overlayShadowPad,
			Height:        220,
			Hidden:        true,
			Frameless:     true,
			DisableResize: true,
			DisableShadow: true,
			AlwaysOnTop:   true,
			Transparent:   true,
			Content:       ui.View(a.overlayView),
		})
		overlayWin.SetVisibleOnAllWorkspaces(true)
		configureFloatingOverlayWindow(overlayWin)
		a.overlayWin = overlayWin

		mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) {
			a.quitting = true
			a.stopModeTransition()
			a.stopHoverWatcher()
		})
		win.OnClose(func(e *mygo.CloseEvent) {
			if !a.quitting {
				e.PreventDefault()
				a.collapseToWidget()
			}
		})
		widgetWin.OnClose(func(e *mygo.CloseEvent) {
			if !a.quitting {
				e.PreventDefault()
			}
		})
		overlayWin.OnClose(func(e *mygo.CloseEvent) {
			if !a.quitting {
				e.PreventDefault()
			}
		})
		mygo.App.OnActivate(func(bool) {
			if a.widgetMode {
				a.expandFromWidget()
			}
		})

		if widgetCfg.Collapsed {
			a.enterWidgetModeOnStartup()
		}

		var closed atomic.Bool
		win.OnClosed(func() {
			closed.Store(true)
			a.stopModeTransition()
			a.stopHoverWatcher()
		})
		last := a.groups
		lastSide := side
		// The "minutes ago" labels don't refresh on file changes, so rebuild the view once a
		// minute
		go func() {
			ticker := time.NewTicker(time.Minute)
			defer ticker.Stop()
			for range ticker.C {
				if closed.Load() {
					return
				}
				win.Update(func() {
					a.syncWidget()
				})
			}
		}()
		monitor.Watch(scanner, func(groups []monitor.ProjectGroup) bool {
			if closed.Load() {
				return false
			}
			// What the window shows besides its groups comes from disk, so it is read here on
			// the scan goroutine rather than in the view, which rebuilds several times for one
			// event. A hook or a receipt can arrive without changing any group, so both have to
			// be compared, not just the groups
			side := sideCache.readFor(scanner)
			if reflect.DeepEqual(groups, last) && side == lastSide {
				return true
			}
			last, lastSide = groups, side
			win.Update(func() {
				a.groups = groups
				a.applySideState(side)
				a.syncWidget()
			})
			return true
		})
	})
	if err := mygo.App.Run(); err != nil {
		a.noticeSave.wait()
		a.widgetSave.wait()
		log.Fatal(err)
	}
	a.noticeSave.wait()
	a.widgetSave.wait()
}
