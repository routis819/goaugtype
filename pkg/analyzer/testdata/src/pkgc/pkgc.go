// The package name collides with the import path of the original leaves.
package pkga

import (
	original "pkga"
	"pkgb"
)

type Alpha struct{}
type Beta struct{}

func testPaths(s original.ExportedSum, v pkgb.Nested) {
	s = &original.Alpha{}
	s = &Alpha{} // want "invalid assigning"
	v = &original.Beta{}
	v = &Beta{} // want "invalid assigning"
	switch v.(type) {
	case *original.Alpha, *original.Beta, int, error, nil:
	}
}

// Unexported fields and methods must retain their original package.
func testReexport(v pkgb.Wrapped) {
	v = original.Record
	v = original.Gamma{}
	v = pkgb.Record  // want "invalid assigning"
	v = pkgb.Other{} // want "invalid assigning"
}

func testPrivateAliases(v pkgb.ViaAliases) {
	v = original.Record
	v = original.Gamma{}
	v = pkgb.Record  // want "invalid assigning"
	v = pkgb.Other{} // want "invalid assigning"
}
