package account

// dueIndex orders native index keys by their big-endian height prefix and
// supports deletion when a pending record is replaced or cancelled.
type dueIndex struct {
	recordStore
	typ byte
}

func (q *dueIndex) add(key []byte) {

	q.write(q.typ, string(key), IndexValue())
	return
}
func (q *dueIndex) remove(key []byte) {

	q.write(q.typ, string(key), nil)
	return
}
func (q *dueIndex) popBefore(bound string) (string, bool) {

	keys, _ := q.page(q.typ, nil, nil, 1)
	if len(keys) == 0 {
		return "", false
	}
	key := string(keys[0])
	if key >= bound {
		return "", false
	}
	q.remove(keys[0])
	return key, true
}
