// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package webservice

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"time"

	"github.com/flosch/pongo2/v6"
	"github.com/go-chi/chi/v5"

	o1ns "github.com/mmt/mmt-studio-gnb/codecs/gen/o1/namespaces"
	"github.com/mmt/mmt-studio-gnb/smo/internal/targets"
)

// handleTargetCM — GET /targets/{name}/cm.
//
// Resolves the live o1.Client for {name}, issues a <get-config>
// against the running datastore (or whichever ?source= the operator
// picks), and renders the returned XML as a collapsible tree. When
// the target is down or unknown we render a friendly empty state so
// the page is still useful (e.g. for triage).
func (s *Server) handleTargetCM(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	source := r.URL.Query().Get("source")
	if source == "" {
		source = "running"
	}
	filter := strings.TrimSpace(r.URL.Query().Get("filter"))

	var (
		tgt          targets.Target
		known        bool
		caps         []string
		rawReply     string
		tree         *cmNode
		treeHTML     string
		fetchErr     string
		filterModule = strings.TrimSpace(r.URL.Query().Get("module"))
	)
	if s.deps.Targets != nil {
		tgt, known = s.deps.Targets.Get(name)
		if known {
			tgt = s.withLiveO1Status(tgt)
		}
	}
	if known && s.deps.O1 != nil {
		ctx, cancel := context.WithTimeout(r.Context(), s.cfg.TargetRequestTimeout)
		defer cancel()
		subtree := filter
		if subtree == "" && filterModule != "" {
			subtree = filterModule
		}
		reply, c, err := s.deps.O1.FetchCM(ctx, name, source, subtree)
		caps = c
		if err != nil {
			fetchErr = err.Error()
		} else {
			tgt.Connected = true
			tgt.Caps = append([]string(nil), c...)
			rawReply = reply
			tree = parseCMReply(reply)
			if tree != nil {
				treeHTML = renderCMTreeHTML(tree, 0)
			}
		}
	}

	modules := uniqueModulesFromCaps(caps)

	// Pull the cached snapshot (if any) so the CM viewer can render
	// the "Snapshot" tab even when the live fetch fails.
	var snapBody, snapFetched, snapSHA, snapErr string
	var hasSnap bool
	if s.deps.CM != nil {
		if sn, ok := s.deps.CM.Get(name); ok {
			snapBody = sn.Body
			snapFetched = fmtTime(sn.FetchedAt)
			snapSHA = truncate(sn.SHA256, 12)
			snapErr = sn.LastError
			hasSnap = true
		}
	}

	// Composed cell identities (NCI / NCGI) extracted from whichever
	// tree is freshest — live reply when available, falling back to
	// the cached snapshot.
	var cells []cmCellRow
	if tree != nil {
		cells = extractCellSummaries(tree)
	}
	if len(cells) == 0 && hasSnap {
		if snapTree := parseCMReply(snapBody); snapTree != nil {
			cells = extractCellSummaries(snapTree)
		}
	}

	// Intent metadata (shape for the "Intent" tab link/CTA).
	var hasIntent, intentDrift bool
	var intentSHA, intentApplied string
	if s.deps.Intent != nil {
		if it, ok := s.deps.Intent.Get(name); ok {
			hasIntent = true
			intentSHA = truncate(it.SHA256, 12)
			intentApplied = truncate(it.AppliedSHA256, 12)
			intentDrift = it.SHA256 != it.AppliedSHA256
		}
	}

	ctx := pongo2.Context{
		"target":         targetToRow(tgt),
		"name":           name,
		"known":          known,
		"caps":           caps,
		"modules":        modules,
		"source":         source,
		"filter":         filter,
		"module":         filterModule,
		"raw":            prettyXML(rawReply),
		"tree":           tree,
		"tree_html":      treeHTML,
		"fetch_error":    fetchErr,
		"datastores":     []string{"running", "candidate", "startup"},
		"snap_body":      prettyXML(snapBody),
		"snap_fetched":   snapFetched,
		"snap_sha":       snapSHA,
		"snap_error":     snapErr,
		"has_snap":       hasSnap,
		"has_intent":     hasIntent,
		"intent_sha":     intentSHA,
		"intent_applied": intentApplied,
		"intent_drift":   intentDrift,
		"cells":          cells,
		"cell_count":     len(cells),
	}
	s.render(w, "cm.html", "targets", ctx)
}

func (s *Server) withLiveO1Status(target targets.Target) targets.Target {
	if s.deps.O1 == nil {
		return target
	}
	live, ok := s.deps.O1.GetTarget(target.Name)
	if !ok {
		return target
	}
	target.Connected = live.Connected
	target.Caps = append([]string(nil), live.Caps...)
	return target
}

// cmNode is the dashboard's tree projection of a <get-config> reply.
// Pongo2 walks it via the well-known field names below (no methods
// needed on the template side).
type cmNode struct {
	Tag      string
	NS       string
	Attrs    []cmAttr
	Text     string // only set on leaf nodes; trimmed
	Children []*cmNode
}

type cmAttr struct {
	Name  string
	Value string
}

// parseCMReply walks the rpc-reply XML and lifts the inner <data>
// payload into a cmNode tree. Returns nil on parse failure (caller
// shows the raw XML fallback).
func parseCMReply(reply string) *cmNode {
	if reply == "" {
		return nil
	}
	dec := xml.NewDecoder(strings.NewReader(reply))
	// Walk until we hit a <data> element; everything inside is the
	// device's configuration. Devices vary on namespace — accept any.
	for {
		tok, err := dec.Token()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return nil
		}
		if se, ok := tok.(xml.StartElement); ok && se.Name.Local == "data" {
			root := &cmNode{Tag: "data", NS: se.Name.Space}
			if err := decodeCMInto(dec, root); err != nil {
				return root
			}
			return root
		}
	}
}

// decodeCMInto consumes child tokens up to the matching EndElement
// and attaches them to `parent`.
func decodeCMInto(dec *xml.Decoder, parent *cmNode) error {
	var text strings.Builder
	for {
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			child := &cmNode{Tag: t.Name.Local, NS: t.Name.Space}
			for _, a := range t.Attr {
				if a.Name.Local == "xmlns" {
					continue
				}
				child.Attrs = append(child.Attrs, cmAttr{Name: a.Name.Local, Value: a.Value})
			}
			if err := decodeCMInto(dec, child); err != nil {
				return err
			}
			parent.Children = append(parent.Children, child)
		case xml.EndElement:
			if len(parent.Children) == 0 {
				parent.Text = strings.TrimSpace(text.String())
			}
			return nil
		case xml.CharData:
			text.Write(t)
		}
	}
}

// prettyXML re-indents an XML string for display. The NETCONF
// reply (and therefore the snapshot store) is wire-format — a single
// line of XML — which makes the Raw XML and Snapshot tabs unreadable.
//
// We deliberately avoid encoding/xml's encoder for this because it
// re-emits `xmlns="..."` on every element regardless of scope, which
// is far worse than the original single-line form. Instead, walk the
// source byte-by-byte and insert newline + 2-space indent based on
// tag bracket depth — preserves attributes (including xmlns) exactly.
//
// Recognized cases:
//
//   - `<?xml ?>` declaration: emitted on its own line, no indent.
//   - `<tag ...>`: open tag at current depth, depth++.
//   - `</tag>`: depth--, close tag at new depth.
//   - `<tag .../>`: self-closing, stays at current depth.
//   - text between tags: emitted inline with the surrounding tag
//     when it's the only child (`<tag>value</tag>`); otherwise on
//     its own indented line.
//
// On any structural confusion we fall back to the original string so
// the page still renders something.
func prettyXML(s string) string {
	if strings.TrimSpace(s) == "" {
		return s
	}
	const indent = "  "
	var b strings.Builder
	depth := 0
	prev := "" // "open" | "close" | "leaf" | "" — drives newline decisions
	i := 0
	for i < len(s) {
		if s[i] != '<' {
			// Bare text outside tags. Trim surrounding whitespace
			// (the wire form usually has none meaningful) and emit
			// inline; we'll wrap it on the next tag boundary.
			j := strings.IndexByte(s[i:], '<')
			if j < 0 {
				b.WriteString(s[i:])
				return b.String()
			}
			text := s[i : i+j]
			if t := strings.TrimSpace(text); t != "" {
				b.WriteString(t)
				prev = "text"
			}
			i += j
			continue
		}
		// At '<'. Find the matching '>'.
		end := strings.IndexByte(s[i:], '>')
		if end < 0 {
			return s
		}
		tag := s[i : i+end+1]
		i += end + 1

		switch {
		case strings.HasPrefix(tag, "<?"):
			if b.Len() > 0 {
				b.WriteByte('\n')
			}
			b.WriteString(tag)
			prev = "decl"
		case strings.HasPrefix(tag, "<!--"):
			writeNewlineIndent(&b, depth, indent)
			b.WriteString(tag)
			prev = "comment"
		case strings.HasPrefix(tag, "</"):
			depth--
			if depth < 0 {
				return s
			}
			if prev == "text" {
				// `<tag>value</tag>` — emit close inline.
				b.WriteString(tag)
			} else {
				writeNewlineIndent(&b, depth, indent)
				b.WriteString(tag)
			}
			prev = "close"
		case strings.HasSuffix(tag, "/>"):
			writeNewlineIndent(&b, depth, indent)
			b.WriteString(tag)
			prev = "leaf"
		default:
			writeNewlineIndent(&b, depth, indent)
			b.WriteString(tag)
			depth++
			prev = "open"
		}
	}
	if depth != 0 {
		// Mismatched tags — fall back to the original input rather
		// than risk a misleading display.
		return s
	}
	return b.String()
}

func writeNewlineIndent(b *strings.Builder, depth int, indent string) {
	if b.Len() > 0 {
		b.WriteByte('\n')
	}
	for k := 0; k < depth; k++ {
		b.WriteString(indent)
	}
}

// renderCMTreeHTML walks the parsed CM tree and emits collapsible
// <details> markup. We render in Go because Pongo2 doesn't recurse
// includes cleanly; the resulting HTML is injected verbatim into the
// template via the |safe filter.
func renderCMTreeHTML(n *cmNode, depth int) string {
	if n == nil {
		return ""
	}
	var b strings.Builder
	if depth == 0 && n.Tag == "data" {
		for _, c := range n.Children {
			b.WriteString(renderCMNodeHTML(c, depth))
		}
		return b.String()
	}
	b.WriteString(renderCMNodeHTML(n, depth))
	return b.String()
}

func renderCMNodeHTML(n *cmNode, depth int) string {
	if n == nil {
		return ""
	}
	var b strings.Builder
	hasChildren := len(n.Children) > 0
	if hasChildren {
		openAttr := ""
		if depth < 2 {
			openAttr = " open"
		}
		b.WriteString(`<details class="cm-node"`)
		b.WriteString(openAttr)
		b.WriteString(`><summary><span class="cm-tag">`)
		b.WriteString(html.EscapeString(n.Tag))
		b.WriteString(`</span>`)
		for _, a := range n.Attrs {
			b.WriteString(` <span class="cm-attr">`)
			b.WriteString(html.EscapeString(a.Name))
			b.WriteString(`=&quot;`)
			b.WriteString(html.EscapeString(a.Value))
			b.WriteString(`&quot;</span>`)
		}
		if n.NS != "" {
			b.WriteString(` <span class="cm-ns text-secondary small">`)
			b.WriteString(html.EscapeString(shortNS(n.NS)))
			b.WriteString(`</span>`)
		}
		b.WriteString(`</summary><div class="cm-children">`)
		for _, c := range n.Children {
			b.WriteString(renderCMNodeHTML(c, depth+1))
		}
		b.WriteString(`</div></details>`)
		return b.String()
	}
	b.WriteString(`<div class="cm-leaf"><span class="cm-tag">`)
	b.WriteString(html.EscapeString(n.Tag))
	b.WriteString(`</span>`)
	for _, a := range n.Attrs {
		b.WriteString(` <span class="cm-attr">`)
		b.WriteString(html.EscapeString(a.Name))
		b.WriteString(`=&quot;`)
		b.WriteString(html.EscapeString(a.Value))
		b.WriteString(`&quot;</span>`)
	}
	b.WriteString(`<span class="cm-eq"> = </span><span class="cm-text">`)
	b.WriteString(html.EscapeString(n.Text))
	b.WriteString(`</span></div>`)
	return b.String()
}

// shortNS trims the common YANG URN prefix so the right-side hint
// stays compact: the module name the generated namespace table maps the
// namespace to, or the namespace itself when no checked-in module declares it.
func shortNS(ns string) string {
	if ns == "" {
		return ""
	}
	if module, ok := o1ns.NamespaceModule[ns]; ok {
		return module
	}
	return ns
}

// uniqueModulesFromCaps extracts YANG module names from NETCONF
// capability URIs (RFC 6020 ?module=foo). Used to populate the module
// filter dropdown so the operator can pull a narrower <get-config>.
func uniqueModulesFromCaps(caps []string) []string {
	seen := map[string]struct{}{}
	for _, c := range caps {
		idx := strings.Index(c, "?module=")
		if idx < 0 {
			continue
		}
		rest := c[idx+len("?module="):]
		if amp := strings.IndexByte(rest, '&'); amp >= 0 {
			rest = rest[:amp]
		}
		if rest == "" {
			continue
		}
		seen[rest] = struct{}{}
	}
	out := make([]string, 0, len(seen))
	for m := range seen {
		out = append(out, m)
	}
	sort.Strings(out)
	return out
}

func targetToRow(t targets.Target) map[string]any {
	lastSeen := ""
	if !t.LastSeenAt.IsZero() {
		lastSeen = t.LastSeenAt.Format(time.RFC3339)
	}
	return map[string]any{
		"name": t.Name, "role": string(t.Role), "scope": t.Scope,
		"gnb_ids": t.GNBIDs, "addr": t.Addr, "user": t.User,
		"auth_mode": t.AuthMode, "credential_ref": t.CredentialRef,
		"host_key_pinned": t.HostKey != "", "snapshot_url": t.SnapshotURL,
		"effective_config_url": t.EffectiveConfigURL,
		"connected":            t.Connected, "caps": len(t.Caps), "last_seen": lastSeen,
		"last_err": t.LastError,
	}
}

// ── Cell identity (NCI / NCGI) extraction ─────────────────────────
//
// The checked-in local TS 38.413 v19.2.0 clauses 9.3.1.6 and 9.3.1.7
// define gNB ID as the 22..32 leftmost bits of the 36-bit NR Cell Identity
// and NR CGI as PLMN Identity plus that NCI. The local NRCell YANG supplies
// cellLocalId; the SMO composes the configured parts for display.

type cmCellRow struct {
	Function    string // GNBDUFunction | GNBCUCPFunction | GNBCUUPFunction
	FunctionID  string
	CellName    string // <NRCellDU id="..."> / <NRCellCU id="...">
	CellLocalID string
	GNBId       string
	GNBIdLength string
	NCIHex      string // 36-bit value as 9 hex chars
	NCIDecimal  string
	PLMNs       []cmCellPLMN

	// /gnb logical view annotations — stamped by the aggregator so
	// the form-edit handler knows which intent file to write into.
	// Zero on the per-target /targets/{name}/cm page; populated on
	// the /gnb/{id} aggregate page.
	TargetName string
	MEId       string

	// Live attribute values pulled out at aggregate time so the
	// cell-edit form pre-fills with the current state without a
	// second tree walk.
	UserLabel            string
	AdminState           string
	OperationalState     string
	CellState            string
	NRPCI                string
	NRTAC                string
	ArfcnDL              string
	ArfcnUL              string
	BSChannelBwDL        string
	BSChannelBwUL        string
	SsbFrequency         string
	SsbSubCarrierSpacing string
}

type cmCellPLMN struct {
	MCC    string
	MNC    string
	SST    string
	SD     string
	NCGI   string // "<MCC><MNC>-<NCI hex>"
	SNSSAI string // "sst=<n>,sd=<hex>"
}

// extractCellSummaries walks the parsed CM tree and returns one row
// per (cell, function) tuple with the NCI composed and one NCGI per
// PLMN/slice in the cell's pLMNInfoList. Cells whose cellLocalId or
// gNBId can't be parsed are still included, with empty NCI fields,
// so the operator can spot the data gap.
func extractCellSummaries(root *cmNode) []cmCellRow {
	if root == nil {
		return nil
	}
	var out []cmCellRow
	walkCellSummaries(root, nil, &out)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Function != out[j].Function {
			return out[i].Function < out[j].Function
		}
		return out[i].CellName < out[j].CellName
	})
	return out
}

// gnbCtx carries function-level identifiers down into child cells
// during the walk. Nil until we enter a GNB*Function subtree.
type gnbCtx struct {
	function    string
	functionID  string
	gNBId       string
	gNBIdLength string
}

var gnbFunctionTags = map[string]bool{
	"GNBDUFunction":   true,
	"GNBCUCPFunction": true,
	"GNBCUUPFunction": true,
}

var cellTags = map[string]bool{
	"NRCellDU": true,
	"NRCellCU": true,
}

func walkCellSummaries(n *cmNode, ctx *gnbCtx, out *[]cmCellRow) {
	if n == nil {
		return
	}
	if gnbFunctionTags[n.Tag] {
		newCtx := gnbCtx{
			function:    n.Tag,
			functionID:  findChildText(n, "id"),
			gNBId:       findAttrText(n, "gNBId"),
			gNBIdLength: findAttrText(n, "gNBIdLength"),
		}
		for _, c := range n.Children {
			walkCellSummaries(c, &newCtx, out)
		}
		return
	}
	if cellTags[n.Tag] && ctx != nil {
		row := buildCellRow(n, ctx)
		*out = append(*out, row)
		// Don't descend further — cell subtree is the leaf as far as
		// identity extraction is concerned.
		return
	}
	for _, c := range n.Children {
		walkCellSummaries(c, ctx, out)
	}
}

func buildCellRow(cell *cmNode, ctx *gnbCtx) cmCellRow {
	row := cmCellRow{
		Function:             ctx.function,
		FunctionID:           ctx.functionID,
		CellName:             findChildText(cell, "id"),
		CellLocalID:          findAttrText(cell, "cellLocalId"),
		GNBId:                ctx.gNBId,
		GNBIdLength:          ctx.gNBIdLength,
		UserLabel:            findAttrText(cell, "userLabel"),
		AdminState:           findAttrText(cell, "administrativeState"),
		OperationalState:     findAttrText(cell, "operationalState"),
		CellState:            findAttrText(cell, "cellState"),
		NRPCI:                findAttrText(cell, "nRPCI"),
		NRTAC:                findAttrText(cell, "nRTAC"),
		ArfcnDL:              findAttrText(cell, "arfcnDL"),
		ArfcnUL:              findAttrText(cell, "arfcnUL"),
		BSChannelBwDL:        findAttrText(cell, "bSChannelBwDL"),
		BSChannelBwUL:        findAttrText(cell, "bSChannelBwUL"),
		SsbFrequency:         findAttrText(cell, "ssbFrequency"),
		SsbSubCarrierSpacing: findAttrText(cell, "ssbSubCarrierSpacing"),
	}

	gnb, gnbErr := strconv.ParseInt(ctx.gNBId, 10, 64)
	gnbLen, lenErr := strconv.Atoi(ctx.gNBIdLength)
	cellID, cidErr := strconv.ParseInt(row.CellLocalID, 10, 64)
	if gnbErr == nil && lenErr == nil && cidErr == nil {
		if nci, ok := composeNCI(gnb, gnbLen, cellID); ok {
			row.NCIHex = fmt.Sprintf("%09x", nci)
			row.NCIDecimal = strconv.FormatUint(nci, 10)
		}
	}

	row.PLMNs = extractCellPLMNs(cell, row.NCIHex)
	return row
}

// composeNCI shifts the gNB-ID by (36 - gNBIdLength) bits and ORs in the
// cellLocalId after both values have been proven to fit. The checked-in TEIV model
// (codecs/api/yang/teiv-dm/o-ran-smo-teiv-ran.yang) supplies gNBIdLength;
// invalid source data is rejected rather than replaced by a hidden value.
const (
	nciBitLength = 36
	minGNBIDBits = 22
	maxGNBIDBits = 32
)

func composeNCI(gnbId int64, gnbIdLen int, cellLocalId int64) (uint64, bool) {
	if gnbIdLen < minGNBIDBits || gnbIdLen > maxGNBIDBits || gnbId < 0 || cellLocalId < 0 {
		return 0, false
	}
	cellBits := nciBitLength - gnbIdLen
	if uint64(gnbId) >= uint64(1)<<uint(gnbIdLen) || uint64(cellLocalId) >= uint64(1)<<uint(cellBits) {
		return 0, false
	}
	return (uint64(gnbId) << uint(cellBits)) | uint64(cellLocalId), true
}

func extractCellPLMNs(cell *cmNode, nciHex string) []cmCellPLMN {
	attrs := findChild(cell, "attributes")
	if attrs == nil {
		return nil
	}
	var out []cmCellPLMN
	for _, ch := range attrs.Children {
		if ch.Tag != "pLMNInfoList" {
			continue
		}
		entry := cmCellPLMN{
			MCC: findChildText(ch, "mcc"),
			MNC: findChildText(ch, "mnc"),
			SST: findChildText(ch, "sst"),
			SD:  findChildText(ch, "sd"),
		}
		if entry.MCC != "" && entry.MNC != "" && nciHex != "" {
			entry.NCGI = entry.MCC + entry.MNC + "-" + nciHex
		}
		if entry.SST != "" {
			entry.SNSSAI = "sst=" + entry.SST
			if entry.SD != "" {
				entry.SNSSAI += ",sd=" + entry.SD
			}
		}
		out = append(out, entry)
	}
	return out
}

// findChild returns the first direct child whose tag matches, or
// nil. Used to descend the parsed tree without depending on order.
func findChild(n *cmNode, tag string) *cmNode {
	if n == nil {
		return nil
	}
	for _, c := range n.Children {
		if c.Tag == tag {
			return c
		}
	}
	return nil
}

// findChildText returns the trimmed text of the first direct child
// with the given tag, or "" when missing.
func findChildText(n *cmNode, tag string) string {
	c := findChild(n, tag)
	if c == nil {
		return ""
	}
	return strings.TrimSpace(c.Text)
}

// findAttrText drills into the cell's <attributes> container for a
// named scalar. The CM tree puts everything-leafy under attributes
// rather than directly on the parent; this is the shortcut for it.
func findAttrText(n *cmNode, tag string) string {
	attrs := findChild(n, "attributes")
	if attrs == nil {
		return ""
	}
	return findChildText(attrs, tag)
}
