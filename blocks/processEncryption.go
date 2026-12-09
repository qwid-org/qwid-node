package blocks

import (
	"bytes"
	"errors"
	"fmt"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/transactionsPool"
	"github.com/qwid-org/qwid-node/voting"
	"sync"
)

// voteEncryptionMutex serializes scheme changes.
var voteEncryptionMutex sync.Mutex

// ProcessBlockEncryption : store encryption
//
// The primary and secondary halves are independent and BOTH are always
// attempted: the errors are collected and returned together rather than the
// first one short-circuiting the function. This matters now that a wallet
// without a recovery phrase refuses to adopt a new scheme
// (AddNewEncryptionToActiveWallet). A scheme change the node cannot follow with
// its own key is a wallet problem; it must not stop the node from applying the
// chain's *other* scheme change in the same block, because the encryption change
// is only detected once — by comparing this block's header against the previous
// one — so a skipped SetVoteEncryption is never retried, and the node would keep
// verifying with the wrong scheme configuration forever.
//
// It runs at every height (GOV-04 fix round 1): it used to return early for a
// parent below height 3, so a change carried by blocks 1-3 - valid, as the
// block check has no such gate - left the process on the parent's config
// while every header after named the new one. After applying block h the
// process config is block h's header config.
func ProcessBlockEncryption(block Block, lastBlock Block) error {
	var errs []error
	// A change to EITHER slot means the active signature scheme moved. Every
	// transaction still pending in the main pool was verified at admission under
	// the OLD scheme; keeping them would make this node build blocks full of
	// old-scheme transactions that up-to-date nodes reject as a scheme mismatch,
	// and they would never re-verify because verification is not repeated on pool
	// extraction. Flush the pool so only transactions signed under the new scheme
	// (re-gossiped and re-admitted) can be included (incident 2026-09-08).
	schemeChanged := !bytes.Equal(block.BaseBlock.BaseHeader.Encryption1[:], lastBlock.BaseBlock.BaseHeader.Encryption1[:]) ||
		!bytes.Equal(block.BaseBlock.BaseHeader.Encryption2[:], lastBlock.BaseBlock.BaseHeader.Encryption2[:])
	if schemeChanged {
		if err := installedSchemesKnownAnswers(block, lastBlock); err != nil {
			return err
		}
		if n := transactionsPool.PoolsTx.Clear(); n > 0 {
			logger.GetLogger().Printf("signature scheme changed at block %d: flushed %d pending transaction(s) verified under the previous scheme",
				block.GetHeader().Height, n)
		}
	}
	if !bytes.Equal(block.BaseBlock.BaseHeader.Encryption1[:], lastBlock.BaseBlock.BaseHeader.Encryption1[:]) {
		enc1, err := FromBytesToEncryptionConfig(block.BaseBlock.BaseHeader.Encryption1[:], true)
		if err != nil {
			errs = append(errs, err)
		} else {
			logger.GetLogger().Println("new encryption: ", enc1.ToString())
			SetVoteEncryption(block.BaseBlock.BaseHeader.Encryption1[:], true)
			voting.ResetLastVoting()
			if err := AddNewPubKeyToActiveWallet(enc1.SigName, true, block.GetHeader().Height); err != nil {
				errs = append(errs, err)
			}
		}
	}

	if !bytes.Equal(block.BaseBlock.BaseHeader.Encryption2[:], lastBlock.BaseBlock.BaseHeader.Encryption2[:]) {
		enc2, err := FromBytesToEncryptionConfig(block.BaseBlock.BaseHeader.Encryption2[:], false)
		if err != nil {
			errs = append(errs, err)
		} else {
			SetVoteEncryption(block.BaseBlock.BaseHeader.Encryption2[:], false)
			voting.ResetLastVoting()
			if err := AddNewPubKeyToActiveWallet(enc2.SigName, false, block.GetHeader().Height); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

// schemeKnownAnswers and knownAnswerFatal are oqs.EnsureSchemesInForce and
// oqs.StopForLibrary; variables only so a test can watch the check and the
// stop.
var (
	schemeKnownAnswers = oqs.EnsureSchemesInForce
	knownAnswerFatal   = oqs.StopForLibrary
)

// SetKnownAnswerFatalForTest replaces the stop of EnsureSchemesKnownAnswers;
// restore puts it back. Tests only.
func SetKnownAnswerFatalForTest(f func(error)) (restore func()) {
	old := knownAnswerFatal
	knownAnswerFatal = f
	return func() { knownAnswerFatal = old }
}

// EnsureSchemesKnownAnswers checks, through the memo, the known answers of
// schemes this node is about to install (a block's new scheme, a rewind
// target's schemes; stage 3E section 6). Node-local: a failure says this
// liboqs cannot be trusted with the scheme, nothing about any block, so it
// stops the process (oqs.StopForLibrary) before anything is installed; the
// error is returned for a stop that returns (tests).
//
// Only schemes the node runs or installs, and those the chain retired
// (ruling R16: an address reveal and the fork gate verify under them), are
// checked (ruling R12): never one a peer names, so no handshake or header
// can stop a node, and wallet.Verify consults nothing. Second residual: the
// P2P handshake's fallback (tcpip.verifyPeer) verifies a peer's transcript
// under any enabled scheme of the presented key's length, which this node
// may never have checked - on a wrong liboqs that verdict can cost an honest
// peer one BanIP (ErrHandshakeSignature). Residual: in a sync batch, block k+1 is
// prechecked (CheckBaseBlock) under block k's new scheme before block k is
// applied and that scheme checked here - a verdict on k+1 made by a liboqs
// whose answer for the new scheme is not yet known; the check at block k's
// application then stops the node. That stop comes after block k's TT/IX
// commit batch (its transactions marked confirmed and included) and before
// block k and its persist point are stored: the next start continues from
// the last persist point and undoes every key-registry record above it
// (services.undoRegistryAbove) - and stops again on the same liboqs.
func EnsureSchemesKnownAnswers(schemes ...string) error {
	if err := schemeKnownAnswers(schemes...); err != nil {
		knownAnswerFatal(err)
		return err
	}
	return nil
}

// installedSchemesKnownAnswers checks the known answer of every scheme the
// block installs in a slot (stage 3E section 6, CRYPTOIMPL-05) before the
// process signs or verifies with it. Node-local: a failure says this liboqs
// cannot be trusted with the scheme, nothing about the block, so the caller
// stops the process. A slot whose config does not decode is left to the
// install below, which reports it. A failure has stopped the process.
//
// Ruling R16: it also checks the schemes the chain retired by this block -
// the ones it replaces (read from the parent's header) and every earlier
// one (pubkeys.RetiredSchemeNamesAsOf): an address reveal verifies under a
// retired scheme and the fork gate under the schemes of an older block, both
// verdicts. Each was checked when it was in force or at start-up, so the
// memo answers them; a failed read of the registry here (after the block's
// commit) is only logged - the schemes this block installs and replaces are
// still checked.
func installedSchemesKnownAnswers(block, lastBlock Block) error {
	var names, replaced []string
	if !bytes.Equal(block.BaseBlock.BaseHeader.Encryption1[:], lastBlock.BaseBlock.BaseHeader.Encryption1[:]) {
		if enc, err := FromBytesToEncryptionConfig(block.BaseBlock.BaseHeader.Encryption1[:], true); err == nil {
			names = append(names, enc.SigName)
		}
		if enc, err := FromBytesToEncryptionConfig(lastBlock.BaseBlock.BaseHeader.Encryption1[:], true); err == nil {
			replaced = append(replaced, enc.SigName)
		}
	}
	if !bytes.Equal(block.BaseBlock.BaseHeader.Encryption2[:], lastBlock.BaseBlock.BaseHeader.Encryption2[:]) {
		if enc, err := FromBytesToEncryptionConfig(block.BaseBlock.BaseHeader.Encryption2[:], false); err == nil {
			names = append(names, enc.SigName)
		}
		if enc, err := FromBytesToEncryptionConfig(lastBlock.BaseBlock.BaseHeader.Encryption2[:], false); err == nil {
			replaced = append(replaced, enc.SigName)
		}
	}
	if len(names) == 0 {
		return nil
	}
	names = append(names, replaced...)
	all, err := KnownAnswerSchemesAsOf(block.GetHeader().Height, names...)
	if err != nil {
		logger.GetLogger().Printf("WARNING: cannot read the retired signature schemes at block %d: %v - their known answers are not checked now", block.GetHeader().Height, err)
		all = dedupSchemes(names)
	}
	return EnsureSchemesKnownAnswers(all...)
}

// KnownAnswerSchemesAsOf lists, each once, the schemes whose known answers a
// node checks when it runs the chain at height (ruling R16): first, then
// every scheme the chain had retired by block height (pubkeys.
// RetiredSchemeNamesAsOf). A scheme neither in first nor retired is never
// listed (ruling R12). A failed or undecodable registry read is an error
// wrapping pubkeys.ErrRegistryRead.
func KnownAnswerSchemesAsOf(height int64, first ...string) ([]string, error) {
	retired, err := pubkeys.RetiredSchemeNamesAsOf(height)
	if err != nil {
		return nil, err
	}
	return dedupSchemes(append(append([]string{}, first...), retired...)), nil
}

func dedupSchemes(names []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(names))
	for _, n := range names {
		if n == "" || seen[n] {
			continue
		}
		seen[n] = true
		out = append(out, n)
	}
	return out
}

func SetVoteEncryption(enc []byte, primary bool) {
	// Applied directly (S3-09). It used to go through an unbuffered channel to
	// a goroutine started by the nonce service, which ran exactly this call:
	// wherever that goroutine was not running (tools, tests, early start) the
	// block application blocked forever.
	voteEncryptionMutex.Lock()
	defer voteEncryptionMutex.Unlock()
	if err := SetEncryptionFromBytes(enc, primary); err != nil {
		logger.GetLogger().Println(err)
		return
	}
	logger.GetLogger().Println("Set new encryption was successful")
}

func (bl *Block) GetSigNames() (string, string, bool, bool, error) {
	enc1, err := FromBytesToEncryptionConfig(bl.BaseBlock.BaseHeader.Encryption1[:], true)
	if err != nil {
		return "", "", false, false, err
	}
	enc2, err := FromBytesToEncryptionConfig(bl.BaseBlock.BaseHeader.Encryption2[:], false)
	if err != nil {
		return "", "", false, false, err
	}
	// The spare's liveness is DERIVED from the primary's, exactly as
	// common.IsPaused2 derives it from common.IsPaused: exactly one scheme is
	// usable at any moment, and never zero.
	//
	// The flag stored in the Encryption2 slot is not consulted. Headers written
	// before that invariant existed carry combinations it forbids — [paused,
	// paused] above all, which says nothing may sign and would stall the chain
	// at the first block following it. The slot records WHICH algorithm the
	// spare is; whether it is live follows from the primary.
	return enc1.SigName, enc2.SigName, enc1.IsPaused, !enc1.IsPaused, nil
}

func SetEncryptionFromBlock(height int64) error {
	enc1, enc2, err := EncryptionConfigsOfBlock(height)
	if err != nil {
		return err
	}
	ApplyEncryptionConfigs(enc1, enc2)
	return nil
}

// EncryptionConfigsOfBlock reads the two slot configs of the stored block at
// height, without installing them: a rewind reads them before it changes
// anything, so a target whose config cannot be read fails the rewind.
func EncryptionConfigsOfBlock(height int64) (oqs.ConfigEnc, oqs.ConfigEnc, error) {
	block, err := LoadBlock(height)
	if err != nil {
		return oqs.ConfigEnc{}, oqs.ConfigEnc{}, err
	}
	enc1, err := FromBytesToEncryptionConfig(block.BaseBlock.BaseHeader.Encryption1[:], true)
	if err != nil {
		return oqs.ConfigEnc{}, oqs.ConfigEnc{}, err
	}
	enc2, err := FromBytesToEncryptionConfig(block.BaseBlock.BaseHeader.Encryption2[:], false)
	if err != nil {
		return oqs.ConfigEnc{}, oqs.ConfigEnc{}, err
	}
	return enc1, enc2, nil
}

// ApplyEncryptionConfigs installs a block's two slot configs in the process.
func ApplyEncryptionConfigs(enc1, enc2 oqs.ConfigEnc) {
	common.SetEncryption(enc1.SigName, enc1.PubKeyLength, enc1.PrivateKeyLength, enc1.SignatureLength, enc1.IsPaused, true)
	common.SetEncryption(enc2.SigName, enc2.PubKeyLength, enc2.PrivateKeyLength, enc2.SignatureLength, enc2.IsPaused, false)
}

func SetEncryptionFromBytes(enc []byte, primary bool) error {

	enc1, err := FromBytesToEncryptionConfig(enc, primary)
	if err != nil {
		return err
	}
	logger.GetLogger().Println("set encryption changing. Default paused then true")
	isPause := enc1.IsPaused
	if primary && enc1.SigName != common.SigName() {
		isPause = true
	} else if !primary && enc1.SigName != common.SigName2() {
		isPause = true
	}
	if isPause != enc1.IsPaused {
		return fmt.Errorf("not proper pause set. should be %v", isPause)
	}
	common.SetEncryption(enc1.SigName, enc1.PubKeyLength, enc1.PrivateKeyLength, enc1.SignatureLength, isPause, primary)
	return nil
}
