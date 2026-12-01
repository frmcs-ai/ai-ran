// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Package gnb — gNB element-management state and operations.
//
// First slice: status aggregation (CPU temperature, clock sync, cell
// stats, UE stats) ported from ems-gnb's Flask blueprint
// `models/gnb_status.py`. The Python original ran on the gNB host and
// pulled data from local files + subprocess output; this port keeps
// the same data-source abstraction (StatusSource interface) so the
// implementation can later swap to a network-side gNB → core API
// without disturbing the routes/templates.
//
// Other Phase B routes (config, handover, upgrade, EEPROM) land in
// sibling files under this package as the port progresses.
package gnb

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ── Public types ────────────────────────────────────────────────────────

// Status is the aggregated snapshot rendered on the /gnb_status page
// and served at /api/gnb-status. Field names match the Flask payload
// 1:1 so the existing template + JS can hit the new endpoint
// unchanged.
type Status struct {
	ClockSynchronized string     `json:"clock_synchronized"` // "YES"|"NO"|"N/A"
	TimeSource        string     `json:"time_source"`        // "GPS"|"PTP"|"None"|"N/A"
	CPUTemperature    int        `json:"cpu_temperature"`    // °C, 0 = unknown
	ActiveMobiles     int        `json:"active_mobiles"`
	CurrentThroughput Throughput `json:"current_throughput"`
}

// Throughput is the DL/UL pair in Mbps (matching ems-gnb shape).
type Throughput struct {
	DL float64 `json:"DL"`
	UL float64 `json:"UL"`
}

// StatusSource abstracts the host-local commands and files the Flask
// port reads. Tests inject a stub; production wires fileSource (see
// below) which preserves ems-gnb's defaults.
type StatusSource interface {
	CPUTemperatureC() (int, error)
	ClockSync() (sync, source string, err error)
	CellStatsRaw() ([]byte, error)
	UEStatsRaw() ([]byte, error)
}

// ── Aggregator with TTL cache ───────────────────────────────────────────

// Manager owns a singleton Status snapshot updated on demand with a
// short TTL (matches the Flask 3 s cache). Concurrent callers reuse
// the cached value; the first caller after expiry refreshes.
type Manager struct {
	src       StatusSource
	ttl       time.Duration
	mu        sync.Mutex
	cached    Status
	cachedAt  time.Time
	hasCached bool
}

// New builds a Manager around dependencies supplied by its caller. It does
// not create a process-global instance or discover configuration.
func New(src StatusSource, ttl time.Duration) *Manager {
	return &Manager{src: src, ttl: ttl}
}

// Get returns the most recent Status, refreshing if the cache is
// stale. Always returns a usable struct; on per-source errors the
// affected fields fall back to zero/"N/A" (matching the Flask error
// behaviour).
func (m *Manager) Get() Status {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.hasCached && time.Since(m.cachedAt) < m.ttl {
		return m.cached
	}
	st := Status{
		ClockSynchronized: "N/A",
		TimeSource:        "N/A",
	}
	if t, err := m.src.CPUTemperatureC(); err == nil {
		st.CPUTemperature = t
	}
	if cs, ts, err := m.src.ClockSync(); err == nil {
		st.ClockSynchronized = cs
		st.TimeSource = ts
	}
	if raw, err := m.src.CellStatsRaw(); err == nil {
		ues, dl, ul := parseCellStats(raw)
		st.ActiveMobiles = ues
		st.CurrentThroughput = Throughput{DL: round2(dl), UL: round2(ul)}
	}

	m.cached = st
	m.cachedAt = time.Now()
	m.hasCached = true
	return st
}

// CellStatsRaw returns the unparsed cell-stats text (served at
// /get-cell-status as text/plain). Bypasses the cache.
func (m *Manager) CellStatsRaw() ([]byte, error) { return m.src.CellStatsRaw() }

// UEStatsRaw returns the unparsed UE-stats text (served at
// /get-ue-status). Bypasses the cache.
func (m *Manager) UEStatsRaw() ([]byte, error) { return m.src.UEStatsRaw() }

// ── File-based source — production default ─────────────────────────────

// SourcePaths configures the host-local lookups performed by fileSource.
// Every value is supplied by local deployment configuration.
type SourcePaths struct {
	PVTMonScript   string // "/etc/pvt_mon_b0.sh"
	PTPConfigBin   string // "ptp2config"
	CellStatsFile  string // "/logdump/gnb_du_cell_stats.txt"
	UEStatsFile    string // "/logdump/gnb_du_ue_stats.txt"
	CommandTimeout time.Duration
}

type fileSource struct{ p SourcePaths }

// NewFileSource returns an explicitly configured host-local status source.
func NewFileSource(p SourcePaths) (StatusSource, error) {
	if strings.TrimSpace(p.PVTMonScript) == "" || strings.TrimSpace(p.PTPConfigBin) == "" ||
		strings.TrimSpace(p.CellStatsFile) == "" || strings.TrimSpace(p.UEStatsFile) == "" ||
		p.CommandTimeout <= 0 {
		return nil, errors.New("all gNB status paths, command, and timeout are required")
	}
	return &fileSource{p: p}, nil
}

var (
	reCCTemp     = regexp.MustCompile(`cc_temp is (\d+)`)
	reCPUSSTemp  = regexp.MustCompile(`cpuss_temp:\s*(\d+)`)
	reClockSync  = regexp.MustCompile(`Clock synchronized:\s+(YES|NO)`)
	reTimeSource = regexp.MustCompile(`Time source:\s+(GPS|PTP)`)
)

func (s *fileSource) CPUTemperatureC() (int, error) {
	out, err := runWithTimeout(s.p.CommandTimeout, "sh", s.p.PVTMonScript)
	if err != nil {
		return 0, err
	}
	if m := reCCTemp.FindStringSubmatch(out); m != nil {
		return strconv.Atoi(m[1])
	}
	if m := reCPUSSTemp.FindStringSubmatch(out); m != nil {
		return strconv.Atoi(m[1])
	}
	return 0, errors.New("cpu temperature not found in pvt_mon output")
}

func (s *fileSource) ClockSync() (string, string, error) {
	out, err := runWithTimeout(s.p.CommandTimeout, s.p.PTPConfigBin, "t", "i")
	if err != nil {
		return "", "", err
	}
	cs := "NO"
	src := "None"
	if m := reClockSync.FindStringSubmatch(out); m != nil {
		cs = m[1]
	}
	if m := reTimeSource.FindStringSubmatch(out); m != nil {
		src = m[1]
	}
	return cs, src, nil
}

func (s *fileSource) CellStatsRaw() ([]byte, error) {
	return os.ReadFile(s.p.CellStatsFile)
}

func (s *fileSource) UEStatsRaw() ([]byte, error) {
	return os.ReadFile(s.p.UEStatsFile)
}

func runWithTimeout(d time.Duration, name string, args ...string) (string, error) {
	if d <= 0 {
		return "", errors.New("command timeout must be positive")
	}
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// ── Cell-stats parser (shape-compatible with Flask's parse_cell_stats) ─

// parseCellStats walks the cell-stats text and returns (active UEs,
// DL Mbps, UL Mbps). Mirrors ems-gnb/models/gnb_status.py exactly:
// the file is the gNB DU's per-cell snapshot with 14 columns; the
// last data line wins (the snapshot is a running tally, not a
// sequence of incremental rows).
//
// Column layout (1-indexed, from the running gNB):
//
//	1  cell-id
//	...
//	7  DL throughput (Mbps)   → cols[6]
//	8  UL throughput (Mbps)   → cols[7]
//	...
//	11 active mobiles         → cols[10]
const (
	cellStatsCols   = 14
	cellStatsColDL  = 6
	cellStatsColUL  = 7
	cellStatsColUEs = 10
)

func parseCellStats(raw []byte) (int, float64, float64) {
	scanner := bufio.NewScanner(strings.NewReader(string(raw)))
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	var ues int
	var dl, ul float64
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "-") {
			continue
		}
		cols := splitOnDoubleSpace(line)
		if len(cols) != cellStatsCols {
			continue
		}
		if _, err := strconv.Atoi(cols[0]); err != nil {
			continue
		}
		if n, err := strconv.Atoi(cols[cellStatsColUEs]); err == nil {
			ues = n
		}
		if d, err := strconv.ParseFloat(cols[cellStatsColDL], 64); err == nil {
			dl = d
		}
		if u, err := strconv.ParseFloat(cols[cellStatsColUL], 64); err == nil {
			ul = u
		}
	}
	return ues, dl, ul
}

// splitOnDoubleSpace mirrors the Python `re.split(r'\s{2,}', s.strip())` —
// columns are separated by runs of 2+ whitespace; single spaces stay
// inside a column (e.g. compound field names). Leading and trailing
// whitespace on each token is stripped.
func splitOnDoubleSpace(s string) []string {
	parts := []string{}
	var cur strings.Builder
	spaceRun := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == ' ' || c == '\t' {
			spaceRun++
			continue
		}
		if spaceRun >= 2 && cur.Len() > 0 {
			parts = append(parts, strings.TrimSpace(cur.String()))
			cur.Reset()
		} else if spaceRun == 1 && cur.Len() > 0 {
			cur.WriteByte(' ')
		}
		spaceRun = 0
		cur.WriteByte(c)
	}
	if cur.Len() > 0 {
		parts = append(parts, strings.TrimSpace(cur.String()))
	}
	return parts
}

func round2(v float64) float64 {
	return float64(int(v*100+0.5)) / 100
}

// ParsedTable is one logical block in the structured cell/UE stats
// view (rendered by the /api/cell-status-parsed and
// /api/ue-status-parsed endpoints).
type ParsedTable struct {
	Title   string              `json:"title"`
	Headers []string            `json:"headers"`
	Rows    []map[string]string `json:"rows"`
}

// ParseStatsTables converts the raw stats text into structured tables
// for the JS-side renderer. Matches the Flask _parse_all_tables.
func ParseStatsTables(raw []byte) []ParsedTable {
	out := []ParsedTable{}
	rd := bufio.NewReader(strings.NewReader(string(raw)))
	var (
		title   string
		headers []string
		rows    []map[string]string
	)
	flush := func() {
		if title != "" || len(headers) > 0 {
			out = append(out, ParsedTable{Title: title, Headers: headers, Rows: rows})
		}
		title, headers, rows = "", nil, nil
	}
	for {
		line, err := rd.ReadString('\n')
		stripped := strings.TrimSpace(line)
		switch {
		case stripped == "":
			// blank line — keep going.
		case strings.HasPrefix(stripped, "==") || strings.HasPrefix(stripped, "**"):
			flush()
			title = strings.Trim(stripped, "=*: ")
		case strings.Contains(stripped, "----"):
			// separator below header — ignore.
		case headers == nil:
			cols := splitOnDoubleSpace(stripped)
			if len(cols) >= 2 {
				headers = cols
			}
		default:
			cols := splitOnDoubleSpace(stripped)
			row := map[string]string{}
			for i, h := range headers {
				if i < len(cols) {
					row[h] = cols[i]
				} else {
					row[h] = ""
				}
			}
			rows = append(rows, row)
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			break
		}
	}
	flush()
	return out
}

// guard against unused imports in odd build modes
var _ = fmt.Sprintf
