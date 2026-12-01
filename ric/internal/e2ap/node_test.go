// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e2ap

import (
	"sort"
	"testing"

	"github.com/mmt/mmt-studio-gnb/internal/sctp"
)

func TestNodeTableTrackBindDrop(t *testing.T) {
	tbl := NewNodeTable()
	a := sctp.AssocID(1)
	tbl.Track(a)
	tbl.Bind(a, "gNB:001/abc", []uint16{147, 3})
	if n := tbl.Get(a); n == nil || n.GlobalNodeID != "gNB:001/abc" || len(n.RANFunctions) != 2 {
		t.Fatalf("Bind didn't stick: %+v", n)
	}
	if tbl.ByName("gNB:001/abc") == nil {
		t.Errorf("ByName lookup failed")
	}
	tbl.Drop(a)
	if tbl.Get(a) != nil || tbl.ByName("gNB:001/abc") != nil {
		t.Errorf("Drop didn't fully clean")
	}
}

func TestNodeTableUpdateFunctions(t *testing.T) {
	tbl := NewNodeTable()
	a := sctp.AssocID(1)
	tbl.Track(a)
	tbl.Bind(a, "gNB", []uint16{147, 3})
	tbl.UpdateFunctions(a, []uint16{200}, []uint16{147})
	n := tbl.Get(a)
	if n == nil {
		t.Fatal("nil after update")
	}
	sort.Slice(n.RANFunctions, func(i, j int) bool { return n.RANFunctions[i] < n.RANFunctions[j] })
	if len(n.RANFunctions) != 2 || n.RANFunctions[0] != 3 || n.RANFunctions[1] != 200 {
		t.Errorf("post-update functions wrong: %v", n.RANFunctions)
	}
}
