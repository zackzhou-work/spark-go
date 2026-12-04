package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/zackzhou-work/spark-go/internal/monitor"
)

func TestBodySpriteCacheAndGeometry(t *testing.T) {
	sep := ui.Hex("#FFFFFF")
	shadow := ui.Hex("#000000").Alpha(0.24)
	for shape := range len(bodies) {
		ch := character{hue: 7, shape: shape}
		bm1 := getBodySprite(ch, sep, 0.08, shadow)
		bm2 := getBodySprite(ch, sep, 0.08, shadow)
		if bm1 == nil {
			t.Fatalf("shape %d returned nil bitmap", shape)
		}
		if bm1 != bm2 {
			t.Fatalf("shape %d did not reuse cached *ui.Bitmap", shape)
		}
		w, h := bm1.Size()
		if w != spritePx || h != spritePx {
			t.Fatalf("shape %d sprite size = %dx%d, want %dx%d", shape, w, h, spritePx, spritePx)
		}
		field := bodyShapeField(shape)
		center := field.mask[(spritePx/2)*spritePx+(spritePx/2)]
		if center < 0.99 {
			t.Fatalf("shape %d center coverage = %.2f, want ~1.0", shape, center)
		}
	}
}

func TestRestingMoodsDoNotAnimate(t *testing.T) {
	for _, m := range []mood{moodCaughtUp, moodUnknown, moodToRead} {
		if moodAnimates(m) {
			t.Errorf("resting mood %v should not animate at idle", m)
		}
	}
	for _, m := range []mood{moodWorking, moodNeedsYou} {
		if !moodAnimates(m) {
			t.Errorf("active mood %v should animate", m)
		}
	}
}

func TestOverlayBubblesRenderWithStaticAvatars(t *testing.T) {
	a := &app{
		widgetMode: true,
		groups: []monitor.ProjectGroup{{
			ProjectName: "alpha",
			Sessions: []monitor.SessionItem{{
				ID:         "local_1",
				Source:     monitor.SourceClaude,
				Title:      "Run tests",
				State:      monitor.Waiting,
				WaitReason: monitor.WaitPermission,
				IsToday:    true,
				ActivityAt: time.Now(),
			}},
		}},
	}
	snap := a.widgetSnapshot()
	if !a.widgetHasAlerts || len(snap.visibleAlerts) != 1 {
		t.Fatalf("expected 1 visible alert and widgetHasAlerts=true, got %+v", snap)
	}
	tt := ui.NewTester(a.overlayView, bubbleCardWidth+2*overlayShadowPad, 220)
	tt.SetScale(2)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	tt.Frame()
	if !tt.HasText("alpha") {
		t.Fatal("overlay bubble did not render alert project")
	}
}

func BenchmarkWidgetAvatarFrame(b *testing.B) {
	ch := character{hue: colourIndex("blue"), shape: bodyIndex("cloud")}
	pr := prop{
		sep:      ui.Hex("#FFFFFF"),
		sepScale: 0.08,
		shadow:   ui.Hex("#000000").Alpha(0.24),
	}
	var step int
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Box(c).Size(widgetWinSize, widgetWinSize).Center().Children(func() {
			ui.Box(c).Size(widgetAvatarSize, widgetAvatarSize).Draw(func(pt *ui.Painter, r ui.Rect) {
				p := pose{mood: moodWorking, squash: 1, blink: 1}
				idle(&p, widgetSeed, avatarEpoch.Add(time.Duration(step)*33*time.Millisecond))
				paintAvatar(pt, r, ch, p, pr)
			})
		})
	}, widgetWinSize, widgetWinSize)
	tt.SetScale(2)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	tt.Frame() // warm sprite cache

	b.ResetTimer()
	for i := range b.N {
		step = i
		tt.Frame()
	}
}

