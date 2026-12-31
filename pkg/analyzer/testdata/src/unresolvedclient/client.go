package unresolvedclient

import "unresolved" // want "cannot resolve.*missing.Item.*unresolved.Outer"

func use(v unresolved.Outer) {
	v = uint(123)
	switch v.(type) {
	case nil, int, bool:
	}
}
