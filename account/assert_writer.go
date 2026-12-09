//go:build qwid_assert

package account

import "github.com/qwid-org/qwid-node/common"

func AssertWriterRole() {
	if !common.BlockMutexHeldForTest() {
		panic("native state write requires ownership of BlockMutex")
	}
}

// TakeWriterForTest gives fixture setup the same writer role as block application.
// A fixture invoked from a wired block already owns the role.
func TakeWriterForTest() func() {
	if common.BlockMutexHeldForTest() {
		return func() {}
	}
	common.BlockMutex.Lock()
	return common.BlockMutex.Unlock
}
