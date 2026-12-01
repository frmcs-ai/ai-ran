package runobs

import (
	"reflect"
	"testing"
)

func TestPolicySuggestionsOnlyFromExplicitFixtureFields(t *testing.T) {
	m := &Manager{cfg: CaptureConfig{Streams: []Stream{{Name: "ngap", Coverage: "NGAP", ValidationFixtures: []DecoderFixture{{ExpectedFields: map[string][]string{"f1ap.procedureCode": {"1"}, "nr-rrc.rrcSetupRequest_element": {"1"}}}}}, {Name: "e1ap"}}}}
	view := m.Policy()
	if !reflect.DeepEqual(view.Streams[0].DisplayProtocols, []string{"f1ap", "nr-rrc"}) {
		t.Fatal(view.Streams[0].DisplayProtocols)
	}
	if len(view.Streams[1].DisplayProtocols) != 0 {
		t.Fatal("inferred suggestions from stream name")
	}
}
