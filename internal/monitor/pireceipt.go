package monitor

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// The extension reports the same three states Herdr does, plus exited for a pi process that is
// going away. exited needs no case of its own in the state rules: a session whose process is
// gone takes the same path as an idle one, where an unseen turn is still new
const (
	piWorking = "working"
	piBlocked = "blocked"
	piIdle    = "idle"
	piExited  = "exited"
)

const (
	// A receipt older than this says nothing about a running process. The extension writes
	// on every change and every few minutes besides, so a file this stale belongs to a
	// process that died, or to a pid that has since been reused
	piReceiptLiveWindow = 7 * 24 * time.Hour
	// Receipts for sessions whose process is long gone are deleted this long after their
	// last update
	piReceiptRetention = 30 * 24 * time.Hour
	// Receipts are read every scan but only pruned this often
	piReceiptPruneEvery = time.Hour
	// How far a receipt's started-at may sit from the process table's answer: one is a
	// millisecond clock and the other whole seconds
	piStartedTolerance = 5
)

// piLive is a live signal about one session: the extension's report on the pi process, or
// Herdr's view of the terminal it runs in
type piLive struct {
	Status string
	// FromHerdr says the status is Herdr's, which distinguishes a finished turn the user has
	// seen from one they haven't; the extension reports the same words without knowing that
	FromHerdr bool
	BlockKind string
	Tool      string
	// PID is the pi process the report is about: the extension's own, or the foreground pid of
	// the terminal Herdr matched it to
	PID int
	// Terminal is what showing the session asks for, empty when nothing can show it
	Terminal string
}

// PiReceipt is what the extension writes, one file per session. Each write replaces the
// last, and the file's own mtime is the update time
type PiReceipt struct {
	// Install is the identity of the extension file that wrote this, which the installer
	// writes into it
	Install     string `json:"install"`
	SessionID   string `json:"sessionId"`
	SessionPath string `json:"sessionPath"`
	PID         int    `json:"pid"`
	State       string `json:"state"`
	BlockKind   string `json:"blockKind"`
	Tool        string `json:"tool"`
	UpdatedAtMs int64  `json:"updatedAtMs"`
	// StartedAtMs is when the pi process started, which is what tells a reused pid from the
	// process the receipt was written for
	StartedAtMs int64 `json:"startedAtMs"`
	LastInputMs int64 `json:"lastInputAtMs"`
}

// PiReceiptDir is where the extension writes its per-session files
func PiReceiptDir(home string) string {
	return filepath.Join(home, ".config", "spark", "pi")
}

// piReceipts is the live state and the read receipts found in that directory, both keyed by
// session path and by session ID
type piReceipts struct {
	live map[string]piLive
	seen map[string]int64
}

// ReadPiReceipts reads every receipt. A reported state is only believed while the pi process
// behind it is running: a session whose process is gone is over, whatever the file last
// said, though the user's last input still counts as having seen it
func ReadPiReceipts(dir string) piReceipts {
	var procs procSnapshot
	return readPiReceiptsWithCache(dir, nil, &procs)
}

func (s *Scanner) readPiReceiptsCached(dir string, procs *procSnapshot) piReceipts {
	if s.piReceiptCache == nil {
		s.piReceiptCache = map[string]piReceiptCached{}
	}
	return readPiReceiptsWithCache(dir, s.piReceiptCache, procs)
}

func readPiReceiptsWithCache(dir string, cache map[string]piReceiptCached, procs *procSnapshot) piReceipts {
	out := piReceipts{live: map[string]piLive{}, seen: map[string]int64{}}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if cache != nil {
			clear(cache)
		}
		return out
	}
	nowMs := time.Now().UnixMilli()
	alive := map[int]bool{}
	var seen map[string]struct{}
	if cache != nil {
		seen = make(map[string]struct{}, len(entries))
	}
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".json" {
			continue
		}
		path := filepath.Join(dir, e.Name())
		var r PiReceipt
		var ok bool
		if cache != nil {
			seen[path] = struct{}{}
			if info, infoErr := e.Info(); infoErr == nil {
				stamp := stampFromInfo(info)
				if cached, hit := cache[path]; hit && cached.stamp == stamp {
					r, ok = cached.receipt, cached.ok
				} else if content, readErr := os.ReadFile(path); readErr == nil {
					ok = json.Unmarshal(content, &r) == nil && r.SessionPath != ""
					cache[path] = piReceiptCached{stamp: stamp, receipt: r, ok: ok}
				}
			}
		} else if content, readErr := os.ReadFile(path); readErr == nil {
			ok = json.Unmarshal(content, &r) == nil && r.SessionPath != ""
		}
		if !ok {
			continue
		}
		keys := []string{r.SessionPath}
		if r.SessionID != "" {
			keys = append(keys, r.SessionID)
		}
		if r.LastInputMs > 0 {
			for _, k := range keys {
				out.seen[k] = max(out.seen[k], r.LastInputMs)
			}
		}
		if r.State == "" || nowMs-r.UpdatedAtMs > piReceiptLiveWindow.Milliseconds() {
			continue
		}
		// A session that ended says so, and its process being gone is the point rather than a
		// reason to doubt it; the badge window still applies to it
		if r.State != piExited {
			if !processAliveCached(alive, r.PID) {
				continue
			}
			if !sameProcess(procs.startsByPID(), r) {
				// The pid answers, but not the process that wrote this: a crashed pi whose pid
				// was reused. Its state is worthless, though its last input still counts as a look
				continue
			}
		}
		for _, k := range keys {
			out.live[k] = piLive{Status: r.State, BlockKind: r.BlockKind, Tool: r.Tool, PID: r.PID}
		}
	}
	if cache != nil {
		for path := range cache {
			if _, ok := seen[path]; !ok {
				delete(cache, path)
			}
		}
	}
	return out
}

// processStarts maps each live pid to when it started, so a receipt can be checked against
// the process that answers to its pid now
func processStarts() map[int]int64 {
	procs := listProcesses()
	out := make(map[int]int64, len(procs))
	for _, p := range procs {
		out[p.pid] = p.startTime
	}
	return out
}

// sameProcess compares a receipt's recorded start time with the process table's. An unknown
// pid, or a receipt from an older extension that doesn't say, is taken at its word: this
// exists to catch a reused pid, not to doubt every receipt
func sameProcess(starts map[int]int64, r PiReceipt) bool {
	started, known := starts[r.PID]
	if !known || r.StartedAtMs <= 0 {
		return true
	}
	diff := started - r.StartedAtMs/1000
	return diff >= -piStartedTolerance && diff <= piStartedTolerance
}

// processAliveCached asks the system about each pid once per scan
func processAliveCached(cache map[int]bool, pid int) bool {
	if known, ok := cache[pid]; ok {
		return known
	}
	living := processAlive(pid)
	cache[pid] = living
	return living
}

// prunePiReceipts deletes receipts whose process is gone and whose last update is ancient,
// so the directory doesn't keep growing with every session ever run
func prunePiReceipts(dir string, now time.Time) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".json" {
			continue
		}
		info, err := e.Info()
		if err != nil || now.Sub(info.ModTime()) < piReceiptRetention {
			continue
		}
		path := filepath.Join(dir, e.Name())
		content, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var r PiReceipt
		if json.Unmarshal(content, &r) != nil {
			continue
		}
		if r.PID > 0 && processAlive(r.PID) {
			continue
		}
		_ = os.Remove(path)
	}
}
