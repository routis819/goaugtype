package unresolved

import "pkga" // want "cannot resolve.*missing.Item.*pkga.ExportedSum" "cannot resolve.*missing.Interface.*pkga.Result"

//goaugtype:sum pkga.ExportedSum | int
type Nested any // want Nested:"^SumTypeFact[(]unresolved: .*missing.Item[)]$"

//goaugtype:sum Nested | bool
type Outer any // want Outer:"^SumTypeFact[(]unresolved: .*missing.Item[)]$"

func test(s pkga.ExportedSum, v Outer) {
	s = &pkga.Alpha{}
	s = &pkga.Beta{}
	v = s
	switch s.(type) {
	case nil:
	}
}

// This sum is used only in a separate file without comments.
var result pkga.Result
