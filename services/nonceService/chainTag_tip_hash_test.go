package nonceServices

import (
	"errors"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/logger"
)

// GENESIS-03 (stage 2A): an embedded nonce must name the containing block's
// ancestor, so a nonce naming an empty parent hash would be refused in every
// block. A node that cannot read its tip's hash sends no nonce at all - it
// used to send one with an empty parent hash.
func TestNoNonceSentWithoutTipHash(t *testing.T) {
	logger.InitLogger()
	saved := database.MainDB
	database.MainDB = nil // no stored chain: the tip's hash cannot be read
	t.Cleanup(func() { database.MainDB = saved })
	savedHeight := common.GetHeight()
	common.SetHeight(5)
	t.Cleanup(func() { common.SetHeight(savedHeight) })

	_, err := generateNonceMsg([2]byte{'N', 'N'})
	if !errors.Is(err, errNoTipHash) {
		t.Fatalf("generateNonceMsg without the tip's hash = %v, want errNoTipHash", err)
	}
}

// The nonce paths try about once a second; a node that cannot read its tip
// warns about it at most once a minute, like errNoSigningKey.
func TestNoTipHashWarnedAtMostOnceAMinute(t *testing.T) {
	saved := lastNoTipHashWarning.Load()
	t.Cleanup(func() { lastNoTipHashWarning.Store(saved) })
	lastNoTipHashWarning.Store(0)
	if !shouldWarnNonceError(errNoTipHash) {
		t.Fatal("the first errNoTipHash is not warned about")
	}
	if shouldWarnNonceError(errNoTipHash) {
		t.Fatal("a second errNoTipHash within the minute is warned about again")
	}
	if shouldWarnNonceError(errNoSigningKey) {
		t.Fatal("errNoSigningKey is logged by the paths (it is warned where it arises)")
	}
	if !shouldWarnNonceError(errors.New("other")) {
		t.Fatal("another error is not logged")
	}
}
