// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// RFC 6241 §7.2 nc:operation parsing + dispatch for the Near-RT RIC
// NETCONF dispatcher. The Near-RT RIC NRM doesn't carry NRCell* IOCs
// (cells are seen via E2 indications), so the per-target handler set
// here is intentionally minimal — extend when more deletable IOCs
// land in the codecs bundle.

package netconf

import (
	"encoding/xml"
	"errors"
	"fmt"
	"strings"
)

type deleteOp struct {
	Path   []pathStep
	Target string
	Keys   map[string]string
}

type pathStep struct {
	Tag string
	ID  string
}

func parseNCDeletes(body []byte) ([]deleteOp, error) {
	dec := xml.NewDecoder(strings.NewReader(string(body)))
	var stack []pathStep
	var out []deleteOp
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			if _, end := tok.(xml.EndElement); end && len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
			continue
		}
		op := operationAttr(se)
		if op != "delete" && op != "remove" {
			stack = append(stack, pathStep{Tag: se.Name.Local})
			continue
		}
		keys, err := readLeafKeys(dec, se.Name.Local)
		if err != nil {
			return nil, fmt.Errorf("parse delete: %w", err)
		}
		out = append(out, deleteOp{Path: append([]pathStep(nil), stack...), Target: se.Name.Local, Keys: keys})
	}
	return out, nil
}

func operationAttr(se xml.StartElement) string {
	for _, a := range se.Attr {
		if a.Name.Local == "operation" {
			return strings.ToLower(a.Value)
		}
	}
	return ""
}

func readLeafKeys(dec *xml.Decoder, name string) (map[string]string, error) {
	out := map[string]string{}
	depth := 1
	var cur string
	var charBuf strings.Builder
	for depth > 0 {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			cur = t.Name.Local
			charBuf.Reset()
		case xml.EndElement:
			depth--
			if cur != "" {
				v := strings.TrimSpace(charBuf.String())
				if v != "" {
					out[cur] = v
				}
				cur = ""
				charBuf.Reset()
			}
		case xml.CharData:
			charBuf.Write(t)
		}
	}
	return out, nil
}

func resolvePathIDs(body []byte, deletes []deleteOp) []deleteOp {
	type pos struct {
		tag string
		id  string
	}
	dec := xml.NewDecoder(strings.NewReader(string(body)))
	var stack []pos
	resolved := make([]deleteOp, 0, len(deletes))
	idx := 0
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		if se, ok := tok.(xml.StartElement); ok {
			tag := se.Name.Local
			if tag == "id" {
				inner, err := dec.Token()
				if err == nil {
					if cd, ok := inner.(xml.CharData); ok && len(stack) > 0 {
						stack[len(stack)-1].id = strings.TrimSpace(string(cd))
					}
				}
				for {
					t, err := dec.Token()
					if err != nil {
						break
					}
					if _, end := t.(xml.EndElement); end {
						break
					}
				}
				continue
			}
			if op := operationAttr(se); op == "delete" || op == "remove" {
				if idx < len(deletes) {
					out := deletes[idx]
					out.Path = make([]pathStep, len(stack))
					for i, p := range stack {
						out.Path[i] = pathStep{Tag: p.tag, ID: p.id}
					}
					resolved = append(resolved, out)
					idx++
				}
				dec.Skip()
				continue
			}
			stack = append(stack, pos{tag: tag})
		}
		if _, end := tok.(xml.EndElement); end {
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		}
	}
	return resolved
}

// applyDelete fails closed because the checked-in Near-RT RIC schema exposes
// no datastore-owned list entry that this implementation can delete without
// also deleting runtime E2 association state. A successful nc:operation delete
// is never reported until a schema-keyed owner is implemented.
func (d *Datastore) applyDelete(op deleteOp) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.candidate == nil {
		return 0, errors.New("netconf: candidate is nil")
	}
	return 0, fmt.Errorf("netconf: delete of %s not supported on ric", op.Target)
}
