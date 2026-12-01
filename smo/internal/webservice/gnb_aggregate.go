// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package webservice

import (
	"sort"
	"strconv"
	"strings"
)

// ── /gnb logical view ────────────────────────────────────────────
//
// The dashboard's /targets and /intent pages render *per-target*
// shapes. Operators think in *logical gNB* terms — the gNB-ID groups
// the O-DU, O-CU-CP and O-CU-UP that share it, and that's the unit
// they configure when they say "edit cell 3 of gNB 12345".
//
// This file holds the pure aggregator: it reads existing cmstore
// snapshots (no new persistence) and groups targets by gNBId so the
// /gnb handlers can render the logical view. Form submits compile
// minimal IETF-JSON patches and write to the existing intent store —
// the NE still owns the single source of truth on disk.

// gnbAggregate is the dashboard projection of one logical gNB. The
// children are the targets that contribute to it (one O-DU, an O-CU-CP,
// possibly an O-CU-UP, all advertising the same gNBId).
type gnbAggregate struct {
	GNBId        string
	GNBIdLength  string
	UserLabel    string // first non-empty userLabel seen across the targets
	Contributors []gnbContributor
	PLMNs        []string // unique "MCC-MNC" tuples across all cells
	Slices       []gnbSlice
	Cells        []cmCellRow // joined NCI/NCGI rows from extractCellSummaries
}

type gnbContributor struct {
	Target         string // registry name (odu1, ocu1, …)
	Role           string // o-du, o-cu-cp, o-cu-up
	MEId           string // ManagedElement id ("odu1", "ocu1")
	Function       string // GNBDUFunction | GNBCUCPFunction | GNBCUUPFunction
	FunctionID     string
	UserLabel      string
	NFServices     []gnbNFService
	BWPs           []gnbBWP
	SectorCarriers []gnbSectorCarrier
	VendorAugments []gnbVendorAugment // containers from vendor YANG modules
	RRMPolicies    []gnbRRMPolicy     // function- and cell-level RRMPolicyRatio
	RBAllocs       []gnbRBAlloc       // O-RAN RRMPolicyRBAlloc (per NRCellDU)
}

// gnbRRMPolicy — projection of one RRMPolicyRatio entry. Common
// shape across function-level (`GNBxxxFunction.RRMPolicyRatio`)
// and per-cell (`NRCellDU.RRMPolicyRatio` / `NRCellCU.RRMPolicyRatio`)
// instances; `Scope` says which.
type gnbRRMPolicy struct {
	ID           string
	Scope        string // "function" | "cell:<cellID>"
	ResourceType string // PRB | RRC | DRB
	Min          string
	Max          string
	Dedicated    string
	Members      []string // "MCC/MNC/SST/SD" tuples
}

// gnbRBAlloc — projection of one RRMPolicyRBAlloc entry
// (O-RAN.WG10.O1-odu-rballoc). Always per-NRCellDU.
type gnbRBAlloc struct {
	ID        string
	Cell      string
	Direction string // DL | UL
	StartRB   string
	NumPRBs   string
	Members   []string
}

// gnbVendorAugment — one container a vendor YANG module augments
// onto a function node (3GPP TS 28.532 clause 12.1.3.2.5 vendor
// extension of the NRM; here the vendor-mmt-* modules under
// urn:mmt:tech:yang:vendor:...). The dashboard MUST badge every leaf
// from here as "vendor" so operators always know which knobs are
// portable across O-RAN vendors.
type gnbVendorAugment struct {
	Namespace string
	Container string
	// Scope is "function" for a container augmenting the function node
	// itself, or "cell:<id>" for one augmenting an NRCellDU / NRCellCU.
	Scope  string
	Leaves []gnbVendorLeaf
}

// gnbVendorLeaf is one leaf of a vendor container as the NF serialized it.
type gnbVendorLeaf struct {
	Name  string
	Value string
}

// gnbBWP projects the BWP IOC from checked-in _3gpp-nr-nrm-bwp.yang,
// whose list description is "Represents a bandwidth part (BWP)."
type gnbBWP struct {
	ID                string
	UserLabel         string
	BwpContext        string // DL | UL | SUL
	IsInitial         string // INITIAL | OTHER
	CyclicPrefix      string // NORMAL | EXTENDED
	SubCarrierSpacing string // kHz
	StartRB           string
	NumberOfRBs       string
}

// gnbSectorCarrier — NRSectorCarrier IOC projection.
type gnbSectorCarrier struct {
	ID                   string
	UserLabel            string
	TxDirection          string
	ArfcnDL              string
	ArfcnUL              string
	BSChannelBwDL        string
	BSChannelBwUL        string
	ConfiguredMaxTxEIRP  string
	ConfiguredMaxTxPower string
}

// gnbSlice — one PLMN + S-NSSAI tuple advertised by the gNB.
type gnbSlice struct {
	MCC string
	MNC string
	SST string
	SD  string
}

// gnbNFService — one Managed NF Service exposed by the function.
type gnbNFService struct {
	ID               string
	NFServiceType    string
	UserLabel        string
	AdminState       string
	OperationalState string
}

// aggregator pulls the dependencies it needs.
type gnbAggregator struct {
	targets TargetsDep
	cm      CMDep
}

func newGNBAggregator(targets TargetsDep, cm CMDep) *gnbAggregator {
	return &gnbAggregator{targets: targets, cm: cm}
}

// List derives observed gNB rows from CM snapshots of topology-projected
// targets. It is not desired-topology authority. Empty means no matching
// snapshot has been captured yet.
func (a *gnbAggregator) List() []gnbAggregate {
	if a.targets == nil || a.cm == nil {
		return nil
	}
	byID := map[string]*gnbAggregate{}
	for _, t := range a.targets.List() {
		snap, ok := a.cm.Get(t.Name)
		if !ok {
			continue
		}
		tree := parseCMReply(snap.Body)
		if tree == nil {
			continue
		}
		a.foldTarget(tree, t.Name, string(t.Role), byID)
	}
	out := make([]gnbAggregate, 0, len(byID))
	for _, g := range byID {
		// Stable ordering for everything inside the group.
		sort.SliceStable(g.Contributors, func(i, j int) bool { return g.Contributors[i].Target < g.Contributors[j].Target })
		sort.SliceStable(g.Cells, func(i, j int) bool {
			if g.Cells[i].Function != g.Cells[j].Function {
				return g.Cells[i].Function < g.Cells[j].Function
			}
			return g.Cells[i].CellName < g.Cells[j].CellName
		})
		sort.Strings(g.PLMNs)
		out = append(out, *g)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].GNBId < out[j].GNBId })
	return out
}

// Get returns one gnbAggregate by gNB-ID, or (zero, false) when
// nothing is known about it. Convenience for the detail page.
func (a *gnbAggregator) Get(gnbID string) (gnbAggregate, bool) {
	for _, g := range a.List() {
		if g.GNBId == gnbID {
			return g, true
		}
	}
	return gnbAggregate{}, false
}

// foldTarget walks one target's CM tree once and adds its findings
// into the right gnbAggregate bucket.
func (a *gnbAggregator) foldTarget(root *cmNode, targetName, role string, byID map[string]*gnbAggregate) {
	if root == nil {
		return
	}
	for _, me := range childrenWith(root, "ManagedElement") {
		meId := findChildText(me, "id")
		for _, fn := range me.Children {
			if !gnbFunctionTags[fn.Tag] {
				continue
			}
			gnbID := findAttrText(fn, "gNBId")
			gnbLen := findAttrText(fn, "gNBIdLength")
			if gnbID == "" {
				continue
			}
			g, ok := byID[gnbID]
			if !ok {
				g = &gnbAggregate{GNBId: gnbID, GNBIdLength: gnbLen}
				byID[gnbID] = g
			}
			if g.GNBIdLength == "" {
				g.GNBIdLength = gnbLen
			}
			ul := findAttrText(fn, "userLabel")
			if g.UserLabel == "" {
				g.UserLabel = ul
			}
			contrib := gnbContributor{
				Target:         targetName,
				Role:           role,
				MEId:           meId,
				Function:       fn.Tag,
				FunctionID:     findChildText(fn, "id"),
				UserLabel:      ul,
				NFServices:     extractNFServices(fn),
				BWPs:           extractBWPs(fn),
				SectorCarriers: extractNRSectorCarriers(fn),
				VendorAugments: extractVendorAugments(fn),
				RRMPolicies:    extractRRMPolicies(fn),
				RBAllocs:       extractRBAllocs(fn),
			}
			g.Contributors = append(g.Contributors, contrib)

			// Cells under this function — reuse the existing walker
			// with a synthesised context so the NCI math is identical
			// to the per-target page.
			ctx := &gnbCtx{
				function:    fn.Tag,
				functionID:  contrib.FunctionID,
				gNBId:       gnbID,
				gNBIdLength: gnbLen,
			}
			var out []cmCellRow
			for _, c := range fn.Children {
				walkCellSummaries(c, ctx, &out)
			}
			for i := range out {
				// Stamp the source target on each row so the form-edit
				// flow knows which intent file to write.
				out[i] = annotateCellRow(out[i], targetName, meId)
			}
			g.Cells = append(g.Cells, out...)

			// Slices: take from the cells we just gathered.
			seen := map[string]bool{}
			for _, c := range out {
				for _, p := range c.PLMNs {
					if p.MCC != "" && p.MNC != "" {
						k := p.MCC + "-" + p.MNC
						if !seen[k] {
							seen[k] = true
							g.PLMNs = append(g.PLMNs, k)
						}
					}
					skey := p.MCC + "|" + p.MNC + "|" + p.SST + "|" + p.SD
					if skey != "|||" {
						sliceKey := skey
						if !sliceSeen(g.Slices, sliceKey) {
							g.Slices = append(g.Slices, gnbSlice{
								MCC: p.MCC, MNC: p.MNC, SST: p.SST, SD: p.SD,
							})
						}
					}
				}
			}
		}
	}
}

// extractBWPs walks the BWP children of a function. Returns nil
// when the function has no BWP IOC instances (CU side).
func extractBWPs(fn *cmNode) []gnbBWP {
	var out []gnbBWP
	for _, c := range fn.Children {
		if c.Tag != "BWP" {
			continue
		}
		out = append(out, gnbBWP{
			ID:                findChildText(c, "id"),
			UserLabel:         findAttrText(c, "userLabel"),
			BwpContext:        findAttrText(c, "bwpContext"),
			IsInitial:         findAttrText(c, "isInitialBwp"),
			CyclicPrefix:      findAttrText(c, "cyclicPrefix"),
			SubCarrierSpacing: findAttrText(c, "subCarrierSpacing"),
			StartRB:           findAttrText(c, "startRB"),
			NumberOfRBs:       findAttrText(c, "numberOfRBs"),
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// extractNRSectorCarriers walks the NRSectorCarrier children.
func extractNRSectorCarriers(fn *cmNode) []gnbSectorCarrier {
	var out []gnbSectorCarrier
	for _, c := range fn.Children {
		if c.Tag != "NRSectorCarrier" {
			continue
		}
		out = append(out, gnbSectorCarrier{
			ID:                   findChildText(c, "id"),
			UserLabel:            findAttrText(c, "userLabel"),
			TxDirection:          findAttrText(c, "txDirection"),
			ArfcnDL:              findAttrText(c, "arfcnDL"),
			ArfcnUL:              findAttrText(c, "arfcnUL"),
			BSChannelBwDL:        findAttrText(c, "bSChannelBwDL"),
			BSChannelBwUL:        findAttrText(c, "bSChannelBwUL"),
			ConfiguredMaxTxEIRP:  findAttrText(c, "configuredMaxTxEIRP"),
			ConfiguredMaxTxPower: findAttrText(c, "configuredMaxTxPower"),
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// standardNamespacePrefixes are the namespaces of the standardised
// modules a function node is composed from: 3GPP SA5 NRM modules
// (urn:3gpp:sa5:), O-RAN modules (urn:o-ran:) and IETF modules.
var standardNamespacePrefixes = []string{
	"urn:3gpp:sa5:", "urn:o-ran:", "urn:ietf:params:xml:ns:",
}

// isVendorNamespace reports whether an element namespace belongs to a
// module outside the standardised set: a vendor augmentation.
func isVendorNamespace(ns string) bool {
	if ns == "" {
		return false
	}
	for _, p := range standardNamespacePrefixes {
		if strings.HasPrefix(ns, p) {
			return false
		}
	}
	return true
}

// extractVendorAugments collects every container a vendor module
// augments onto a function node or onto one of its cells: a child in a
// namespace outside the standardised set, with its leaves as the NF
// serialized them. Nested containers and list entries are flattened
// into leaf paths ("defaultSliceBudget/maxUes/mode",
// "pdschTimeDomainAllocations[0]/mappingType"). Returns nil when the
// function carries no vendor augmentation.
func extractVendorAugments(fn *cmNode) []gnbVendorAugment {
	if fn == nil {
		return nil
	}
	var out []gnbVendorAugment
	out = append(out, vendorAugmentsOf(fn, "function")...)
	for _, c := range fn.Children {
		if c.Tag == "NRCellDU" || c.Tag == "NRCellCU" {
			out = append(out, vendorAugmentsOf(c, "cell:"+findChildText(c, "id"))...)
		}
	}
	return out
}

func vendorAugmentsOf(node *cmNode, scope string) []gnbVendorAugment {
	var out []gnbVendorAugment
	for _, c := range node.Children {
		if !isVendorNamespace(c.NS) || c.NS == node.NS {
			continue
		}
		aug := gnbVendorAugment{Namespace: c.NS, Container: c.Tag, Scope: scope}
		flattenVendorLeaves(c, "", &aug.Leaves)
		out = append(out, aug)
	}
	return out
}

// flattenVendorLeaves renders the subtree of a vendor container as leaf
// paths. Repeated child tags (YANG list entries) are numbered by their
// idx leaf when present, else by position.
func flattenVendorLeaves(n *cmNode, prefix string, out *[]gnbVendorLeaf) {
	position := map[string]int{}
	for _, child := range n.Children {
		name := child.Tag
		if len(child.Children) > 0 {
			if idx := findChildText(child, "idx"); idx != "" {
				name += "[" + idx + "]"
			} else if count := countTag(n, child.Tag); count > 1 {
				name += "[" + strconv.Itoa(position[child.Tag]) + "]"
			}
			position[child.Tag]++
			flattenVendorLeaves(child, prefix+name+"/", out)
			continue
		}
		if child.Tag == "idx" && prefix != "" {
			continue
		}
		if count := countTag(n, child.Tag); count > 1 {
			name += "[" + strconv.Itoa(position[child.Tag]) + "]"
		}
		position[child.Tag]++
		*out = append(*out, gnbVendorLeaf{Name: prefix + name, Value: strings.TrimSpace(child.Text)})
	}
}

func countTag(n *cmNode, tag string) int {
	c := 0
	for _, child := range n.Children {
		if child.Tag == tag {
			c++
		}
	}
	return c
}

// extractRRMPolicies collects every RRMPolicyRatio entry — first
// at function level, then under each NRCell{DU,CU}. The flat list
// is what the dashboard renders; the `Scope` field distinguishes
// gNB-wide caps from per-cell overrides.
func extractRRMPolicies(fn *cmNode) []gnbRRMPolicy {
	var out []gnbRRMPolicy
	for _, c := range fn.Children {
		if c.Tag == "RRMPolicyRatio" {
			out = append(out, rrmFromNode(c, "function"))
		}
		if c.Tag == "NRCellDU" || c.Tag == "NRCellCU" {
			cellID := findChildText(c, "id")
			for _, cc := range c.Children {
				if cc.Tag == "RRMPolicyRatio" {
					out = append(out, rrmFromNode(cc, "cell:"+cellID))
				}
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Scope != out[j].Scope {
			return out[i].Scope < out[j].Scope
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func rrmFromNode(c *cmNode, scope string) gnbRRMPolicy {
	p := gnbRRMPolicy{
		ID:           findChildText(c, "id"),
		Scope:        scope,
		ResourceType: findAttrText(c, "resourceType"),
		Min:          findAttrText(c, "rRMPolicyMinRatio"),
		Max:          findAttrText(c, "rRMPolicyMaxRatio"),
		Dedicated:    findAttrText(c, "rRMPolicyDedicatedRatio"),
	}
	// Member list is keyed on PLMN+S-NSSAI tuples. The NRM exposes
	// each as a separate <rRMPolicyMemberList> child under the
	// attributes container.
	attrs := findChild(c, "attributes")
	if attrs != nil {
		for _, m := range attrs.Children {
			if m.Tag != "rRMPolicyMemberList" {
				continue
			}
			p.Members = append(p.Members, plmnTupleFromMember(m))
		}
	}
	return p
}

func plmnTupleFromMember(m *cmNode) string {
	mcc := findChildText(m, "mcc")
	mnc := findChildText(m, "mnc")
	sst := findChildText(m, "sst")
	sd := findChildText(m, "sd")
	return mcc + "/" + mnc + " · " + "SST=" + sst + " SD=" + sd
}

// extractRBAllocs collects every RRMPolicyRBAlloc under each
// NRCellDU child. O-RAN-specific (o-ran-o1-odu-rballoc).
func extractRBAllocs(fn *cmNode) []gnbRBAlloc {
	var out []gnbRBAlloc
	for _, c := range fn.Children {
		if c.Tag != "NRCellDU" {
			continue
		}
		cellID := findChildText(c, "id")
		for _, cc := range c.Children {
			if cc.Tag != "RRMPolicyRBAlloc" {
				continue
			}
			a := gnbRBAlloc{
				ID:        findChildText(cc, "id"),
				Cell:      cellID,
				Direction: findAttrText(cc, "direction"),
				StartRB:   findAttrText(cc, "startCellRBAlloc"),
				NumPRBs:   findAttrText(cc, "numberOfPRBs"),
			}
			attrs := findChild(cc, "attributes")
			if attrs != nil {
				for _, m := range attrs.Children {
					if m.Tag != "rRMPolicyMemberList" {
						continue
					}
					a.Members = append(a.Members, plmnTupleFromMember(m))
				}
			}
			out = append(out, a)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Cell != out[j].Cell {
			return out[i].Cell < out[j].Cell
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// extractNFServices walks the ManagedNFService children of a function.
func extractNFServices(fn *cmNode) []gnbNFService {
	var out []gnbNFService
	for _, c := range fn.Children {
		if c.Tag != "ManagedNFService" {
			continue
		}
		out = append(out, gnbNFService{
			ID:               findChildText(c, "id"),
			NFServiceType:    findAttrText(c, "nFServiceType"),
			UserLabel:        findAttrText(c, "userLabel"),
			AdminState:       findAttrText(c, "administrativeState"),
			OperationalState: findAttrText(c, "operationalState"),
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// childrenWith returns every direct child whose tag matches.
func childrenWith(n *cmNode, tag string) []*cmNode {
	if n == nil {
		return nil
	}
	var out []*cmNode
	for _, c := range n.Children {
		if c.Tag == tag {
			out = append(out, c)
		}
	}
	return out
}

func sliceSeen(set []gnbSlice, key string) bool {
	for _, s := range set {
		if (s.MCC + "|" + s.MNC + "|" + s.SST + "|" + s.SD) == key {
			return true
		}
	}
	return false
}

// annotateCellRow stamps a target/ME context onto a cmCellRow so the
// form-edit handler can derive the right intent file path without a
// second tree walk. Lives on cmCellRow's extension fields below.
func annotateCellRow(c cmCellRow, target, meID string) cmCellRow {
	c.TargetName = target
	c.MEId = meID
	return c
}

// helper: strings.HasPrefix shim used by the schema check below.
var _ = strings.HasPrefix
