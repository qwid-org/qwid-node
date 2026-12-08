//go:build !qwid_assert

package lockrank

import "sync"

type BlockMutex = sync.Mutex
type RWMutex = sync.RWMutex

func NewRWMutex(Rank) RWMutex { return sync.RWMutex{} }
