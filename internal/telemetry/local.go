package telemetry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nlink-jp/nagent/internal/bounded"
	"go.opentelemetry.io/otel/attribute"
	sdklog "go.opentelemetry.io/otel/sdk/log"
)

// The local log (design §6.2): the same events every destination gets,
// one JSON line each, in a file per day under the state root. Writing
// never waits on the session: a line goes to one writer goroutine
// through a channel, and a full channel, a full day or a failed write
// drops the line and counts it.

// LocalConfig is [telemetry.local].
type LocalConfig struct {
	Enabled      bool
	Dir          string // <state>/telemetry
	MaxFileBytes int64
	RetainDays   int
}

// localQueue is how many lines may wait for the writer.
const localQueue = 1024

// dayFile is the name a day's file has, and the only name the retention
// sweep removes.
var dayFile = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2})\.jsonl$`)

type localLine struct {
	day  string
	data []byte
	// sync, when set, is closed once every line before it is written:
	// the flush.
	sync chan struct{}
}

type localLog struct {
	dir     string
	max     int64
	ch      chan localLine
	done    chan struct{}
	dropped atomic.Int64
	// reported is the dropped count the last telemetry.dropped carried,
	// so each session's event says what that session lost.
	reported  atomic.Int64
	closeOnce sync.Once
	mu        sync.RWMutex // guards closed against a send on a closed channel
	closed    bool
	// The writer goroutine's own.
	day  string
	f    *os.File
	size int64
}

// openLocal makes the directory owner-only, removes the files older than
// the retention, and starts the writer.
func openLocal(cfg LocalConfig, now time.Time) (*localLog, error) {
	if err := os.MkdirAll(cfg.Dir, 0o700); err != nil {
		return nil, fmt.Errorf("local telemetry: %w", err)
	}
	if err := os.Chmod(cfg.Dir, 0o700); err != nil {
		return nil, fmt.Errorf("local telemetry: %w", err)
	}
	prune(cfg.Dir, cfg.RetainDays, now)
	l := &localLog{dir: cfg.Dir, max: cfg.MaxFileBytes, ch: make(chan localLine, localQueue), done: make(chan struct{})}
	go l.run()
	return l, nil
}

// prune removes the day files older than retainDays days, today counted
// as the first; anything not named like a day file is left alone.
func prune(dir string, retainDays int, now time.Time) {
	entries, err := dayEntries(dir)
	if err != nil {
		return
	}
	y, m, d := now.Date()
	cutoff := time.Date(y, m, d, 0, 0, 0, 0, now.Location()).AddDate(0, 0, -(retainDays - 1))
	for _, e := range entries {
		sub := dayFile.FindStringSubmatch(e.Name())
		if sub == nil || !e.Type().IsRegular() {
			continue
		}
		day, err := time.ParseInLocation("2006-01-02", sub[1], now.Location())
		if err != nil || !day.Before(cutoff) {
			continue
		}
		_ = os.Remove(filepath.Join(dir, e.Name()))
	}
}

func (l *localLog) run() {
	defer close(l.done)
	for line := range l.ch {
		if line.sync != nil {
			close(line.sync)
			continue
		}
		if err := l.write(line); err != nil {
			l.dropped.Add(1)
		}
	}
	if l.f != nil {
		_ = l.f.Close()
	}
}

var errDayFull = errors.New("the day's file is full")

func (l *localLog) write(line localLine) error {
	if line.day != l.day || l.f == nil {
		if l.f != nil {
			_ = l.f.Close()
			l.f = nil
		}
		f, err := os.OpenFile(filepath.Join(l.dir, line.day+".jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		// A file made by hand, or before, with a wider mode is narrowed:
		// the lines hold command lines.
		if err := f.Chmod(0o600); err != nil {
			_ = f.Close()
			return err
		}
		info, err := f.Stat()
		if err != nil {
			_ = f.Close()
			return err
		}
		l.f, l.day, l.size = f, line.day, info.Size()
	}
	// The file's size, not this process's count: two sessions open on
	// the same day append to the same file, and the cap is the day's
	// (pre-release review).
	if info, err := l.f.Stat(); err == nil {
		l.size = info.Size()
	}
	if l.size+int64(len(line.data)) > l.max {
		return errDayFull
	}
	n, err := l.f.Write(line.data)
	l.size += int64(n)
	return err
}

// put hands a line to the writer without waiting.
func (l *localLog) put(line localLine) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	if l.closed {
		l.dropped.Add(1)
		return
	}
	select {
	case l.ch <- line:
	default:
		l.dropped.Add(1)
	}
}

// flush waits until every line put before it is written, or ctx ends.
func (l *localLog) flush(ctx context.Context) error {
	l.mu.RLock()
	if l.closed {
		l.mu.RUnlock()
		return nil
	}
	sync := make(chan struct{})
	select {
	case l.ch <- localLine{sync: sync}:
	case <-ctx.Done():
		l.mu.RUnlock()
		return ctx.Err()
	}
	l.mu.RUnlock()
	select {
	case <-sync:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// close drains the queue and stops the writer, waiting at most until ctx
// ends.
func (l *localLog) close(ctx context.Context) {
	l.closeOnce.Do(func() {
		l.mu.Lock()
		l.closed = true
		close(l.ch)
		l.mu.Unlock()
	})
	select {
	case <-l.done:
	case <-ctx.Done():
	}
}

// sinceReported is the count dropped since the last call.
func (l *localLog) sinceReported() int64 {
	now := l.dropped.Load()
	return now - l.reported.Swap(now)
}

// localProcessor turns records into lines for one session id: a /clear
// builds a new one on the same log.
type localProcessor struct {
	log       *localLog
	sessionID string
	resource  map[string]string
}

func (p *localProcessor) Enabled(context.Context, sdklog.EnabledParameters) bool { return true }

// localRecord is one line: what an OTLP log record carries, as JSON.
type localRecord struct {
	Time       string            `json:"time"`
	Event      string            `json:"event"`
	SessionID  string            `json:"session_id"`
	Attributes map[string]any    `json:"attributes"`
	Resource   map[string]string `json:"resource"`
}

func (p *localProcessor) OnEmit(_ context.Context, rec *sdklog.Record) error {
	attrs := map[string]any{}
	rec.WalkAttributes(func(kv attribute.KeyValue) bool {
		attrs[string(kv.Key)] = kv.Value.AsInterface()
		return true
	})
	ts := rec.Timestamp()
	data, err := json.Marshal(localRecord{
		Time: ts.Format(time.RFC3339Nano), Event: rec.EventName(), SessionID: p.sessionID,
		Attributes: attrs, Resource: p.resource,
	})
	if err != nil {
		p.log.dropped.Add(1)
		return nil
	}
	p.log.put(localLine{day: ts.Local().Format("2006-01-02"), data: append(data, '\n')})
	return nil
}

// Shutdown leaves the log open: the provider it belongs to is replaced
// on /clear, and the log outlives it. Sink.Shutdown closes the log.
func (p *localProcessor) Shutdown(ctx context.Context) error { return p.log.flush(ctx) }

func (p *localProcessor) ForceFlush(ctx context.Context) error { return p.log.flush(ctx) }

// dirEntriesCap bounds the directory listing: a day a file, so years of
// them fit, and a directory holding more is not the log's.
const dirEntriesCap = 100000

// dayEntries lists dir, bounded.
func dayEntries(dir string) ([]os.DirEntry, error) {
	d, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = d.Close() }()
	entries, _, err := bounded.ReadDir(d, dirEntriesCap)
	return entries, err
}

// localFiles lists the day files in dir, oldest first (test support).
func localFiles(dir string) []string {
	entries, err := dayEntries(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	var out []string
	for _, e := range entries {
		if dayFile.MatchString(e.Name()) {
			out = append(out, e.Name())
		}
	}
	sort.Strings(out)
	return out
}
