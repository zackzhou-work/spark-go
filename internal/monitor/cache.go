package monitor

import (
	"io/fs"
	"os"
	"strings"
)

// sourceMask identifies which agent sources need rescanning.
type sourceMask uint8

const (
	sourceClaude sourceMask = 1 << iota
	sourceCodex
	sourcePi
	sourceCursor
	sourceAntigravity
	sourceAll = sourceClaude | sourceCodex | sourcePi | sourceCursor | sourceAntigravity
)

// fileStamp tracks a file's mtime and size so unchanged files skip re-reading and parsing.
type fileStamp struct {
	modNano int64
	size    int64
	exists  bool
}

func statFile(path string) fileStamp {
	if path == "" {
		return fileStamp{}
	}
	info, err := os.Stat(path)
	if err != nil {
		return fileStamp{}
	}
	return stampFromInfo(info)
}

func stampFromInfo(info fs.FileInfo) fileStamp {
	return fileStamp{
		modNano: info.ModTime().UnixNano(),
		size:    info.Size(),
		exists:  true,
	}
}

// sqliteFileStamp tracks both the main database file and its WAL sidecar so any committed
// or WAL-buffered write invalidates the cached snapshot while unchanged reads skip SQLite.
type sqliteFileStamp struct {
	db  fileStamp
	wal fileStamp
}

func statSQLite(path string) sqliteFileStamp {
	if path == "" {
		return sqliteFileStamp{}
	}
	return sqliteFileStamp{
		db:  statFile(path),
		wal: statFile(path + "-wal"),
	}
}

// procSnapshot captures the OS process table lazily at most once per scan and shares it
// across all agent scanners.
type procSnapshot struct {
	loaded bool
	procs  []procInfo
	starts map[int]int64
}

func (p *procSnapshot) all() []procInfo {
	if !p.loaded {
		p.procs = listProcesses()
		p.loaded = true
	}
	return p.procs
}

func (p *procSnapshot) startsByPID() map[int]int64 {
	if p.starts == nil {
		procs := p.all()
		p.starts = make(map[int]int64, len(procs))
		for _, proc := range procs {
			p.starts[proc.pid] = proc.startTime
		}
	}
	return p.starts
}

func (p *procSnapshot) hasProcess(name string) bool {
	for _, proc := range p.all() {
		if strings.EqualFold(proc.name, name) {
			return true
		}
	}
	return false
}

func (p *procSnapshot) hasAntigravity() bool {
	for _, proc := range p.all() {
		if proc.name == "Antigravity" || strings.HasPrefix(proc.name, "language_server") {
			return true
		}
	}
	return false
}
