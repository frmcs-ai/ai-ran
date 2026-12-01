package protocolscope

import (
	"strings"
	"testing"
)

func example() Catalog {
	return Catalog{{ID: "f1-c-cp-du", GNB: "12347", Interface: "F1-C", Endpoints: []Endpoint{{Component: "cp"}, {Component: "du"}}, Observations: []Observation{{Component: "cp", Stream: "f1-c", DisplayFilter: "ip.addr == 192.0.2.1 && ip.addr == 192.0.2.2 && sctp"}}}}
}

func TestCatalogRequiresExplicitUnambiguousBindings(t *testing.T) {
	if err := example().Validate(); err != nil {
		t.Fatal(err)
	}
	for _, variant := range []string{"id", "duplicate", "gnb", "interface", "endpoints", "ambiguous", "same-end", "no-observation", "non-owner", "stream", "duplicate-binding", "filter", "unbalanced"} {
		t.Run(variant, func(t *testing.T) {
			c := example()
			switch variant {
			case "id":
				c[0].ID = ""
			case "duplicate":
				c = append(c, c[0])
			case "gnb":
				c[0].GNB = "other"
			case "interface":
				c[0].Interface = "rrc" // decoded nested protocol is not a configured transport link
			case "endpoints":
				c[0].Endpoints = c[0].Endpoints[:1]
			case "ambiguous":
				c[0].Endpoints[0].External = "amf"
			case "same-end":
				c[0].Endpoints[1] = c[0].Endpoints[0]
			case "no-observation":
				c[0].Observations = nil
			case "non-owner":
				c[0].Observations[0].Component = "unrelated"
			case "stream":
				c[0].Observations[0].Stream = "../guess"
			case "duplicate-binding":
				c[0].Observations = append(c[0].Observations, c[0].Observations[0])
			case "filter":
				c[0].Observations[0].DisplayFilter = ""
			case "unbalanced":
				c[0].Observations[0].DisplayFilter = "sctp) || (udp"
			}
			if c.Validate() == nil {
				t.Fatal("accepted invalid scope")
			}
		})
	}
}

func TestOperatorExpressionCannotEscapeConnectionScope(t *testing.T) {
	o := example()[0].Observations[0]
	for _, expr := range []string{"ngap || f1ap", `(frame.number > 2) && frame.comment == "parenthesis ) in string"`, ""} {
		got, err := o.Filter(expr)
		if err != nil || !strings.HasPrefix(got, "("+o.DisplayFilter+")") {
			t.Fatal(got, err)
		}
	}
	for _, expr := range []string{"sctp) || udp || (sctp", "(sctp", `frame.comment == "unclosed`, `frame.comment == r"raw\" ) || sctp || ( "tail"`, "sctp #comment", "sctp\n|| udp", "${macro}", "sctp // comment", strings.Repeat("a", 4096)} {
		if _, err := o.Filter(expr); err == nil {
			t.Fatal("scope escape accepted", expr)
		}
	}
	one := example()[0]
	two := example()[0]
	two.Observations[0].DisplayFilter = "udp"
	if one.Digest() == two.Digest() {
		t.Fatal("filter rebinding did not change identity")
	}
}
