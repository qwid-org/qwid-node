package stateDB

import (
	"bytes"
	"encoding/binary"
	"github.com/qwid-org/qwid-node/common"
)

// NativeChecker is supplied by the offline tool. Records arrive in key order.
type NativeChecker interface {
	CheckRecord(typ byte, key, value []byte) error
	Finish() error
	ViewInputs() []byte
}

func (c *checker) checkHeightKeys() {
	for _, p := range [][2]byte{common.NativeViewDBPrefix, common.StateCommitDBPrefix} {
		k := newCursor(c.b, p)
		for key := k.head(); key != nil; key = k.head() {
			k.next()
			if len(key) != 10 {
				c.blame(key, "invalid height key")
				continue
			}
			var order binary.ByteOrder = binary.LittleEndian
			if p == common.NativeViewDBPrefix {
				order = binary.BigEndian
			}
			if order.Uint64(key[2:]) > uint64(c.meta.height) {
				c.blame(key, "height above durable height %d", c.meta.height)
			}
		}
		if k.err != nil {
			c.ioFail(k.prefix, "listing: %v", k.err)
			return
		}
	}
	key := binary.BigEndian.AppendUint64(append([]byte(nil), common.NativeViewDBPrefix[:]...), uint64(c.meta.height))
	v, found, err := c.b.GetOptional(key)
	switch {
	case err != nil:
		c.ioFail(key, "%v", err)
	case !found:
		c.blame(key, "missing view inputs at durable height")
	case !bytes.Equal(v, c.typed.ViewInputs()):
		c.blame(key, "view inputs differ from native records")
	}
}
