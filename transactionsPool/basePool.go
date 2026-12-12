package transactionsPool

type PriorityQueue []*Item

func (pq PriorityQueue) Len() int { return len(pq) }
func (pq PriorityQueue) Less(i, j int) bool {
	return pq[i].priority > pq[j].priority
}
func (pq PriorityQueue) Swap(i, j int) {
	pq[i], pq[j] = pq[j], pq[i]
	pq[i].index = i
	pq[j].index = j
}
func (pq *PriorityQueue) Push(x interface{}) {
	n := len(*pq)
	item := x.(*Item)
	item.index = n
	*pq = append(*pq, item)
}
func (pq *PriorityQueue) Pop() interface{} {
	old := *pq
	n := len(old)
	item := old[n-1]
	old[n-1] = nil  // avoid memory leak
	item.index = -1 // for safety
	*pq = old[0 : n-1]
	return item
}

// minQueue orders the same Items cheapest-first (S4-08), so a full pool finds
// its eviction candidate in O(log n) instead of scanning every entry - with
// 50 000 pooled, one gossip message of 5 000 transactions used to cost ~250M
// comparisons under the pool's write lock. Protected recovery reveals of the
// main pool (at most protectCap of them, audit 2026-12-05 KEYS-12) come after
// every other entry, so eviction by price passes over them; at an equal price
// any other entry goes before a reveal (fix plan 02, R4-KEYS-01: heap order
// decided, so a reveal at the cap price could be the one evicted).
type minQueue []*Item

func (q minQueue) Len() int { return len(q) }
func (q minQueue) Less(i, j int) bool {
	if q[i].protected != q[j].protected {
		return !q[i].protected
	}
	if q[i].priority != q[j].priority {
		return q[i].priority < q[j].priority
	}
	return !q[i].reveal && q[j].reveal
}
func (q minQueue) Swap(i, j int) {
	q[i], q[j] = q[j], q[i]
	q[i].minIndex = i
	q[j].minIndex = j
}
func (q *minQueue) Push(x interface{}) {
	item := x.(*Item)
	item.minIndex = len(*q)
	*q = append(*q, item)
}
func (q *minQueue) Pop() interface{} {
	old := *q
	n := len(old)
	item := old[n-1]
	old[n-1] = nil
	item.minIndex = -1
	*q = old[:n-1]
	return item
}

// lookQueue orders the entries of a held pool by the height from which Due
// hands them out, earliest first.
type lookQueue []*Item

func (q lookQueue) Len() int           { return len(q) }
func (q lookQueue) Less(i, j int) bool { return q[i].nextLook < q[j].nextLook }
func (q lookQueue) Swap(i, j int) {
	q[i], q[j] = q[j], q[i]
	q[i].lookIndex = i
	q[j].lookIndex = j
}
func (q *lookQueue) Push(x interface{}) {
	item := x.(*Item)
	item.lookIndex = len(*q)
	*q = append(*q, item)
}
func (q *lookQueue) Pop() interface{} {
	old := *q
	n := len(old)
	item := old[n-1]
	old[n-1] = nil
	item.lookIndex = -1
	*q = old[:n-1]
	return item
}
