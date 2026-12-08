package account

import "container/heap"

// dueIndex orders native index keys by their big-endian height prefix and
// supports deletion when a pending record is replaced or cancelled.
type dueIndex struct {
	keys      []string
	positions map[string]int
}

func (q dueIndex) Len() int           { return len(q.keys) }
func (q dueIndex) Less(i, j int) bool { return q.keys[i] < q.keys[j] }
func (q dueIndex) Swap(i, j int) {
	q.keys[i], q.keys[j] = q.keys[j], q.keys[i]
	q.positions[q.keys[i]], q.positions[q.keys[j]] = i, j
}
func (q *dueIndex) Push(v any) {
	k := v.(string)
	q.positions[k] = len(q.keys)
	q.keys = append(q.keys, k)
}
func (q *dueIndex) Pop() any {
	last := len(q.keys) - 1
	k := q.keys[last]
	q.keys[last] = ""
	q.keys = q.keys[:last]
	delete(q.positions, k)
	return k
}
func (q *dueIndex) add(key []byte) {
	k := string(key)
	if q.positions == nil {
		q.positions = make(map[string]int)
	}
	if _, ok := q.positions[k]; !ok {
		heap.Push(q, k)
	}
}
func (q *dueIndex) remove(key []byte) {
	if i, ok := q.positions[string(key)]; ok {
		heap.Remove(q, i)
	}
}
func (q *dueIndex) popBefore(bound string) (string, bool) {
	if len(q.keys) == 0 || q.keys[0] >= bound {
		return "", false
	}
	return heap.Pop(q).(string), true
}
