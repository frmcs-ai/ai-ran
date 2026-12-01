// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package oam

import "database/sql"

// errSQLNoRows aliases sql.ErrNoRows so cm.go / pm.go / fm.go can
// shorten their error comparisons without each importing database/sql.
var errSQLNoRows = sql.ErrNoRows
