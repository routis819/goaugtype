package pkgb

import p "example.org/items-v2"

func testComposite(v p.Value) {
	v = []byte{}
	v = [4]byte{}
	v = map[string][]*p.Item{}
	v = make(chan p.Item)
	v = (<-chan p.Item)(nil)
	v = (chan<- p.Item)(nil)
	v = func(p.Item, ...*p.Item) (int, error) { return 0, nil }
	v = struct {
		p.Item
		ID int `json:"id"`
	}{}
	v = p.Box[int, []p.Item]{}
	v = p.Box[int, p.Item]{} // want "invalid assigning"
	v = [3]byte{}            // want "invalid assigning"

	switch v.(type) {
	case []byte, [4]byte, map[string][]*p.Item, chan p.Item, <-chan p.Item, chan<- p.Item:
	case func(p.Item, ...*p.Item) (int, error), p.Box[int, []p.Item], nil:
	case struct {
		p.Item
		ID int `json:"id"`
	}:
	}
	switch v.(type) { // want "missing cases: .*map.*chan.*func.*struct.*Box"
	case nil:
	}
}
