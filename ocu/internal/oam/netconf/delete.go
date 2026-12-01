// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// RFC 6241 §7.2 nc:operation parsing + dispatch for the OCU
// NETCONF dispatcher. Mirrors odu/internal/oam/netconf/delete.go.
// The CU side currently handles pLMNInfoList delete under
// GNBCUCPFunction/NRCellCU.

package netconf

import (
	"encoding/xml"
	"errors"
	"fmt"
	"strconv"
	"strings"

	o1nrm "github.com/mmt/mmt-studio-gnb/codecs/gen/o1/o1-data-models"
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

func (d *Datastore) applyDelete(op deleteOp) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.candidate == nil {
		return 0, errors.New("netconf: candidate is nil")
	}
	meID, gnbType, gnbID, cellType, cellID := unpackPath(op.Path)
	me := d.candidate.ManagedElement[meID]
	if me == nil {
		return 0, fmt.Errorf("netconf: ManagedElement[%s] not found", meID)
	}
	if op.Target == "pLMNInfoList" {
		return deletePLMNInfoList(me, gnbType, gnbID, cellType, cellID, op.Keys)
	}
	return 0, fmt.Errorf("netconf: delete of %s not supported yet", op.Target)
}

func unpackPath(p []pathStep) (meID, gnbType, gnbID, cellType, cellID string) {
	for _, s := range p {
		switch s.Tag {
		case "ManagedElement":
			meID = s.ID
		case "GNBCUCPFunction", "GNBCUUPFunction":
			gnbType = s.Tag
			gnbID = s.ID
		case "NRCellCU":
			cellType = s.Tag
			cellID = s.ID
		}
	}
	return
}

// deletePLMNInfoList removes one entry from NRCellCU.pLMNInfoList.
// The CU side uses a plain keyed map (not ordered-map) so deletion
// is a map-key delete.
func deletePLMNInfoList(
	me *o1nrm.X3GppCommonManagedElement_ManagedElement,
	gnbType, gnbID, cellType, cellID string,
	keys map[string]string,
) (int, error) {
	if gnbType != "GNBCUCPFunction" || cellType != "NRCellCU" {
		return 0, fmt.Errorf("netconf: pLMNInfoList delete wired only for GNBCUCPFunction/NRCellCU (got %s/%s)", gnbType, cellType)
	}
	cucp := me.GNBCUCPFunction[gnbID]
	if cucp == nil {
		return 0, fmt.Errorf("netconf: GNBCUCPFunction[%s] not found", gnbID)
	}
	cell, ok := cucp.NRCellCU[cellID]
	if !ok {
		return 0, fmt.Errorf("netconf: NRCellCU[%s] not found", cellID)
	}
	if cell.Attributes == nil || cell.Attributes.PLMNInfoList == nil {
		return 0, errors.New("netconf: pLMNInfoList is empty — nothing to delete")
	}
	sstNum, err := strconv.Atoi(keys["sst"])
	if err != nil {
		return 0, fmt.Errorf("netconf: pLMNInfoList delete needs numeric sst, got %q", keys["sst"])
	}
	key := o1nrm.X3GppCommonManagedElement_ManagedElement_GNBCUCPFunction_NRCellCU_Attributes_PLMNInfoList_Key{
		Mcc: keys["mcc"],
		Mnc: keys["mnc"],
		Sd:  keys["sd"],
		Sst: uint8(sstNum),
	}
	if _, ok := cell.Attributes.PLMNInfoList[key]; !ok {
		return 0, fmt.Errorf("netconf: pLMNInfoList entry %+v not found", key)
	}
	delete(cell.Attributes.PLMNInfoList, key)
	return 1, nil
}
