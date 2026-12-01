// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// ocu-o1-schema derives the O-CU's O1 split artifacts from its scope
// table (ocu/internal/config/o1scope.go) through internal/o1schema:
//
//	yang      the vendor YANG module (codecs/api/yang/vendor/vendor-mmt-ocu-extension.yang)
//	audit     the startup audit table of one role's startup document
//	datastore an O1 datastore with the vendor containers filled from a
//	          startup document that still carries the sections
//	strip     a startup document with the O1-managed keys removed
package main

import (
	"os"

	"github.com/mmt/mmt-studio-gnb/internal/o1schema"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/config"
)

func main() {
	o1schema.Main(config.O1Module(), os.Args[1:])
}
