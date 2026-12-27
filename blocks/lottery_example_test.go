package blocks

import (
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// solcBin compiles one contract as the wallets do. Without solc the test is
// skipped, under CI it fails.
func solcBin(t *testing.T, file, name string) []byte {
	t.Helper()
	if _, err := exec.LookPath("solc"); err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("solc is missing")
		}
		t.Skip("solc is not installed")
	}
	out, err := exec.Command("solc", "--evm-version", "paris", "--bin", file).Output()
	if err != nil {
		t.Fatalf("solc: %v", err)
	}
	_, rest, ok := strings.Cut(string(out), ":"+name+" =")
	if !ok {
		t.Fatalf("no contract %s in %s", name, file)
	}
	_, rest, _ = strings.Cut(rest, "Binary:")
	code, err := hex.DecodeString(strings.TrimSpace(strings.SplitN(strings.TrimSpace(rest), "\n", 2)[0]))
	if err != nil || len(code) == 0 {
		t.Fatalf("bytecode of %s: %v", name, err)
	}
	return code
}

// The quickstart's lottery, run as a block runs it and on the gas a wallet
// declares: sell, wait, draw with RAND, claim - and no contract may draw,
// since it could revert every draw it does not win.
func TestLotteryExample(t *testing.T) {
	defer account.TakeWriterForTest()()
	logger.InitLogger()
	defer logger.CloseLogger()
	initNativeAccountsBlocks()
	InitStateDB()

	var alice, bob common.Address
	alice.ByteValue[0], bob.ByteValue[0] = 0x71, 0x72
	const qwd = int64(100000000)
	account.SetBalance(alice.ByteValue, 10*qwd)
	account.SetBalance(bob.ByteValue, 10*qwd)

	nonce := int64(0)
	run := func(height, rand int64, from, to common.Address, amount int64, data []byte) (common.Address, []byte, error) {
		nonce++
		tx := transactionsDefinition.Transaction{
			TxData:   transactionsDefinition.TxData{Recipient: to, Amount: amount, OptData: data},
			TxParam:  transactionsDefinition.TxParam{Sender: from, Nonce: nonce},
			GasPrice: 10,
		}
		tx.GasUsage = tx.GasUsageEstimate()
		bl := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: height}, RandOracle: rand}}
		_, ret, addr, left, err := EvaluateSC(tx, bl)
		t.Logf("height %d: declared %d gas, used %d, fee %.4f QWD, err %v", height, tx.GasUsage, tx.GasUsage-int64(left), float64(tx.GasUsage*10)/1e8, err)
		return addr, ret, err
	}
	call := func(sig string) []byte { return crypto.Keccak256([]byte(sig))[:4] }
	must := func(what string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}
	refused := func(what string, err error) {
		t.Helper()
		if err == nil {
			t.Fatalf("%s was accepted", what)
		}
	}
	none := common.EmptyAddress()

	src := filepath.Join("..", "smartContracts", "lottery.sol")
	lottery, _, err := run(100, 5, alice, none, 0, solcBin(t, src, "Lottery"))
	must("deployment", err)
	cheatSrc := filepath.Join(t.TempDir(), "cheat.sol")
	if err := os.WriteFile(cheatSrc, []byte(`pragma solidity ^0.8.4;
interface L { function draw() external; function lastWinner() external view returns (address); }
contract Cheat { function go(address l) external { L(l).draw(); require(L(l).lastWinner() == msg.sender); } }`), 0o600); err != nil {
		t.Fatal(err)
	}
	cheat, _, err := run(100, 5, bob, none, 0, solcBin(t, cheatSrc, "Cheat"))
	must("cheat deployment", err)

	_, _, err = run(101, 5, alice, lottery, 0, call("draw()"))
	refused("a draw without tickets", err)
	_, _, err = run(101, 5, alice, lottery, 2*qwd, call("enter()"))
	refused("a ticket at another price", err)
	_, _, err = run(101, 5, alice, lottery, qwd, call("enter()"))
	must("alice's ticket", err)
	_, _, err = run(131, 5, bob, lottery, qwd, call("enter()"))
	must("bob's ticket in the last open block", err)
	_, _, err = run(132, 5, bob, lottery, qwd, call("enter()"))
	refused("a ticket after closing", err)
	_, _, err = run(132, 5, bob, lottery, 0, call("draw()"))
	refused("a draw before the delay", err)
	_, _, err = run(133, 0, bob, lottery, 0, call("draw()"))
	refused("a draw without RAND", err)
	for r := int64(1); r <= 8; r++ {
		_, _, err = run(133, r, bob, cheat, 0, append(call("go(address)"), addressArg(lottery)...))
		refused("a draw by a contract", err)
	}
	if got := account.GetBalance(lottery.ByteValue); got != 2*qwd {
		t.Fatalf("the pot holds %d, want two tickets", got)
	}
	_, _, err = run(133, 7, bob, lottery, 0, call("draw()"))
	must("the draw", err)
	_, ret, err := run(133, 7, bob, lottery, 0, call("lastWinner()"))
	must("lastWinner", err)

	winner, loser := alice, bob
	if string(ret[12:]) == string(bob.GetBytes()) {
		winner, loser = bob, alice
	} else if string(ret[12:]) != string(alice.GetBytes()) {
		t.Fatalf("winner %x is no player", ret)
	}
	_, _, err = run(134, 9, loser, lottery, 0, call("claim()"))
	refused("the loser's claim", err)
	before := account.GetBalance(winner.ByteValue)
	_, _, err = run(134, 9, winner, lottery, 0, call("claim()"))
	must("the winner's claim", err)
	if got := account.GetBalance(winner.ByteValue) - before; got != 2*qwd {
		t.Errorf("the winner got %d, want the pot of two tickets", got)
	}
	_, _, err = run(135, 9, winner, lottery, 0, call("claim()"))
	refused("a second claim", err)
	_, _, err = run(136, 9, bob, lottery, qwd, call("enter()"))
	must("the next round's first ticket", err)
}
