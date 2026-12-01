// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e2ap

import (
	"testing"

	e2apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/e2ap"
	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"
)

func TestHandleE2RemovalRequest_RoundTrip(t *testing.T) {
	pdu := &e2apgen.E2RemovalRequest{}
	enc, err := EncodePDU(PresentInitiatingMessage, int64(e2apgen.IdE2removal), CriticalityReject, pdu)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	dec, err := DecodePDU(enc)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	mgr := &Manager{log: logpkg.Discard()}
	if err := mgr.HandleE2RemovalRequest(0, dec.Body); err != nil {
		t.Errorf("HandleE2RemovalRequest: %v", err)
	}
}
