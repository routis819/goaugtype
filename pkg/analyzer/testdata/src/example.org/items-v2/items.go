package items

type Item struct{}
type Box[K comparable, V any] map[K]V

//goaugtype:sum []byte | [4]byte | map[string][]*Item | chan Item | <-chan Item | chan<- Item | func(Item, ...*Item) (int, error) | struct{ Item; ID int `json:"id"` } | Box[int, []Item]
type Value any // want Value:"SumTypeFact.*example.org/items-v2.Item.*Box"
