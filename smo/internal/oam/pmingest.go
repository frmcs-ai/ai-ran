// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package oam

import (
	"compress/gzip"
	"encoding/xml"
	"io"
	"os"
	"strconv"
	"strings"
)

// PMSample is the local adapter's flattened name/value representation.
// It is not the TS 28.532 performance-data-file schema.
type PMSample struct {
	Name  string
	Value int64
}

// IngestPMFile reads the local attribute-shaped <measValue> XML contract
// (optionally gzip-compressed) and returns flattened rows. Checked-in
// TS 28.532 clause 11.3.2.1.2 instead defines ordered measTypes/measResults;
// callers must not present this adapter as a standard PM-file parser.
func IngestPMFile(path string) ([]PMSample, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var r io.Reader = f
	if strings.HasSuffix(path, ".gz") {
		gz, err := gzip.NewReader(f)
		if err != nil {
			return nil, err
		}
		defer gz.Close()
		r = gz
	}
	type measValue struct {
		Name  string `xml:"measName,attr"`
		Value string `xml:"measValue,attr"`
	}
	type doc struct {
		Values []measValue `xml:"measValue"`
	}
	var d doc
	dec := xml.NewDecoder(r)
	if err := dec.Decode(&d); err != nil {
		return nil, err
	}
	out := make([]PMSample, 0, len(d.Values))
	for _, v := range d.Values {
		val, err := strconv.ParseInt(v.Value, 10, 64)
		if err != nil {
			continue
		}
		out = append(out, PMSample{Name: v.Name, Value: val})
	}
	return out, nil
}
