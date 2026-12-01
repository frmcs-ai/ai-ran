// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package a1td carries the JSON schemas of O-RAN.WG2.TS.A1TD as extracted
// from the specification (see MANIFEST.json for the source digest): the
// common data types schema, the generic policy status object schema, and
// the policy schema of every A1 policy type and the job schemas of every
// EI type the document defines. An A1-P Producer serves the schemas of the
// policy types it supports and validates policies against them; an A1-EI
// Producer does the same for EI job definitions.
package a1td

import (
	"embed"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

//go:embed *.json
var files embed.FS

// Manifest is the extraction record written next to the schemas.
type Manifest struct {
	Source  string            `json:"source"`
	SHA256  string            `json:"sha256"`
	Schemas map[string]string `json:"schemas"` // file stem -> $id
}

// ReadManifest returns the extraction manifest.
func ReadManifest() (Manifest, error) {
	var m Manifest
	raw, err := files.ReadFile("MANIFEST.json")
	if err != nil {
		return m, err
	}
	return m, json.Unmarshal(raw, &m)
}

// Schema returns the JSON text of one schema by file stem, e.g.
// "ORAN_QoSTarget_6.0.1.policy", "PolicyStatusObject" or "common_3.0.1".
func Schema(stem string) ([]byte, error) {
	raw, err := files.ReadFile(stem + ".json")
	if err != nil {
		return nil, fmt.Errorf("a1td: no schema %q", stem)
	}
	return raw, nil
}

// PolicySchema returns the policy schema of a policy type identifier as
// defined in A1TD clause 7.2 (e.g. "ORAN_QoSTarget_6.0.1").
func PolicySchema(policyTypeID string) ([]byte, error) {
	return Schema(policyTypeID + ".policy")
}

// PolicyStatusSchema returns the policy status schema of a policy type:
// the type's own (A1TD clause 7.2.N.3.2) when it defines one, otherwise
// the generic policy status object schema of clause 7.1.2.2, which the
// type clauses of the document designate.
func PolicyStatusSchema(policyTypeID string) ([]byte, error) {
	if raw, err := Schema(policyTypeID + ".status"); err == nil {
		return raw, nil
	}
	return Schema("PolicyStatusObject")
}

// EIJobStatusSchema returns the EI job status schema of an EI type: the
// type's own (A1TD clause 9.2.N.3.3) when it defines one, otherwise the
// generic EI job status object schema of clause 9.1.2.1.
func EIJobStatusSchema(eiTypeID string) ([]byte, error) {
	if raw, err := Schema(eiTypeID + ".eijobstatus"); err == nil {
		return raw, nil
	}
	return Schema("EiJobStatusObject")
}

// CommonSchema returns the common data types schema (A1TD clause 6.3)
// and its $id, which the type schemas reference.
func CommonSchema() (id string, raw []byte, err error) {
	m, err := ReadManifest()
	if err != nil {
		return "", nil, err
	}
	for stem, sid := range m.Schemas {
		if strings.HasPrefix(stem, "common_") {
			raw, err := Schema(stem)
			return sid, raw, err
		}
	}
	return "", nil, fmt.Errorf("a1td: no common data types schema in the manifest")
}

// PolicyTypeIDs lists the policy type identifiers the document defines.
func PolicyTypeIDs() []string {
	m, err := ReadManifest()
	if err != nil {
		return nil
	}
	var ids []string
	for stem := range m.Schemas {
		if strings.HasSuffix(stem, ".policy") {
			ids = append(ids, strings.TrimSuffix(stem, ".policy"))
		}
	}
	sort.Strings(ids)
	return ids
}

// EITypeIDs lists the EI type identifiers the document defines.
func EITypeIDs() []string {
	m, err := ReadManifest()
	if err != nil {
		return nil
	}
	var ids []string
	for stem := range m.Schemas {
		if strings.HasSuffix(stem, ".eijobdefinition") {
			ids = append(ids, strings.TrimSuffix(stem, ".eijobdefinition"))
		}
	}
	sort.Strings(ids)
	return ids
}

// EISchemas returns the four job schemas of an EI type identifier as
// defined in A1TD clause 9.2 (definition, constraints, status, result).
func EISchemas(eiTypeID string) (definition, constraints, status, result []byte, err error) {
	if definition, err = Schema(eiTypeID + ".eijobdefinition"); err != nil {
		return
	}
	if constraints, err = Schema(eiTypeID + ".eijobconstraints"); err != nil {
		return
	}
	if status, err = EIJobStatusSchema(eiTypeID); err != nil {
		return
	}
	result, err = Schema(eiTypeID + ".eijobresult")
	return
}
