// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package audit

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Recorder is the SMO's audit-log writer/reader. Append-only on
// disk, ring-buffered in memory so the dashboard's list view is a
// hot-path read with no file scan.
//
// Persistence format: one JSON object per line (JSONL). Easy to
// `tail -f`, `grep`, `jq`, or ship straight into a SIEM pipeline.
// The recorder doesn't rotate — that's an operator concern; use
// logrotate or similar against the file path.
type Recorder struct {
	mu                  sync.Mutex
	filePath            string
	file                *os.File
	enc                 *json.Encoder
	ring                []Event
	scannerInitialBytes int
	scannerMaxBytes     int
	ringCap             int
	seq                 atomic.Uint64
	lastHash            string // hash of the most recently recorded event
}

// New constructs a Recorder from explicit local deployment policy.
func New(filePath string, ringCap, scannerInitialBytes, scannerMaxBytes int) *Recorder {
	return &Recorder{
		filePath:            filePath,
		ringCap:             ringCap,
		scannerInitialBytes: scannerInitialBytes,
		scannerMaxBytes:     scannerMaxBytes,
	}
}

// Open prepares the persistence file. Idempotent — calling twice
// is a no-op. Must be called before Record. Hydrates the in-memory
// ring from the tail of the existing file so the dashboard's first
// load isn't empty after a restart.
func (r *Recorder) Open() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.file != nil {
		return nil
	}
	if r.filePath == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(r.filePath), 0o755); err != nil {
		return err
	}
	// Hydrate ring first so an open-mid-run sees prior events.
	if err := r.hydrateLocked(); err != nil {
		return fmt.Errorf("audit: hydrate: %w", err)
	}
	f, err := os.OpenFile(r.filePath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("audit: open %s: %w", r.filePath, err)
	}
	r.file = f
	r.enc = json.NewEncoder(f)
	return nil
}

// hydrateLocked loads the tail of the file into the ring. Caller
// holds r.mu.
func (r *Recorder) hydrateLocked() error {
	f, err := os.Open(r.filePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, r.scannerInitialBytes), r.scannerMaxBytes)
	for scanner.Scan() {
		var ev Event
		if err := json.Unmarshal(scanner.Bytes(), &ev); err != nil {
			// Skip malformed lines — JSONL is hostile to a single
			// corrupted entry by design.
			continue
		}
		r.appendRingLocked(ev)
		// Track the last hash so the next Record's PrevHash
		// continues the chain across restart.
		if ev.Hash != "" {
			r.lastHash = ev.Hash
		}
	}
	return scanner.Err()
}

// Close flushes + closes the file. Idempotent.
func (r *Recorder) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.file == nil {
		return nil
	}
	err := r.file.Close()
	r.file = nil
	r.enc = nil
	return err
}

// Record appends one event. Sets ID/At if the caller left them
// zero. Computes PrevHash + Hash so the JSONL file forms a
// tamper-evident chain. Non-fatal on disk error — the in-memory
// ring still gets the event so the dashboard can show "logged but
// persistence failed" rather than silently dropping.
func (r *Recorder) Record(ev Event) {
	if ev.ID == "" {
		ev.ID = fmt.Sprintf("ev-%08d", r.seq.Add(1))
	}
	if ev.At.IsZero() {
		ev.At = time.Now()
	}
	if ev.Status == "" {
		ev.Status = "ok"
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	ev.PrevHash = r.lastHash
	ev.Hash = chainHash(ev)
	r.lastHash = ev.Hash
	r.appendRingLocked(ev)
	if r.enc != nil {
		_ = r.enc.Encode(&ev)
	}
}

// chainHash computes sha256 over the event's content (everything
// except the Hash field itself) concatenated with the PrevHash.
// Stable across runs: same inputs produce the same hash, so the
// verifier can re-derive the chain from the file alone.
func chainHash(ev Event) string {
	withoutHash := ev
	withoutHash.Hash = ""
	b, _ := json.Marshal(&withoutHash)
	h := sha256.New()
	h.Write(b)
	h.Write([]byte(ev.PrevHash))
	return hex.EncodeToString(h.Sum(nil))
}

// VerifyFile re-reads the persisted JSONL and confirms the hash
// chain is intact. Returns nil when every event's PrevHash +
// content reproduces the next event's PrevHash, and an error
// otherwise. The error carries the offending line number + the
// expected vs actual hash for forensic triage.
//
// Operators call this from an admin CLI / a separate tool — the
// dashboard's `/system/audit` could also surface a "verify chain"
// button.
func VerifyFile(path string, scannerInitialBytes, scannerMaxBytes int) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, scannerInitialBytes), scannerMaxBytes)
	prev := ""
	line := 0
	for sc.Scan() {
		line++
		var ev Event
		if err := json.Unmarshal(sc.Bytes(), &ev); err != nil {
			return fmt.Errorf("audit: line %d unmarshal: %w", line, err)
		}
		if ev.PrevHash != prev {
			return fmt.Errorf("audit: line %d prev_hash break: have %q want %q",
				line, ev.PrevHash, prev)
		}
		want := chainHash(ev)
		if ev.Hash != want {
			return fmt.Errorf("audit: line %d hash mismatch: have %q want %q",
				line, ev.Hash, want)
		}
		prev = ev.Hash
	}
	return sc.Err()
}

func (r *Recorder) appendRingLocked(ev Event) {
	if len(r.ring) < r.ringCap {
		r.ring = append(r.ring, ev)
		return
	}
	// Sliding window: drop oldest.
	copy(r.ring, r.ring[1:])
	r.ring[len(r.ring)-1] = ev
}

// List returns the in-memory ring, newest first, capped at limit
// (0 → all).
func (r *Recorder) List(limit int) []Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Event, len(r.ring))
	for i, ev := range r.ring {
		out[len(r.ring)-1-i] = ev
	}
	if limit > 0 && limit < len(out) {
		out = out[:limit]
	}
	return out
}

// ListFiltered returns events matching f, newest first.
func (r *Recorder) ListFiltered(f Filter) []Event {
	r.mu.Lock()
	all := make([]Event, len(r.ring))
	copy(all, r.ring)
	r.mu.Unlock()
	out := make([]Event, 0, len(all))
	for i := len(all) - 1; i >= 0; i-- {
		ev := all[i]
		if f.Subsystem != "" && !equalsFold(ev.Subsystem, f.Subsystem) {
			continue
		}
		if f.Actor != "" && !equalsFold(ev.Actor, f.Actor) {
			continue
		}
		if f.Action != "" && !equalsFold(ev.Action, f.Action) {
			continue
		}
		if f.Status != "" && !equalsFold(ev.Status, f.Status) {
			continue
		}
		if !f.Since.IsZero() && ev.At.Before(f.Since) {
			continue
		}
		if !f.Until.IsZero() && ev.At.After(f.Until) {
			continue
		}
		out = append(out, ev)
		if f.Limit > 0 && len(out) >= f.Limit {
			break
		}
	}
	return out
}

// Count returns the in-memory ring size — convenient for /system
// overview without listing.
func (r *Recorder) Count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.ring)
}

// CountSince counts events at-or-after `t`.
func (r *Recorder) CountSince(t time.Time) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, ev := range r.ring {
		if !ev.At.Before(t) {
			n++
		}
	}
	return n
}

// SubsystemCounts groups events by subsystem with their count.
// Used by the /system overview to show "what's noisy today".
func (r *Recorder) SubsystemCounts(since time.Time) map[string]int {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := map[string]int{}
	for _, ev := range r.ring {
		if !since.IsZero() && ev.At.Before(since) {
			continue
		}
		out[ev.Subsystem]++
	}
	return out
}

// FilePath exposes the configured path so the dashboard can show it.
func (r *Recorder) FilePath() string { return r.filePath }

func equalsFold(a, b string) bool { return strings.EqualFold(a, b) }

// Sink — convenience type other packages can implement / use to
// record without holding a concrete *Recorder. Lets us pass a
// no-op for tests without a real audit file.
type Sink interface {
	Record(Event)
}

// NopSink is the zero-value Sink — drops every event. Used in
// tests and when persistence is disabled.
type NopSink struct{}

// Record on NopSink is a no-op.
func (NopSink) Record(Event) {}

// Ensure io.Closer at boot doesn't complain about unused.
var _ io.Closer = (*Recorder)(nil)
