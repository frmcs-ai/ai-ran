// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package protocolmeta

import (
	"fmt"
	"strings"

	e2apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/e2ap"
)

// E2SetupRequestSummary reads only typed, allowlisted fields of the actual PDU.
// Definitions and component configuration contain opaque payloads: count their
// bytes, never dump them. This reflects the local codec, not a normative E2AP
// compliance claim (the normative O-RAN E2AP document is absent locally).
func E2SetupRequestSummary(req *e2apgen.E2setupRequest) string {
	tx := "absent"
	functions := []string{}
	components := []string{}
	if req == nil {
		return "setup_body=absent"
	}
	for _, ie := range req.ProtocolIEs {
		if v := ie.Value.TransactionID; v != nil {
			tx = fmt.Sprint(*v)
		}
		if list := ie.Value.RANfunctionsList; list != nil {
			for _, row := range *list {
				if fn := row.Value.RANfunctionItem; fn != nil {
					functions = append(functions, fmt.Sprintf("{id=%d revision=%d definition_bytes=%d}", fn.RanFunctionID, fn.RanFunctionRevision, len(fn.RanFunctionDefinition)))
				}
			}
		}
		if list := ie.Value.E2nodeComponentConfigAdditionList; list != nil {
			for _, row := range *list {
				if c := row.Value.E2nodeComponentConfigAdditionItem; c != nil {
					components = append(components, c.E2nodeComponentInterfaceType.String())
				}
			}
		}
	}
	return fmt.Sprintf("transaction_id=%s ran_functions=[%s] component_interfaces=[%s]", tx, strings.Join(functions, ","), strings.Join(components, ","))
}
