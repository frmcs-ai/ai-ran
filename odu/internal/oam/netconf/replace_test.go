// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package netconf

import (
	"strings"
	"testing"
)

// TestEditCandidateRejectsScalarOverwrite documents the strict-merge
// semantic: when the candidate already carries a scalar value, the
// default merge refuses an incoming different value. This is the
// behavior the SMO intent reconciler used to trip on before
// EditCandidateReplace landed.
func TestEditCandidateRejectsScalarOverwrite(t *testing.T) {
	d := newSeededTestDatastore()
	payload := `{
  "_3gpp-common-managed-element:ManagedElement": [
    {
      "id": "odu1",
      "_3gpp-nr-nrm-gnbdufunction:GNBDUFunction": [
        {
          "id": "1",
          "_3gpp-nr-nrm-gnbdufunction:attributes": {
            "userLabel": "edited"
          }
        }
      ]
    }
  ]
}`
	err := d.EditCandidate([]byte(payload))
	if err == nil {
		t.Fatal("merge should reject scalar overwrite, but got no error")
	}
	if !strings.Contains(err.Error(), "merge") {
		t.Errorf("error doesn't mention merge: %v", err)
	}
}

// TestEditCandidateReplaceOverwritesScalar confirms the replace
// variant accepts the same payload and the new value is observable
// after Commit.
func TestEditCandidateReplaceOverwritesScalar(t *testing.T) {
	d := newSeededTestDatastore()
	payload := `{
  "_3gpp-common-managed-element:ManagedElement": [
    {
      "id": "odu1",
      "_3gpp-nr-nrm-gnbdufunction:GNBDUFunction": [
        {
          "id": "1",
          "_3gpp-nr-nrm-gnbdufunction:attributes": {
            "userLabel": "edited-by-intent"
          }
        }
      ]
    }
  ]
}`
	if err := d.EditCandidateReplace([]byte(payload)); err != nil {
		t.Fatalf("EditCandidateReplace: %v", err)
	}
	if err := d.Commit(); err != nil {
		t.Fatalf("Commit: %v", err)
	}
	got, err := d.SerializeRunning()
	if err != nil {
		t.Fatalf("SerializeRunning: %v", err)
	}
	if !strings.Contains(got, "edited-by-intent") {
		t.Errorf("replace didn't take effect:\n%s", got)
	}
	if strings.Contains(got, "O-DU #1 (mmt-studio-gnb)") {
		t.Errorf("old seeded userLabel survived replace:\n%s", got)
	}
}

// TestExtractDefaultOperation parses the RFC 6241 envelope.
func TestExtractDefaultOperation(t *testing.T) {
	cases := []struct {
		body string
		want string
	}{
		{`<edit-config><target><candidate/></target><default-operation>replace</default-operation><config>{}</config></edit-config>`, "replace"},
		{`<edit-config><target><candidate/></target><default-operation>merge</default-operation><config>{}</config></edit-config>`, "merge"},
		{`<edit-config><target><candidate/></target><config>{}</config></edit-config>`, ""},
	}
	for i, c := range cases {
		if got := extractDefaultOperation([]byte(c.body)); got != c.want {
			t.Errorf("case %d: got %q want %q", i, got, c.want)
		}
	}
}
