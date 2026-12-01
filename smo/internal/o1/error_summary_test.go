// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package o1

import (
	"strings"
	"testing"
)

func TestRPCErrorSummaryDoesNotExposeEchoedSecrets(t *testing.T) {
	got := rpcErrorSummary([]byte(`<rpc-reply><rpc-error><error-type>application</error-type><error-tag>invalid-value</error-tag><error-severity>error</error-severity><error-message>password=SECRET</error-message><error-info><key>SECRET</key></error-info><error-path>/user[password='SECRET']</error-path></rpc-error></rpc-reply>`))
	if strings.Contains(got, "SECRET") || !strings.Contains(got, "error-tag=invalid-value") || !strings.Contains(got, "error-type=application") {
		t.Fatal(got)
	}
	if got := rpcErrorSummary([]byte(`<rpc-error><error-tag>SECRET 123</error-tag></rpc-error>`)); strings.Contains(got, "SECRET") {
		t.Fatal(got)
	}
}

func TestRPCErrorSummaryIgnoresNestedAndUnknownClassification(t *testing.T) {
	for _, raw := range []string{
		`<rpc-reply><rpc-error><error-info><error-tag>access-denied</error-tag></error-info><error-message><error-type>application</error-type></error-message></rpc-error></rpc-reply>`,
		`<rpc-reply><rpc-error><error-tag>private-secret</error-tag><error-type>private-secret</error-type></rpc-error></rpc-reply>`,
		`<not-a-reply><rpc-error><error-tag>access-denied</error-tag></rpc-error></not-a-reply>`,
	} {
		if got := rpcErrorSummary([]byte(raw)); got != "rpc-error-classification=unavailable" {
			t.Fatal(got)
		}
	}
}
