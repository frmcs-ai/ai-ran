// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package pm

import (
	"context"
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// FileWriter writes 3GPP TS 28.532 §9 PM measurement files. One file
// is emitted per granularity-period boundary tagged with the start +
// end times of the reporting period. The output format is a thin
// XML wrapper compatible with the OAM file-reporting MnS.
//
//	<measCollecFile>
//	  <fileHeader vendorName="MMT" dnPrefix="…"/>
//	  <measData>
//	    <measInfo measInfoId="configured-measurement-identity">
//	      <granPeriod duration="PT1S" endTime="…"/>
//	      <measType p="1">DRB.UEThpDl</measType>
//	      <measValue measObjLdn="configured-managed-object-dn">
//	        <r p="1">123</r>
//	      </measValue>
//	    </measInfo>
//	  </measData>
//	  <fileFooter endTime="…"/>
//	</measCollecFile>
//
// A WriterPool subscribes to a Collector and persists each Reading.
type FileWriter struct {
	dir      string
	prefix   string
	vendor   string
	dnPrefix string

	measInfoID    string
	measObjectLDN string

	mu     sync.Mutex
	closed bool
}

// FileWriterConfig is deployment-owned PM file and measurement identity.
// The checked-in management model defines the fields, while their identities
// belong to the managed deployment and therefore have no code defaults.
type FileWriterConfig struct {
	Dir           string
	Prefix        string
	Vendor        string
	DNPrefix      string
	MeasInfoID    string
	MeasObjectLDN string
	Mkdirs        bool
}

// NewFileWriter creates a writer. Dir must exist; missing parents are created
// when Mkdirs is true. Every file and measurement identity is mandatory.
func NewFileWriter(cfg FileWriterConfig) (*FileWriter, error) {
	if strings.TrimSpace(cfg.Dir) == "" {
		return nil, fmt.Errorf("pm: dir required")
	}
	for name, value := range map[string]string{
		"prefix": cfg.Prefix, "vendor": cfg.Vendor, "dn_prefix": cfg.DNPrefix,
		"meas_info_id": cfg.MeasInfoID, "meas_object_ldn": cfg.MeasObjectLDN,
	} {
		if strings.TrimSpace(value) == "" {
			return nil, fmt.Errorf("pm: %s required", name)
		}
	}
	if cfg.Mkdirs {
		if err := os.MkdirAll(cfg.Dir, 0o755); err != nil {
			return nil, fmt.Errorf("pm: mkdir %s: %w", cfg.Dir, err)
		}
	}
	return &FileWriter{
		dir: cfg.Dir, prefix: cfg.Prefix, vendor: cfg.Vendor, dnPrefix: cfg.DNPrefix,
		measInfoID: cfg.MeasInfoID, measObjectLDN: cfg.MeasObjectLDN,
	}, nil
}

// Write persists one Reading. Filename: <prefix>-YYYYMMDDhhmmss.xml.
func (w *FileWriter) Write(r Reading) error {
	if r.Period <= 0 {
		return fmt.Errorf("pm: reading period must be greater than zero")
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return fmt.Errorf("pm: writer closed")
	}
	name := fmt.Sprintf("%s-%s.xml", w.prefix, r.When.UTC().Format("20060102150405"))
	path := filepath.Join(w.dir, name)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return fmt.Errorf("pm: create %s: %w", path, err)
	}
	defer f.Close()
	if err := writeMeasFile(f, w.vendor, w.dnPrefix, w.measInfoID, w.measObjectLDN, r); err != nil {
		return fmt.Errorf("pm: encode %s: %w", path, err)
	}
	return nil
}

// Close stops accepting new writes.
func (w *FileWriter) Close() {
	w.mu.Lock()
	w.closed = true
	w.mu.Unlock()
}

// FollowCollector subscribes the writer to a Collector and persists
// every Reading until ctx cancels.
func (w *FileWriter) FollowCollector(ctx context.Context, col *Collector) {
	ch := col.Subscribe()
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case r, ok := <-ch:
				if !ok {
					return
				}
				if err := w.Write(r); err != nil {
					// Best-effort: a transient FS error shouldn't
					// stall PM — log via stderr and continue.
					fmt.Fprintln(os.Stderr, "pm/filewriter:", err)
				}
			}
		}
	}()
}

// ───── XML schema (TS 28.532 §9 subset) ───────────────────────────

type measCollecFile struct {
	XMLName    xml.Name   `xml:"measCollecFile"`
	FileHeader fileHeader `xml:"fileHeader"`
	MeasData   measData   `xml:"measData"`
	FileFooter fileFooter `xml:"fileFooter"`
}

type fileHeader struct {
	VendorName string `xml:"vendorName,attr"`
	DnPrefix   string `xml:"dnPrefix,attr,omitempty"`
}

type measData struct {
	MeasInfo []measInfo `xml:"measInfo"`
}

type measInfo struct {
	MeasInfoID string     `xml:"measInfoId,attr"`
	GranPeriod granPeriod `xml:"granPeriod"`
	MeasType   []measType `xml:"measType"`
	MeasValue  measValue  `xml:"measValue"`
}

type granPeriod struct {
	Duration string `xml:"duration,attr"`
	EndTime  string `xml:"endTime,attr"`
}

type measType struct {
	P    int    `xml:"p,attr"`
	Name string `xml:",chardata"`
}

type measValue struct {
	MeasObjLdn string  `xml:"measObjLdn,attr"`
	R          []measR `xml:"r"`
}

type measR struct {
	P     int    `xml:"p,attr"`
	Value uint64 `xml:",chardata"`
}

type fileFooter struct {
	EndTime string `xml:"endTime,attr"`
}

func formatGranularityPeriod(period time.Duration) string {
	return "PT" + strconv.FormatFloat(period.Seconds(), 'f', -1, 64) + "S"
}

func writeMeasFile(w interface {
	Write([]byte) (int, error)
}, vendor, dn, measInfoID, measObjectLDN string, r Reading) error {
	if _, err := w.Write([]byte(xml.Header)); err != nil {
		return err
	}
	end := r.When.UTC().Format(time.RFC3339)
	mf := measCollecFile{
		FileHeader: fileHeader{VendorName: vendor, DnPrefix: dn},
		FileFooter: fileFooter{EndTime: end},
	}

	// One configured measInfo currently groups all counters. A finer split
	// (per-UE, per-cell) lands when the source surfaces
	// scope metadata in the Reading.
	info := measInfo{
		MeasInfoID: measInfoID,
		GranPeriod: granPeriod{Duration: formatGranularityPeriod(r.Period), EndTime: end},
		MeasValue:  measValue{MeasObjLdn: measObjectLDN},
	}
	names := make([]string, 0, len(r.Counters))
	for k := range r.Counters {
		names = append(names, k)
	}
	sort.Strings(names)
	for i, name := range names {
		info.MeasType = append(info.MeasType, measType{P: i + 1, Name: name})
		info.MeasValue.R = append(info.MeasValue.R, measR{P: i + 1, Value: r.Counters[name]})
	}
	mf.MeasData.MeasInfo = []measInfo{info}

	enc := xml.NewEncoder(w)
	enc.Indent("", "  ")
	return enc.Encode(mf)
}
