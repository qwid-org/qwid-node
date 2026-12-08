//go:build qwid_assert

package common

import "github.com/qwid-org/qwid-node/internal/lockrank"

func BlockMutexHeldForTest() bool { return lockrank.BlockHeld() }
