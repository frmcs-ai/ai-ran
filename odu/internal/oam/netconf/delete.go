// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// RFC 6241 §7.2 nc:operation parsing + dispatch for the ODU
// NETCONF dispatcher. The default-operation handling in dispatch.go
// covers the envelope-wide "merge" vs "replace" choice; this file
// adds per-subtree operation attributes — specifically the "delete"
// and "remove" ops needed to drop list entries (e.g. pLMNInfoList).
//
// Approach: scan the XML body for elements carrying nc:operation,
// capture their ancestor path (tag + child id) and the local key
// fields (for keyed lists like pLMNInfoList with composite
// {mcc,mnc,sst,sd} keys). The dispatcher then routes each delete to
// a typed handler on the Datastore that finds and removes the
// matching entry via the ygot ordered-map API.

package netconf

import (
	"encoding/xml"
	"errors"
	"fmt"
	"strconv"
	"strings"

	o1nrm "github.com/mmt/mmt-studio-gnb/codecs/gen/o1/o1-data-models"
)

// deleteOp captures one element flagged nc:operation="delete" or
// "remove" together with enough context to find the corresponding
// node in the ygot Device tree.
type deleteOp struct {
	// Path is the ancestor chain from <ManagedElement> down to (but
	// not including) the deleted element. Each step carries the
	// element's local tag (e.g. "GNBDUFunction") and the <id> child
	// value when present.
	Path []pathStep
	// Target is the deleted element's local tag.
	Target string
	// Keys are the deleted element's leaf children, keyed by tag.
	// For pLMNInfoList: {"mcc":"404","mnc":"10","sst":"1","sd":"FF:FF:FF"}.
	// For an id-keyed list entry: {"id":"NRCellDU-1"}.
	Keys map[string]string
}

type pathStep struct {
	Tag string
	ID  string
}

// parseNCDeletes walks the XML body and returns one deleteOp per
// element flagged nc:operation="delete" or "remove" (the two
// equivalent ways RFC 6241 §7.2 expresses entry deletion).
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
			// push and continue. We resolve id after children are seen.
			stack = append(stack, pathStep{Tag: se.Name.Local})
			continue
		}
		// Found a deletion target. Read its body to collect the key
		// fields, then synthesise a deleteOp.
		keys, err := readLeafKeys(dec, se.Name.Local)
		if err != nil {
			return nil, fmt.Errorf("parse delete: %w", err)
		}
		op2 := deleteOp{
			Path:   append([]pathStep(nil), stack...),
			Target: se.Name.Local,
			Keys:   keys,
		}
		out = append(out, op2)
		// The decoder already consumed the end element via readLeafKeys.
	}
	return out, nil
}

// operationAttr returns the value of the nc:operation attribute
// (any namespace) on a StartElement, or "" when absent.
func operationAttr(se xml.StartElement) string {
	for _, a := range se.Attr {
		if a.Name.Local == "operation" {
			return strings.ToLower(a.Value)
		}
	}
	return ""
}

// readLeafKeys consumes XML tokens until the matching EndElement
// for `name`, collecting direct leaf children into the keys map.
// Nested elements are skipped — we only care about scalar key
// fields at this level.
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

// updatePathIDs walks a freshly-pushed pathStep's siblings to fill
// in the <id> child value. Called by the resolver before applying
// the delete. We re-decode the body for this — cheaper than a full
// path-aware first pass.
func resolvePathIDs(body []byte, deletes []deleteOp) []deleteOp {
	// Reparse the XML with id resolution in a single walk. Tracks the
	// most recent <id> seen at each depth in the stack so that when a
	// deleteOp's ancestor list refers to a tag, the matching ID is
	// substituted.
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
				// Read text; assign to last stack entry.
				inner, err := dec.Token()
				if err == nil {
					if cd, ok := inner.(xml.CharData); ok && len(stack) > 0 {
						stack[len(stack)-1].id = strings.TrimSpace(string(cd))
					}
				}
				// Consume end element if present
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
			op := operationAttr(se)
			if op == "delete" || op == "remove" {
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

// applyDelete locates the deleteOp's target in the candidate Device
// tree and removes it. Returns the count of entries removed and an
// error if the path can't be navigated.
func (d *Datastore) applyDelete(op deleteOp) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.candidate == nil {
		return 0, errors.New("netconf: candidate is nil")
	}
	// Navigate the path: ManagedElement[id] -> ... -> parent of the
	// list we're deleting from.
	meID, gnbType, gnbID, cellType, cellID := unpackPath(op.Path)
	me := d.candidate.ManagedElement[meID]
	if me == nil {
		return 0, fmt.Errorf("netconf: ManagedElement[%s] not found", meID)
	}
	switch op.Target {
	case "pLMNInfoList":
		return deletePLMNInfoList(me, gnbType, gnbID, cellType, cellID, op.Keys)
	case "NRCellDU":
		// Delete a whole cell. Keys: {id: <cellname>}.
		du := lookupDU(me, gnbID)
		if du == nil {
			return 0, fmt.Errorf("netconf: GNBDUFunction[%s] not found", gnbID)
		}
		name := op.Keys["id"]
		if name == "" {
			return 0, errors.New("netconf: NRCellDU delete requires <id>")
		}
		if _, ok := du.NRCellDU[name]; !ok {
			return 0, fmt.Errorf("netconf: NRCellDU[%s] not found", name)
		}
		delete(du.NRCellDU, name)
		return 1, nil
	}
	return 0, fmt.Errorf("netconf: delete of %s not supported yet", op.Target)
}

// unpackPath turns the ancestor chain into the (meID, gnbFuncType,
// gnbFuncID, cellType, cellID) tuple the deleter helpers expect.
// Missing levels return "".
func unpackPath(p []pathStep) (meID, gnbType, gnbID, cellType, cellID string) {
	for _, s := range p {
		switch s.Tag {
		case "ManagedElement":
			meID = s.ID
		case "GNBDUFunction", "GNBCUCPFunction", "GNBCUUPFunction":
			gnbType = s.Tag
			gnbID = s.ID
		case "NRCellDU", "NRCellCU":
			cellType = s.Tag
			cellID = s.ID
		}
	}
	return
}

func lookupDU(me *o1nrm.X3GppCommonManagedElement_ManagedElement, id string) *o1nrm.X3GppCommonManagedElement_ManagedElement_GNBDUFunction {
	return me.GNBDUFunction[id]
}

// deletePLMNInfoList removes the {mcc,mnc,sst,sd} entry from the
// ordered map on the matching cell. Works only for GNBDUFunction +
// NRCellDU for now (the OCU side uses a different list shape).
func deletePLMNInfoList(
	me *o1nrm.X3GppCommonManagedElement_ManagedElement,
	gnbType, gnbID, cellType, cellID string,
	keys map[string]string,
) (int, error) {
	if gnbType != "GNBDUFunction" || cellType != "NRCellDU" {
		return 0, fmt.Errorf("netconf: pLMNInfoList delete only wired for GNBDUFunction/NRCellDU (got %s/%s)", gnbType, cellType)
	}
	du := lookupDU(me, gnbID)
	if du == nil {
		return 0, fmt.Errorf("netconf: GNBDUFunction[%s] not found", gnbID)
	}
	cell, ok := du.NRCellDU[cellID]
	if !ok {
		return 0, fmt.Errorf("netconf: NRCellDU[%s] not found", cellID)
	}
	if cell.Attributes == nil || cell.Attributes.PLMNInfoList == nil {
		return 0, errors.New("netconf: pLMNInfoList is empty — nothing to delete")
	}
	sstNum, err := strconv.Atoi(keys["sst"])
	if err != nil {
		return 0, fmt.Errorf("netconf: pLMNInfoList delete needs numeric sst, got %q", keys["sst"])
	}
	key := o1nrm.X3GppCommonManagedElement_ManagedElement_GNBDUFunction_NRCellDU_Attributes_PLMNInfoList_Key{
		Mcc: keys["mcc"],
		Mnc: keys["mnc"],
		Sd:  keys["sd"],
		Sst: uint8(sstNum),
	}
	if !cell.Attributes.PLMNInfoList.Delete(key) {
		return 0, fmt.Errorf("netconf: pLMNInfoList entry %+v not found", key)
	}
	return 1, nil
}
