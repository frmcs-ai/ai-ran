// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
// Package protocolscope owns configured investigation scopes, not transport
// associations or packet correlation. Contract: docs/protocol-traces.md.
package protocolscope

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/mmt/mmt-studio-gnb/smo/internal/topology"
)

type Endpoint struct {
	Component string `yaml:"component" json:"component,omitempty"`
	External  string `yaml:"external" json:"external,omitempty"`
}

func (e Endpoint) Name() string {
	if e.Component != "" {
		return e.Component
	}
	return e.External
}

type Observation struct {
	Component     string `yaml:"component" json:"component"`
	Stream        string `yaml:"stream" json:"stream"`
	DisplayFilter string `yaml:"display_filter" json:"display_filter"`
}

type Connection struct {
	ID                string        `yaml:"id" json:"id"`
	GNB               string        `yaml:"gnb_id" json:"gnb_id"`
	Interface         string        `yaml:"interface" json:"interface"`
	Endpoints         []Endpoint    `yaml:"endpoints" json:"endpoints"`
	Observations      []Observation `yaml:"observations" json:"observations"`
	UnavailableReason string        `yaml:"unavailable_reason" json:"unavailable_reason,omitempty"`
}

type Catalog []Connection

var identifier = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)
var gnbID = regexp.MustCompile(`^[0-9]+$`)

func (c Catalog) Validate() error {
	seen := map[string]bool{}
	for _, link := range c {
		if !identifier.MatchString(link.ID) || seen[link.ID] || !gnbID.MatchString(link.GNB) {
			return fmt.Errorf("invalid or duplicate protocol connection identity %q", link.ID)
		}
		seen[link.ID] = true
		switch link.Interface {
		case "F1-C", "F1-U", "E1", "NG-C", "N3", "E2", "nFAPI-P5", "nFAPI-P7":
		default:
			return fmt.Errorf("connection %s: unsupported interface %q", link.ID, link.Interface)
		}
		if len(link.Endpoints) != 2 || (len(link.Observations) == 0) == (strings.TrimSpace(link.UnavailableReason) == "") {
			return fmt.Errorf("connection %s requires two endpoints and either explicit observations or an unavailable_reason", link.ID)
		}
		endpoints := map[string]bool{}
		for _, endpoint := range link.Endpoints {
			if (endpoint.Component == "") == (endpoint.External == "") || !identifier.MatchString(endpoint.Name()) || endpoints[endpoint.Name()] {
				return fmt.Errorf("connection %s: ambiguous endpoint", link.ID)
			}
			endpoints[endpoint.Name()] = true
		}
		bindings := map[string]bool{}
		for _, observation := range link.Observations {
			key := observation.Component + "/" + observation.Stream
			owned := false
			for _, endpoint := range link.Endpoints {
				owned = owned || (endpoint.Component != "" && endpoint.Component == observation.Component)
			}
			if !owned || !identifier.MatchString(observation.Stream) || bindings[key] {
				return fmt.Errorf("connection %s: invalid, duplicated or non-endpoint observation %s", link.ID, key)
			}
			bindings[key] = true
			if strings.TrimSpace(observation.DisplayFilter) == "" || len(observation.DisplayFilter) > 4096 || strings.ContainsAny(observation.DisplayFilter, "\x00\r\n") {
				return fmt.Errorf("connection %s: explicit bounded display_filter required", link.ID)
			}
			if err := balancedExpression(observation.DisplayFilter); err != nil {
				return fmt.Errorf("connection %s: %w", link.ID, err)
			}
		}
	}
	return nil
}

// Resolve validates configured endpoints against canonical ownership on each
// access. A deleted/rebound endpoint cannot silently become a different peer.
func (c Connection) Resolve(doc topology.Document) error {
	if err := doc.Validate(); err != nil {
		return err
	}
	var gnb *topology.GNB
	for i := range doc.GNBs {
		if doc.GNBs[i].ID == c.GNB {
			gnb = &doc.GNBs[i]
			break
		}
	}
	if gnb == nil {
		return fmt.Errorf("connection %s: gNB no longer registered", c.ID)
	}
	roles := map[topology.Role]int{}
	external := 0
	for _, endpoint := range c.Endpoints {
		if endpoint.External != "" {
			external++
			continue
		}
		owned := endpoint.Component == gnb.CUCPComponent
		for _, list := range [][]string{gnb.CUUPComponents, gnb.DUComponents, gnb.RICComponents} {
			for _, id := range list {
				owned = owned || id == endpoint.Component
			}
		}
		if !owned {
			return fmt.Errorf("connection %s: endpoint %s is not related to gNB %s", c.ID, endpoint.Component, c.GNB)
		}
		for _, component := range doc.Components {
			if component.ID == endpoint.Component {
				roles[component.Role]++
			}
		}
	}
	valid := false
	switch c.Interface {
	case "F1-C":
		valid = roles[topology.RoleOCUCP] == 1 && roles[topology.RoleODU] == 1
	case "F1-U":
		valid = roles[topology.RoleOCUUP] == 1 && roles[topology.RoleODU] == 1
	case "E1":
		valid = roles[topology.RoleOCUCP] == 1 && roles[topology.RoleOCUUP] == 1
	case "NG-C":
		valid = roles[topology.RoleOCUCP] == 1 && external == 1
	case "N3":
		valid = roles[topology.RoleOCUUP] == 1 && external == 1
	case "E2":
		valid = roles[topology.RoleRIC] == 1 && roles[topology.RoleOCUCP]+roles[topology.RoleOCUUP]+roles[topology.RoleODU] == 1
	case "nFAPI-P5", "nFAPI-P7":
		valid = roles[topology.RoleODU] == 1 && external == 1
	}
	if !valid {
		return fmt.Errorf("connection %s: endpoint roles do not match %s", c.ID, c.Interface)
	}
	return nil
}

func (c Connection) Label() string {
	return c.Interface + " · " + c.Endpoints[0].Name() + " ↔ " + c.Endpoints[1].Name()
}

func (c Connection) Digest() string {
	raw, _ := json.Marshal(c)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func (c Connection) Binding(component, stream string) (Observation, bool) {
	for _, o := range c.Observations {
		if o.Component == component && o.Stream == stream {
			return o, true
		}
	}
	return Observation{}, false
}

// The operator expression can only narrow the configured scope, never replace
// it. tshark receives one argument, without shell evaluation.
func (o Observation) Filter(operator string) (string, error) {
	if err := balancedExpression(operator); err != nil {
		return "", err
	}
	filter := "(" + o.DisplayFilter + ")"
	if strings.TrimSpace(operator) != "" {
		filter += " && (" + operator + ")"
	}
	if len(filter) > 4096 {
		return "", fmt.Errorf("combined connection/display filter exceeds 4096 bytes")
	}
	return filter, nil
}

// This is a containment check, not a second Wireshark grammar. It prevents an
// operator expression from closing the server's surrounding scope parentheses.
// tshark remains responsible for full syntax/type checking; failure is visible.
func balancedExpression(value string) error {
	depth := 0
	var quote rune
	escaped := false
	for i, r := range value {
		if r < 32 || r == 127 {
			return fmt.Errorf("display expression contains control characters")
		}
		if quote != 0 {
			if escaped {
				escaped = false
				continue
			}
			if r == '\\' {
				escaped = true
				continue
			}
			if r == quote {
				quote = 0
			}
			continue
		}
		switch r {
		case '\'', '"':
			if i > 0 && (value[i-1] == 'r' || value[i-1] == 'R') {
				return fmt.Errorf("raw display strings are not supported in connection scopes; use ordinary quoted strings")
			}
			quote = r
		case '(':
			depth++
		case ')':
			depth--
			if depth < 0 {
				return fmt.Errorf("display expression escapes its scope")
			}
		case '#', '\\', '$', '/':
			return fmt.Errorf("comments, macros and escapes outside quoted display values are not supported in connection scopes")
		}
	}
	if depth != 0 || quote != 0 {
		return fmt.Errorf("display expression has unbalanced parentheses or quotes")
	}
	return nil
}
