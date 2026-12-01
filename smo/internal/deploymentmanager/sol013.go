// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package deploymentmanager

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// The provisions of ETSI GS NFV-SOL 013 V3.3.1 that every API this O-Cloud
// produces applies, as the O-RAN documents reference them:
//
//   - clause 4.1: {apiRoot}/{apiName}/{apiMajorVersion}/... resource URIs;
//   - clause 5.2: attribute-based filtering ("filter");
//   - clause 5.3: attribute selectors (all_fields, fields, exclude_fields,
//     exclude_default);
//   - clause 5.4.2.2: large query results answered with 400 Bad Request;
//   - clause 6: ProblemDetails error bodies (application/problem+json);
//   - clause 9.3: the two "API versions" resources;
//   - clause 9.4: the mandatory "Version" request header (400 when absent,
//     406 when unsupported) echoed in every response.

// VersionHeader is the HTTP header of clause 9.4.
const VersionHeader = "Version"

// api is one API produced at the apiRoot.
type api struct {
	// name is {apiName}; major is {apiMajorVersion} ("v2"); version is the
	// MAJOR.MINOR.PATCH the document specifies.
	name, major, version string
}

// The APIs and their versions, from the documents' API version clauses:
// O2ims Tables 3.1.1-1, 3.2.2, 3.3.2; the NFV profile's Table 5.1.1-1
// and clause 5.1a (SOL 003 vnflcm).
var (
	apiInventory  = api{name: "O2ims_infrastructureInventory", major: "v2", version: "2.0.0"}
	apiMonitoring = api{name: "O2ims_infrastructureMonitoring", major: "v2", version: "2.1.0"}
	apiVnflcm     = api{name: "vnflcm", major: "v2", version: "2.14.0"}
)

func (a api) prefix() string { return "/" + a.name + "/" + a.major }

// Problem is a ProblemDetails (SOL 013 Table 6.3-1) carried as an error.
type Problem struct {
	Status int
	Title  string
	Detail string
}

func (p *Problem) Error() string { return fmt.Sprintf("HTTP %d: %s", p.Status, p.Detail) }

func problem(status int, format string, args ...any) *Problem {
	return &Problem{Status: status, Title: http.StatusText(status), Detail: fmt.Sprintf(format, args...)}
}

func badRequest(format string, args ...any) *Problem {
	return problem(http.StatusBadRequest, format, args...)
}

func notFound(format string, args ...any) *Problem {
	return problem(http.StatusNotFound, format, args...)
}

func conflict(format string, args ...any) *Problem {
	return problem(http.StatusConflict, format, args...)
}

func unprocessable(format string, args ...any) *Problem {
	return problem(http.StatusUnprocessableEntity, format, args...)
}

// problemDetails is the wire shape of Table 6.3-1.
type problemDetails struct {
	Type     string `json:"type,omitempty"`
	Title    string `json:"title,omitempty"`
	Status   int    `json:"status"`
	Detail   string `json:"detail"`
	Instance string `json:"instance,omitempty"`
}

func writeProblem(w http.ResponseWriter, r *http.Request, p *Problem) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(p.Status)
	_ = json.NewEncoder(w).Encode(problemDetails{Title: p.Title, Status: p.Status, Detail: p.Detail, Instance: r.URL.Path})
}

// writeError maps any error onto a ProblemDetails response.
func writeError(w http.ResponseWriter, r *http.Request, err error) {
	var p *Problem
	if errors.As(err, &p) {
		writeProblem(w, r, p)
		return
	}
	writeProblem(w, r, problem(http.StatusInternalServerError, "%v", err))
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// methodNotAllowed answers "405 Method Not Allowed" (clause 6.4) with the
// Allow header.
func methodNotAllowed(w http.ResponseWriter, r *http.Request, methods ...string) {
	w.Header().Set("Allow", strings.Join(methods, ", "))
	writeProblem(w, r, problem(http.StatusMethodNotAllowed, "method %s is not supported on %s", r.Method, r.URL.Path))
}

// checkVersion enforces clause 9.4 for one API: the Version header is
// mandatory and must name the supported MAJOR.MINOR.PATCH; an "impl"
// parameter is accepted. The response carries the used version.
func checkVersion(w http.ResponseWriter, r *http.Request, a api) *Problem {
	w.Header().Set(VersionHeader, a.version)
	raw := strings.TrimSpace(r.Header.Get(VersionHeader))
	if raw == "" {
		return badRequest("the %s request header is required (ETSI GS NFV-SOL 013 clause 9.4)", VersionHeader)
	}
	version, _, _ := strings.Cut(raw, ";")
	fields := strings.Split(strings.TrimSpace(version), ".")
	if len(fields) != 3 {
		return badRequest("%s header %q must be MAJOR.MINOR.PATCH", VersionHeader, raw)
	}
	for _, field := range fields {
		if _, err := strconv.ParseUint(field, 10, 32); err != nil {
			return badRequest("%s header %q must be MAJOR.MINOR.PATCH", VersionHeader, raw)
		}
	}
	if strings.TrimSpace(version) != a.version {
		return problem(http.StatusNotAcceptable, "API version %s is not supported; %s produces %s %s", version, a.name, a.major, a.version)
	}
	return nil
}

// apiVersionInformation is the ApiVersionInformation of Table 9.3.3.2-1
// (uriPrefix, apiVersions[{version, isDeprecated}]).
type apiVersionInformation struct {
	UriPrefix   string           `json:"uriPrefix"`
	ApiVersions []apiVersionItem `json:"apiVersions"`
}

type apiVersionItem struct {
	Version      string `json:"version"`
	IsDeprecated bool   `json:"isDeprecated"`
}

func (a api) versionInformation(apiRoot string) apiVersionInformation {
	return apiVersionInformation{UriPrefix: apiRoot + "/" + a.name, ApiVersions: []apiVersionItem{{Version: a.version}}}
}

// ───── Strict request bodies ─────────────────────────────────────────

// decodeBody reads one JSON document of the expected content type: unknown
// members rejected, body bounded, no trailing data.
func decodeBody(w http.ResponseWriter, r *http.Request, maxBytes int64, contentType string, out any) *Problem {
	if got, _, _ := strings.Cut(r.Header.Get("Content-Type"), ";"); strings.TrimSpace(got) != contentType {
		return problem(http.StatusUnsupportedMediaType, "Content-Type must be %s", contentType)
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return problem(http.StatusRequestEntityTooLarge, "request body exceeds %d bytes", maxBytes)
		}
		return badRequest("request body: %v", err)
	}
	if err := rejectDuplicateKeys(raw); err != nil {
		return badRequest("request body: %v", err)
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(out); err != nil {
		return badRequest("request body: %v", err)
	}
	if err := requireEOF(decoder); err != nil {
		return badRequest("request body: %v", err)
	}
	return nil
}

// ───── Attribute-based filtering (clause 5.2) ─────────────────────────

type filterOp string

const (
	opEq    filterOp = "eq"
	opNeq   filterOp = "neq"
	opGt    filterOp = "gt"
	opLt    filterOp = "lt"
	opGte   filterOp = "gte"
	opLte   filterOp = "lte"
	opIn    filterOp = "in"
	opNin   filterOp = "nin"
	opCont  filterOp = "cont"
	opNcont filterOp = "ncont"
)

// simpleFilter is one simpleFilterExpr: an operator, the attribute path
// and one or more comparison values.
type simpleFilter struct {
	op     filterOp
	attrs  []string
	values []string
}

// parseFilter parses the "filter" query parameter value.
func parseFilter(raw string) ([]simpleFilter, *Problem) {
	if raw == "" {
		return nil, nil
	}
	var out []simpleFilter
	rest := raw
	for rest != "" {
		if !strings.HasPrefix(rest, "(") {
			return nil, badRequest("filter: expected '(' at %q", rest)
		}
		end, err := closingParen(rest)
		if err != nil {
			return nil, badRequest("filter: %v", err)
		}
		expression, parseErr := parseSimpleFilter(rest[1:end])
		if parseErr != nil {
			return nil, badRequest("filter: %v", parseErr)
		}
		out = append(out, expression)
		rest = rest[end+1:]
		if rest == "" {
			break
		}
		if !strings.HasPrefix(rest, ";") {
			return nil, badRequest("filter: simple filter expressions must be joined by ';'")
		}
		rest = rest[1:]
		if rest == "" {
			return nil, badRequest("filter: trailing ';'")
		}
	}
	return out, nil
}

// closingParen finds the ')' matching the '(' at index 0, honouring
// single-quoted values.
func closingParen(s string) (int, error) {
	quoted := false
	for i := 1; i < len(s); i++ {
		switch s[i] {
		case '\'':
			quoted = !quoted
		case ')':
			if !quoted {
				return i, nil
			}
		}
	}
	return 0, errors.New("unterminated simple filter expression")
}

// parseSimpleFilter parses "op,attr[/attr]*,value[,value]*" honouring
// the single-quote rules for values.
func parseSimpleFilter(s string) (simpleFilter, error) {
	parts, err := splitFilterFields(s)
	if err != nil {
		return simpleFilter{}, err
	}
	if len(parts) < 3 {
		return simpleFilter{}, fmt.Errorf("%q needs an operator, an attribute name and a value", s)
	}
	op := filterOp(parts[0])
	switch op {
	case opEq, opNeq, opGt, opLt, opGte, opLte:
		if len(parts) != 3 {
			return simpleFilter{}, fmt.Errorf("operator %s takes exactly one value", op)
		}
	case opIn, opNin, opCont, opNcont:
	default:
		return simpleFilter{}, fmt.Errorf("operator %q is not one of eq, neq, gt, lt, gte, lte, in, nin, cont, ncont", parts[0])
	}
	var attrs []string
	for _, attr := range strings.Split(parts[1], "/") {
		if attr == "" {
			return simpleFilter{}, errors.New("empty attribute name")
		}
		attrs = append(attrs, unescapeAttrName(attr))
	}
	return simpleFilter{op: op, attrs: attrs, values: parts[2:]}, nil
}

// splitFilterFields splits on ',' outside single quotes; a quoted value
// has its quotes removed and ” unescaped.
func splitFilterFields(s string) ([]string, error) {
	var fields []string
	var current strings.Builder
	quoted, wasQuoted := false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\'' && quoted && i+1 < len(s) && s[i+1] == '\'':
			current.WriteByte('\'')
			i++
		case c == '\'':
			quoted = !quoted
			wasQuoted = true
		case c == ',' && !quoted:
			fields = append(fields, current.String())
			current.Reset()
			wasQuoted = false
		default:
			if wasQuoted && !quoted {
				return nil, fmt.Errorf("characters after a quoted value in %q", s)
			}
			current.WriteByte(c)
		}
	}
	if quoted {
		return nil, fmt.Errorf("unterminated quote in %q", s)
	}
	fields = append(fields, current.String())
	return fields, nil
}

// unescapeAttrName applies IETF RFC 6901 section 3 (~1 → /, ~0 → ~) and
// the SOL 013 additions (~a → ",", ~b → "@").
func unescapeAttrName(s string) string {
	replacer := strings.NewReplacer("~1", "/", "~a", ",", "~b", "@", "~0", "~")
	return replacer.Replace(s)
}

// matchFilter evaluates every simple filter expression (AND) against the
// JSON representation of one resource.
func matchFilter(representation any, filters []simpleFilter) (bool, *Problem) {
	if len(filters) == 0 {
		return true, nil
	}
	return matchExpressions(representation, filters, 0)
}

// matchExpressions groups the expressions by their attribute at depth and
// descends; an array at an attribute prefix matches when one element
// satisfies every expression sharing that prefix (clause 5.2.2).
func matchExpressions(node any, filters []simpleFilter, depth int) (bool, *Problem) {
	groups := map[string][]simpleFilter{}
	var order []string
	for _, filter := range filters {
		name := filter.attrs[depth]
		if _, seen := groups[name]; !seen {
			order = append(order, name)
		}
		groups[name] = append(groups[name], filter)
	}
	object, ok := node.(map[string]any)
	if !ok {
		return false, nil
	}
	for _, name := range order {
		group := groups[name]
		var child any
		var present bool
		if name == "@key" {
			keys := make([]any, 0, len(object))
			for key := range object {
				keys = append(keys, key)
			}
			child, present = keys, true
		} else {
			child, present = object[name]
		}
		if !present {
			return false, nil
		}
		var leaves, deeper []simpleFilter
		for _, filter := range group {
			if len(filter.attrs) == depth+1 {
				leaves = append(leaves, filter)
			} else {
				deeper = append(deeper, filter)
			}
		}
		for _, leaf := range leaves {
			matched, err := matchLeaf(child, leaf)
			if err != nil {
				return false, err
			}
			if !matched {
				return false, nil
			}
		}
		if len(deeper) == 0 {
			continue
		}
		switch typed := child.(type) {
		case []any:
			anyMatch := false
			for _, element := range typed {
				matched, err := matchExpressions(element, deeper, depth+1)
				if err != nil {
					return false, err
				}
				if matched {
					anyMatch = true
					break
				}
			}
			if !anyMatch {
				return false, nil
			}
		case map[string]any:
			matched, err := matchExpressions(typed, deeper, depth+1)
			if err != nil {
				return false, err
			}
			if !matched {
				return false, nil
			}
		default:
			return false, nil
		}
	}
	return true, nil
}

// matchLeaf compares a leaf attribute, which must be scalar or an array of
// scalars (a structured leaf is a 400), against the expression.
func matchLeaf(value any, filter simpleFilter) (bool, *Problem) {
	attribute := strings.Join(filter.attrs, "/")
	switch typed := value.(type) {
	case map[string]any:
		return false, badRequest("filter: attribute %s is structured; the leaf attribute must be scalar", attribute)
	case []any:
		scalars := make([]any, 0, len(typed))
		for _, element := range typed {
			if _, structured := element.(map[string]any); structured {
				return false, badRequest("filter: attribute %s is an array of structures; the leaf attribute must be scalar", attribute)
			}
			if _, nested := element.([]any); nested {
				return false, badRequest("filter: attribute %s is a nested array", attribute)
			}
			scalars = append(scalars, element)
		}
		positive := filter
		negative := false
		switch filter.op {
		case opNeq:
			positive.op, negative = opEq, true
		case opNin:
			positive.op, negative = opIn, true
		case opNcont:
			positive.op, negative = opCont, true
		}
		anyMatch := false
		for _, scalar := range scalars {
			matched, err := compareScalar(scalar, positive)
			if err != nil {
				return false, err
			}
			if matched {
				anyMatch = true
				break
			}
		}
		if negative {
			return !anyMatch, nil
		}
		return anyMatch, nil
	default:
		return compareScalar(value, filter)
	}
}

func compareScalar(value any, filter simpleFilter) (bool, *Problem) {
	attribute := strings.Join(filter.attrs, "/")
	switch filter.op {
	case opEq, opNeq:
		equal, err := scalarEquals(value, filter.values[0], attribute)
		if err != nil {
			return false, err
		}
		if filter.op == opNeq {
			return !equal, nil
		}
		return equal, nil
	case opIn, opNin:
		found := false
		for _, candidate := range filter.values {
			equal, err := scalarEquals(value, candidate, attribute)
			if err != nil {
				return false, err
			}
			if equal {
				found = true
				break
			}
		}
		if filter.op == opNin {
			return !found, nil
		}
		return found, nil
	case opCont, opNcont:
		text, ok := value.(string)
		if !ok {
			return false, badRequest("filter: operator %s applies to String attributes; %s is not one", filter.op, attribute)
		}
		found := false
		for _, candidate := range filter.values {
			if strings.Contains(text, candidate) {
				found = true
				break
			}
		}
		if filter.op == opNcont {
			return !found, nil
		}
		return found, nil
	default:
		order, err := scalarCompare(value, filter.values[0], attribute)
		if err != nil {
			return false, err
		}
		switch filter.op {
		case opGt:
			return order > 0, nil
		case opGte:
			return order >= 0, nil
		case opLt:
			return order < 0, nil
		default:
			return order <= 0, nil
		}
	}
}

// scalarEquals compares by the attribute's JSON type: the value is
// formatted like the representation (Booleans and Numbers per RFC 8259,
// Strings verbatim).
func scalarEquals(value any, candidate, attribute string) (bool, *Problem) {
	switch typed := value.(type) {
	case string:
		return typed == candidate, nil
	case bool:
		parsed, err := strconv.ParseBool(candidate)
		if err != nil {
			return false, badRequest("filter: %s is a Boolean; %q is not", attribute, candidate)
		}
		return typed == parsed, nil
	case float64:
		parsed, err := strconv.ParseFloat(candidate, 64)
		if err != nil {
			return false, badRequest("filter: %s is a Number; %q is not", attribute, candidate)
		}
		return typed == parsed, nil
	case nil:
		return false, nil
	}
	return false, badRequest("filter: attribute %s has an unsupported type", attribute)
}

// scalarCompare orders Strings, Numbers and DateTimes (RFC 3339) for
// gt/gte/lt/lte; Booleans do not order (Table 5.2.2-2).
func scalarCompare(value any, candidate, attribute string) (int, *Problem) {
	switch typed := value.(type) {
	case string:
		if left, err := time.Parse(time.RFC3339Nano, typed); err == nil {
			right, err := time.Parse(time.RFC3339Nano, candidate)
			if err != nil {
				return 0, badRequest("filter: %s is a DateTime; %q is not RFC 3339", attribute, candidate)
			}
			return left.Compare(right), nil
		}
		return strings.Compare(typed, candidate), nil
	case float64:
		parsed, err := strconv.ParseFloat(candidate, 64)
		if err != nil {
			return 0, badRequest("filter: %s is a Number; %q is not", attribute, candidate)
		}
		switch {
		case typed < parsed:
			return -1, nil
		case typed > parsed:
			return 1, nil
		}
		return 0, nil
	case bool:
		return 0, badRequest("filter: ordering operators do not apply to the Boolean attribute %s", attribute)
	}
	return 0, badRequest("filter: attribute %s has an unsupported type", attribute)
}

// ───── Attribute selectors (clause 5.3) ──────────────────────────────

type selector struct {
	allFields      bool
	fields         []string
	excludeFields  []string
	excludeDefault bool
}

// parseSelector reads the selector parameters and rejects combinations
// outside Table 5.3.2.2-1.
func parseSelector(query url.Values) (selector, *Problem) {
	var s selector
	_, s.allFields = query["all_fields"]
	_, s.excludeDefault = query["exclude_default"]
	if raw, ok := query["fields"]; ok {
		s.fields = strings.Split(raw[0], ",")
	}
	if raw, ok := query["exclude_fields"]; ok {
		s.excludeFields = strings.Split(raw[0], ",")
	}
	count := 0
	for _, present := range []bool{s.allFields, s.fields != nil, s.excludeFields != nil} {
		if present {
			count++
		}
	}
	if count > 1 || (s.excludeDefault && (s.allFields || s.excludeFields != nil)) {
		return selector{}, badRequest("attribute selectors: only the combinations of ETSI GS NFV-SOL 013 Table 5.3.2.2-1 are valid")
	}
	for i, name := range append(append([]string(nil), s.fields...), s.excludeFields...) {
		if strings.TrimSpace(name) == "" {
			return selector{}, badRequest("attribute selectors: empty attribute name at position %d", i)
		}
	}
	for i := range s.fields {
		s.fields[i] = unescapeSelectorName(s.fields[i])
	}
	for i := range s.excludeFields {
		s.excludeFields[i] = unescapeSelectorName(s.excludeFields[i])
	}
	return s, nil
}

func unescapeSelectorName(s string) string {
	return strings.NewReplacer("~1", "/", "~a", ",", "~0", "~").Replace(s)
}

// apply removes complex attributes from one representation per Table
// 5.3.2.2-1. complexAttributes are the omittable complex attributes of the
// resource (lower cardinality bound zero, not conditionally mandatory);
// defaultExclude is the resource's default exclude set.
func (s selector) apply(representation map[string]any, complexAttributes, defaultExclude []string) (map[string]any, *Problem) {
	eligible := map[string]bool{}
	for _, name := range complexAttributes {
		eligible[name] = true
	}
	for _, name := range append(append([]string(nil), s.fields...), s.excludeFields...) {
		if !eligible[name] {
			return nil, badRequest("attribute selectors: %q is not an omittable complex attribute of this resource", name)
		}
	}
	remove := map[string]bool{}
	switch {
	case s.allFields:
	case s.fields != nil && !s.excludeDefault:
		for name := range eligible {
			remove[name] = true
		}
		for _, name := range s.fields {
			delete(remove, name)
		}
	case s.fields != nil && s.excludeDefault:
		for _, name := range defaultExclude {
			remove[name] = true
		}
		for _, name := range s.fields {
			delete(remove, name)
		}
	case s.excludeFields != nil:
		for _, name := range s.excludeFields {
			remove[name] = true
		}
	default:
		for _, name := range defaultExclude {
			remove[name] = true
		}
	}
	for name := range remove {
		deletePath(representation, strings.Split(name, "/"))
	}
	return representation, nil
}

func deletePath(object map[string]any, path []string) {
	if len(path) == 1 {
		delete(object, path[0])
		return
	}
	switch child := object[path[0]].(type) {
	case map[string]any:
		deletePath(child, path[1:])
	case []any:
		for _, element := range child {
			if nested, ok := element.(map[string]any); ok {
				deletePath(nested, path[1:])
			}
		}
	}
}

// ───── Container queries ──────────────────────────────────────────────

// listQuery is the combined handling of a GET on a container resource:
// filter, the large-result bound of clause 5.4.2.2, and selectors.
type listQuery struct {
	filters  []simpleFilter
	selector selector
	// selectorsSupported is false for resources whose GET declares no
	// attribute selectors (the O2ims container resources declare filter
	// only); their representations are returned whole.
}

func parseListQuery(query url.Values, selectorsSupported bool) (listQuery, *Problem) {
	var out listQuery
	for name := range query {
		switch name {
		case "filter", "nextpage_opaque_marker":
		case "all_fields", "fields", "exclude_fields", "exclude_default":
			if !selectorsSupported {
				return listQuery{}, badRequest("query parameter %q is not supported on this resource", name)
			}
		default:
			return listQuery{}, badRequest("query parameter %q is not supported on this resource", name)
		}
	}
	filters, err := parseFilter(query.Get("filter"))
	if err != nil {
		return listQuery{}, err
	}
	out.filters = filters
	if selectorsSupported {
		selector, err := parseSelector(query)
		if err != nil {
			return listQuery{}, err
		}
		out.selector = selector
	}
	return out, nil
}

// representations converts typed resources to their JSON representation.
func representation(value any) (map[string]any, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := json.Unmarshal(encoded, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// run applies the query to the resources of a container and bounds the
// result; the caller supplies the resource's omittable complex attributes
// and default exclude set.
func (q listQuery) run(resources []any, bound int, complexAttributes, defaultExclude []string) ([]map[string]any, *Problem) {
	out := make([]map[string]any, 0, len(resources))
	for _, resource := range resources {
		rep, err := representation(resource)
		if err != nil {
			return nil, problem(http.StatusInternalServerError, "%v", err)
		}
		matched, problemErr := matchFilter(rep, q.filters)
		if problemErr != nil {
			return nil, problemErr
		}
		if !matched {
			continue
		}
		if len(out) == bound {
			return nil, badRequest("the query result exceeds %d entries; use a more restrictive attribute-based filter (ETSI GS NFV-SOL 013 clause 5.4.2.2)", bound)
		}
		selected, problemErr := q.selector.apply(rep, complexAttributes, defaultExclude)
		if problemErr != nil {
			return nil, problemErr
		}
		out = append(out, selected)
	}
	return out, nil
}
