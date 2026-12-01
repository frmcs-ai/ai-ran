// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package o1

import (
	"bytes"
	"encoding/xml"
	"strings"
)

// rpcErrorSummary deliberately excludes error-message, error-info, paths and
// echoed configuration. Those can contain credentials or subscriber values.
// Only bounded NETCONF classification tokens are safe for ordinary logs.
func rpcErrorSummary(reply []byte) string {
	var doc struct {
		XMLName xml.Name `xml:"rpc-reply"`
		Errors  []struct {
			Tag      string `xml:"error-tag"`
			Type     string `xml:"error-type"`
			Severity string `xml:"error-severity"`
		} `xml:"rpc-error"`
	}
	if err := xml.NewDecoder(bytes.NewReader(reply)).Decode(&doc); err != nil {
		return "rpc-error-classification=unavailable"
	}
	var fields []string
	for _, e := range doc.Errors {
		// Fixed classification vocabulary, never arbitrary remote error text.
		switch e.Tag {
		case "in-use", "invalid-value", "too-big", "missing-attribute", "bad-attribute", "unknown-attribute", "missing-element", "bad-element", "unknown-element", "unknown-namespace", "access-denied", "lock-denied", "resource-denied", "rollback-failed", "data-exists", "data-missing", "operation-not-supported", "operation-failed", "partial-operation", "malformed-message":
			fields = append(fields, "error-tag="+e.Tag)
		}
		switch e.Type {
		case "transport", "rpc", "protocol", "application":
			fields = append(fields, "error-type="+e.Type)
		}
		switch e.Severity {
		case "error", "warning":
			fields = append(fields, "error-severity="+e.Severity)
		}
	}
	if len(fields) == 0 {
		return "rpc-error-classification=unavailable"
	}
	return strings.Join(fields, " ")
}
