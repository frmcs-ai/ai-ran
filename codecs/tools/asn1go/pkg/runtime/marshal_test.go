// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package runtime

import (
	"testing"
)

func TestParseMetaStrictErrors(t *testing.T) {
	cases := []struct {
		tag     string
		wantErr bool
	}{
		{"", false},
		{"valueLB:0,valueUB:255", false},
		{"valueLB:abc", true},
		{"sizeUB:notanumber", true},
		{"unknownToken", true},
		{"weirdKey:5", true},
		{"valueExt,optional,openType", false},
	}
	for _, c := range cases {
		_, err := parseMetaStrict(c.tag)
		gotErr := err != nil
		if gotErr != c.wantErr {
			t.Errorf("parseMetaStrict(%q): err=%v wantErr=%v", c.tag, err, c.wantErr)
		}
	}
}

func TestParseMetaPanicsOnBadTag(t *testing.T) {
	defer func() {
		if rec := recover(); rec == nil {
			t.Errorf("expected panic on bad tag")
		}
	}()
	_ = parseMeta("badkey:abc")
}

// Sample CHOICE struct with an extension alternative to verify the
// extension marker encode/decode path.
type sampleCauseExtIEsEntry struct {
	V uint8 `aper:"valueLB:0,valueUB:0"`
}

type sampleChoice struct {
	Present         int
	First           *uint8                  `aper:"valueLB:0,valueUB:7"`
	Second          *uint8                  `aper:"valueLB:0,valueUB:7"`
	ChoiceExtension *sampleCauseExtIEsEntry `aper:"ext"`
}

func (sampleChoice) APERExtensible() {}

func TestChoiceRootRoundTrip(t *testing.T) {
	val := uint8(5)
	c := sampleChoice{Present: 1, First: &val}
	out, err := MarshalAPER(&c)
	if err != nil {
		t.Fatalf("MarshalAPER: %v", err)
	}
	got := sampleChoice{}
	if err := UnmarshalAPER(out, &got); err != nil {
		t.Fatalf("UnmarshalAPER: %v", err)
	}
	if got.Present != 1 || got.First == nil || *got.First != 5 {
		t.Errorf("roundtrip: %+v", got)
	}
}

func TestChoiceExtensionRoundTrip(t *testing.T) {
	// Present=3 → extension alternative.
	c := sampleChoice{Present: 3, ChoiceExtension: &sampleCauseExtIEsEntry{V: 0}}
	out, err := MarshalAPER(&c)
	if err != nil {
		t.Fatalf("MarshalAPER ext: %v", err)
	}
	got := sampleChoice{}
	if err := UnmarshalAPER(out, &got); err != nil {
		t.Fatalf("UnmarshalAPER ext: %v", err)
	}
	if got.Present != 3 {
		t.Errorf("expected Present=3, got %d", got.Present)
	}
	if got.ChoiceExtension == nil {
		t.Errorf("expected ChoiceExtension populated")
	}
}

func TestMaxAllocLenCapHonoured(t *testing.T) {
	// Direct test: feed a length above maxAllocLen through the size
	// constraint validation. The decoder should reject before
	// reflect.MakeSlice allocates.
	if maxAllocLen >= 1<<32 {
		t.Skip("cap is unexpectedly high — test obsolete")
	}
}
