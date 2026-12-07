package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/wallet"
)

// Stage 3E section 6, fix round 3 (I-1, I-2): the website's start-up
// decision. The node answered its schemes and they passed: a normal start
// under the node's schemes, the paying wallet loaded. The node is silent: the
// website exits (a supervisor restarts it until the node is up) - never a
// start under the schemes stored in the paying wallet's file, which may be a
// retired scheme's. A known-answer refusal: the site comes up WITHOUT the
// paying wallet - the file is not loaded, so it is neither re-encrypted nor
// migrated because of the library.
func TestWebsiteStartupDecision(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	oqs.ResetKnownAnswersForTest()
	t.Cleanup(oqs.ResetKnownAnswersForTest)

	const num = 3
	const password = "website-kat-password"
	w := wallet.EmptyWallet(num, common.SigName(), common.SigName2())
	w.SetPassword(password)
	if err := w.GenerateIdentityAccounts(); err != nil {
		t.Skipf("cannot build wallet: %v", err)
	}
	if err := w.StoreJSON(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(w.HomePath, "wallet"+strconv.Itoa(num)+".json")

	// 1. The node answered and its schemes passed: normal, wallet loaded.
	mode, err := websiteStartMode(common.SigName(), common.SigName2())
	if err != nil || mode != startNormal {
		t.Fatalf("node answered: mode %v, %v", mode, err)
	}
	nw, err := loadPayingWallet(mode, num, password, common.SigName(), common.SigName2())
	if err != nil || nw == nil || nw.MainAddress != w.MainAddress {
		t.Fatalf("normal start: the paying wallet did not load: %v", err)
	}

	// 2. The node is silent (no refusal): the website exits.
	if _, err := websiteStartMode("", ""); err == nil {
		t.Fatal("a silent node did not stop the website")
	}
	if _, err := websiteStartMode(common.SigName(), ""); err == nil {
		t.Fatal("half an answer did not stop the website")
	}

	// 3. The node named a scheme this liboqs fails: refusing, no wallet.
	t.Cleanup(oqs.FailKnownAnswerForTest("ML-DSA-44"))
	if err := oqs.EnsureSchemesInForce(common.SigName(), "ML-DSA-44"); err == nil {
		t.Fatal("setup: the failing vector passed")
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(path)
	time.Sleep(10 * time.Millisecond)
	mode, err = websiteStartMode("", "")
	if err != nil || mode != startRefusing {
		t.Fatalf("known-answer refusal: mode %v, %v (the website must stay up)", mode, err)
	}
	nw, err = loadPayingWallet(mode, num, password, "", "")
	if err != nil || nw != nil {
		t.Fatalf("refusing start loaded the paying wallet: %v %v", nw, err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	info2, _ := os.Stat(path)
	if !bytes.Equal(before, after) || !info.ModTime().Equal(info2.ModTime()) {
		t.Fatal("the paying wallet's file was rewritten in the refusing state")
	}
	if copies, _ := filepath.Glob(path + ".pre-*"); len(copies) != 0 {
		t.Fatalf("a copy of the paying wallet was made: %v", copies)
	}
	// A refusal wins even when the node's names came back.
	if mode, err := websiteStartMode(common.SigName(), common.SigName2()); err != nil || mode != startRefusing {
		t.Fatalf("refusal with names: mode %v, %v", mode, err)
	}
}
