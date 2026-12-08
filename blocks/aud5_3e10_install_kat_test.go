package blocks

import (
	"errors"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/logger"
)

// Stage 3E section 6 (CRYPTOIMPL-05, node-local): a block that installs a
// scheme runs the scheme's known answer before the process signs or verifies
// with it; a block that changes no slot runs none.
func TestInstallingSchemeRunsKAT(t *testing.T) {
	logger.InitLogger()
	const next = "ML-DSA-44"
	if common.SigName2() == next {
		t.Skipf("the test network already runs %s", next)
	}
	encryptionHistory(t)
	primary, spare := liveCfg(t)

	before := oqs.KnownAnswerChecksForTest()
	_ = ProcessBlockEncryption(blockWithEnc(11, primary, spare), blockWithEnc(10, primary, spare))
	if oqs.KnownAnswerChecksForTest() != before {
		t.Fatal("a block that changes no scheme ran a known-answer check")
	}

	_ = ProcessBlockEncryption(blockWithEnc(11, primary, schemeCfg(t, next, true)), blockWithEnc(10, primary, spare)) // the wallet's adoption may fail: no active wallet here
	if oqs.KnownAnswerChecksForTest() == before {
		t.Fatalf("installing %s ran no known-answer check", next)
	}
	if common.SigName2() != next {
		t.Fatalf("the spare replacement left the process on %s", common.SigName2())
	}
}

// A failed known answer stops the process before the scheme is installed:
// it is never a verdict on the block.
func TestInstallingSchemeWithFailedKATIsFatal(t *testing.T) {
	logger.InitLogger()
	const next = "ML-DSA-44"
	if common.SigName2() == next {
		t.Skipf("the test network already runs %s", next)
	}
	encryptionHistory(t)
	primary, spare := liveCfg(t)
	was := common.SigName2()

	failure := errors.New("this liboqs does not implement " + next + " as the pinned release does - install liboqs 0.13.0")
	oldCheck, oldFatal := schemeKnownAnswers, knownAnswerFatal
	t.Cleanup(func() { schemeKnownAnswers, knownAnswerFatal = oldCheck, oldFatal })
	schemeKnownAnswers = func(schemes ...string) error { return failure }
	var stopped error
	knownAnswerFatal = func(err error) { stopped = err; panic(errStoppedForTest) }

	func() {
		defer func() {
			if r := recover(); r != errStoppedForTest {
				panic(r)
			}
		}()
		_ = ProcessBlockEncryption(blockWithEnc(11, primary, schemeCfg(t, next, true)), blockWithEnc(10, primary, spare))
	}()
	if !errors.Is(stopped, failure) {
		t.Fatalf("the process was not stopped with the known-answer failure: %v", stopped)
	}
	if common.SigName2() != was {
		t.Fatalf("the scheme was installed (%s) although its known answer failed", common.SigName2())
	}
}

var errStoppedForTest = errors.New("stopped for the test")
