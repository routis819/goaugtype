package pkga

type Alpha struct{}
type Beta struct{}
type Gamma struct{}

//goaugtype:sum *Alpha | *Beta
type ExportedSum any // want ExportedSum:".*"

//goaugtype:sum ExportedSum | error
type Result any // want Result:"SumTypeFact.*pkga.Alpha.*pkga.Beta.*error"

//goaugtype:sum struct{ id int } | interface{ sealed() }
type Private any // want Private:"SumTypeFact.*struct.*sealed"

var Record struct{ id int }

func (Gamma) sealed() {}

type Data = struct{ id int }
type Sealed = interface{ sealed() }
