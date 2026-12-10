package vm

import (
	"io"
	"os"
	"sync"
	"time"
)

// logLimit caps each sandbox log (console, supervisor, and Android). Rotation
// keeps one previous file, NAME.log.1, so a log uses at most twice this.
const logLimit = 16 << 20

// cappedLog appends to a log file. A write that would grow it past logLimit
// first copies the file to NAME.log.1 and truncates it. Truncating in place
// works while other processes hold the file open on every host, and lets
// `logs --follow` notice the shorter file and continue from its start.
type cappedLog struct {
	mu   sync.Mutex
	file *os.File
}

func openCappedLog(path string) (*cappedLog, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|os.O_APPEND, 0600)
	if err != nil {
		return nil, err
	}
	return &cappedLog{file: f}, nil
}

func (l *cappedLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	// Stat on every write so appends from other processes count toward the cap.
	if info, err := l.file.Stat(); err == nil && info.Size()+int64(len(p)) > logLimit {
		if err := l.rotate(info.Size()); err != nil {
			return 0, err
		}
	}
	return l.file.Write(p)
}

func (l *cappedLog) rotate(size int64) error {
	if old, err := os.OpenFile(l.file.Name()+".1", os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600); err == nil {
		// Logs from earlier releases can exceed the cap; keep only their tail.
		start := max(size-logLimit, 0)
		_, _ = io.Copy(old, io.NewSectionReader(l.file, start, size-start))
		old.Close()
	}
	// Truncate even when the copy failed: the cap matters more than older lines.
	// Use the path because an append-only handle cannot truncate on Windows.
	return os.Truncate(l.file.Name(), 0)
}

func (l *cappedLog) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.file.Close()
}

// redirectStderr sends this process's stderr, and the stderr of children
// started with it, to a capped log at path until the returned function runs.
func redirectStderr(path string) (func(), error) {
	log, err := openCappedLog(path)
	if err != nil {
		return nil, err
	}
	r, w, err := os.Pipe()
	if err != nil {
		log.Close()
		return nil, err
	}
	original := os.Stderr
	os.Stderr = w
	copied := make(chan struct{})
	go func() {
		_, _ = io.Copy(log, r)
		close(copied)
	}()
	return func() {
		os.Stderr = original
		w.Close()
		// A leftover child can hold the pipe open; do not wait for it.
		select {
		case <-copied:
		case <-time.After(time.Second):
		}
		log.Close()
	}, nil
}
