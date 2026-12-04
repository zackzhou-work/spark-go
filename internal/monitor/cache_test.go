package monitor

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestStatSQLiteDetectsMainAndWALWrites(t *testing.T) {
	path := newFixtureDB(t, fixtureHeaderColumns, fixtureComposer{id: "s1", value: `{"name":"v1"}`})
	writer, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	if _, err := writer.Exec("PRAGMA journal_mode=WAL"); err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Exec("UPDATE composerHeaders SET value = ?", `{"name":"v2"}`); err != nil {
		t.Fatal(err)
	}

	s1 := statSQLite(path)
	if !s1.db.exists {
		t.Fatal("expected db to exist")
	}
	// Reading must not change statSQLite (only touches -shm).
	if _, err := ReadCursorHeaders(path, time.Now()); err != nil {
		t.Fatal(err)
	}
	s2 := statSQLite(path)
	if s1 != s2 {
		t.Fatalf("read changed sqlite stamp: %+v vs %+v", s1, s2)
	}

	time.Sleep(2 * time.Millisecond)
	if _, err := writer.Exec("UPDATE composerHeaders SET value = ?", `{"name":"v3-longer"}`); err != nil {
		t.Fatal(err)
	}
	s3 := statSQLite(path)
	if s3 == s2 {
		t.Fatalf("WAL write did not invalidate sqlite stamp: %+v", s3)
	}
}

func TestWatchSourceRootsRoutesBySource(t *testing.T) {
	claudeDir := t.TempDir()
	agDir := t.TempDir()

	events, closeFn := watchSourceRoots([]watchRoot{
		{dir: claudeDir, source: sourceClaude},
		{dir: agDir, source: sourceAntigravity, shallow: true},
	}, "")
	if events == nil {
		t.Fatal("failed to start source watcher")
	}
	defer closeFn()

	if err := os.WriteFile(filepath.Join(claudeDir, "s1.json"), []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}
	select {
	case mask := <-events:
		if mask != sourceClaude {
			t.Fatalf("claude write emitted mask %b, want %b", mask, sourceClaude)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for claude write event")
	}

	if err := os.WriteFile(filepath.Join(agDir, "conversation_summaries.db-wal"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	select {
	case mask := <-events:
		if mask != sourceAntigravity {
			t.Fatalf("antigravity WAL write emitted mask %b, want %b", mask, sourceAntigravity)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for antigravity write event")
	}
}

func TestScanSourcesPreservesUntouchedSources(t *testing.T) {
	empty := t.TempDir()
	claudeDir := filepath.Join(empty, "claude-sessions")
	if err := os.MkdirAll(claudeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	sessionJSON := `{"sessionId":"local_1","title":"Initial","originCwd":"/tmp/alpha","lastActivityAt":` +
		`1760000000000,"lastFocusedAt":1760000000000}`
	if err := os.WriteFile(filepath.Join(claudeDir, "s1.json"), []byte(sessionJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	s := &Scanner{
		SessionsDir:  claudeDir,
		ProjectsRoot: filepath.Join(empty, "projects"),
		HooksDir:     filepath.Join(empty, "hooks"),
		CodexRoot:    filepath.Join(empty, "codex"),
		CodexHome:    filepath.Join(empty, "codex-home"),
		CodexHookDir: filepath.Join(empty, "codex-hooks"),
		PiRoot:       filepath.Join(empty, "pi"),
		PiReceiptDir: filepath.Join(empty, "pi-receipts"),
		HerdrCore:    filepath.Join(empty, "herdr.sock"),
		CursorDB:     filepath.Join(empty, "state.vscdb"),
		CursorUserDir: filepath.Join(empty, "cursor-user"),
		CursorEventsRoot: filepath.Join(empty, "cursor-events"),
		CursorAppPath: filepath.Join(empty, "Cursor.app"),
		cpu:          newCPUSampler(),
	}

	g1 := s.scanSources(sourceAll, now)
	if len(g1) != 1 || g1[0].ProjectName != "alpha" {
		t.Fatalf("initial scan = %+v, want alpha", g1)
	}

	// Rescan only Cursor (empty): cached Claude result must stay intact.
	g2 := s.scanSources(sourceCursor, now)
	if len(g2) != 1 || g2[0].ProjectName != "alpha" || g2[0].Sessions[0].Title != "Initial" {
		t.Fatalf("cursor-only rescan lost claude cache: %+v", g2)
	}

	// Update Claude session file and rescan only Claude.
	time.Sleep(2 * time.Millisecond)
	updatedJSON := `{"sessionId":"local_1","title":"Updated title","originCwd":"/tmp/alpha","lastActivityAt":` +
		`1760000000000,"lastFocusedAt":1760000000000}`
	if err := os.WriteFile(filepath.Join(claudeDir, "s1.json"), []byte(updatedJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	g3 := s.scanSources(sourceClaude, now)
	if len(g3) != 1 || g3[0].Sessions[0].Title != "Updated title" {
		t.Fatalf("claude-only rescan did not pick up update: %+v", g3)
	}
}

func BenchmarkScanAllRealWarm(b *testing.B) {
	s := NewScanner()
	s.ScanAll() // warm caches
	b.ResetTimer()
	for range b.N {
		s.ScanAll()
	}
}

