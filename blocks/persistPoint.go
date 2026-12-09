package blocks

import (
	"github.com/qwid-org/qwid-node/logger"
)

// StorePersistPoint persists both state trees and the historical view at h.
func StorePersistPoint(h int64) { PersistStateOrDie(h) }

// CommitLiveBlock stores the applied block before committing its state and view inputs.
func CommitLiveBlock(bl *Block) error {
	if err := bl.StoreBlock(); err != nil {
		return err
	}
	h := bl.GetHeader().Height
	logger.GetLogger().Println("New Block success -------------------------------------", h)
	StorePersistPoint(h)
	return nil
}
