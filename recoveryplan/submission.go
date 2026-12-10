package recoveryplan

import (
	"bytes"
	"errors"
	"fmt"
	"math"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/wallet"
)

// Submission keeps the signed TRAN body during a wallet recovery: Height,
// Hash and Message are the current body's.
//
// With Resign set the reveal is signed again (fix plan 02, R4-KEYS-01): at
// double its price, up to MaxPrice and what the identity's balance pays for
// GasUsage, once it has waited escalateBlocks since PricedAt - the first send
// of the current price after the bind matured - and at its price before it
// ages out. A new body replaces the current one only once the node took it.
type Submission struct {
	Identity, Key common.Address
	Primary       bool
	Bind          [32]byte
	// Commit is the commitment the reveal opens, zero for an address
	// opening: a commitment reveal is sent only while its bind counts
	// (KEYS-12, BindState.Verdict).
	Commit  common.Address
	Height  int64
	Hash    string
	Message []byte

	Price, GasUsage, MaxPrice, PricedAt int64
	Resign                              func(price, height int64) (hash string, msg []byte, err error)
}

const (
	// escalateBlocks without inclusion double a reveal's price.
	escalateBlocks = 3
	// resignMargin: a reveal is re-signed this many blocks before it ages
	// out, so the new copy is pooled before the old one leaves (review F2).
	resignMargin = 30
)

// Poll checks chain state before transmitting the original bytes. A pending
// result also carries the node's last refusal, so a busy pool is visible.
func (s *Submission) Poll(w *wallet.Wallet) (pending bool, message string, err error) {
	if w.MainAddress != s.Identity {
		return false, "", errors.New("Recovery belongs to a different wallet")
	}
	if err := clientrpc.EnsureChainTag(); err != nil {
		return true, err.Error(), nil
	}
	call := func(op string, data []byte) []byte {
		return clientrpc.Call(clientrpc.SignRequest(w, append([]byte(op), data...)))
	}
	return s.poll(call)
}

func (s *Submission) poll(call func(string, []byte) []byte) (pending bool, message string, err error) {
	keys, err := wallet.ParsePUBA(call("PUBA", wallet.PUBAPayload(s.Identity, s.Key)))
	if err != nil {
		return true, "Waiting for the node's key registry", nil
	}
	if keys.HasKey(s.Key.ByteValue, s.Primary) {
		return false, "Recovery confirmed: the new key is registered", nil
	}
	var st struct {
		Height *int64 `json:"height"`
	}
	reply := call("STAT", nil)
	if !bytes.HasPrefix(reply, common.StatDBPrefix[:]) || common.Unmarshal(reply, common.StatDBPrefix, &st) != nil || st.Height == nil {
		return true, "Waiting for the node height", nil
	}
	next := *st.Height + 1
	if s.Resign == nil && next-s.Height > common.MaxTransactionAgeBlocks {
		return false, "", errors.New("The signed recovery transaction expired")
	}
	b, err := ReadBind(call, s.Bind, s.Identity)
	if err != nil {
		return true, "Waiting for the node's recovery bind record: " + err.Error(), nil
	}
	if !b.Exists {
		return true, "Waiting for the recovery bind to appear on chain", nil
	}
	if next > b.ExpiresAt {
		return false, "", errors.New("the recovery bind expired")
	}
	// KEYS-12: a reveal whose bind cannot count is never sent nor signed
	// again - it would publish S for nothing.
	if v := b.Verdict(s.Commit, next); v != BindCounts {
		clear(s.Message)
		s.Message = nil
		return false, "", fmt.Errorf("the reveal was not sent: %s", b.Describe(v, s.Commit, next))
	}
	if next < b.ReadyAt || next < s.Height {
		return true, fmt.Sprintf("Waiting for the bind and signed transaction to mature (next block %d)", next), nil
	}
	if len(keys.Keys) >= common.MaxKeysPerIdentity {
		return true, "Waiting for a free key slot on the identity", nil
	}
	if keys.KeyBoundElsewhere(s.Key.ByteValue) {
		return false, "", errors.New("The identity cannot register the recovery key")
	}
	price, due, refused := s.resignDue(next, call)
	if due {
		hash, msg, err := s.Resign(price, *st.Height)
		if err == nil {
			if err = clientrpc.TransactionAccepted(call("TRAN", msg)); err == nil {
				clear(s.Message)
				s.Height, s.Hash, s.Message, s.Price, s.PricedAt = *st.Height, hash, msg, price, next
				return true, fmt.Sprintf("Signed again at gas price %d; waiting for the new key to be registered", price), nil
			}
			clear(msg)
		}
		refused += fmt.Sprintf("signing again at gas price %d failed: %v; ", price, err)
	}
	if s.PricedAt == 0 {
		s.PricedAt = next
	}
	if err := clientrpc.TransactionAccepted(call("TRAN", s.Message)); err != nil {
		return true, refused + err.Error(), nil
	}
	return true, refused + "Submitted; waiting for the new key to be registered", nil
}

// resignDue says whether the current body is signed again before this send,
// and at which price: it is about to age out, or it waited escalateBlocks
// since PricedAt below MaxPrice and the identity pays more.
//
// note, when not empty, says why the price was not raised.
func (s *Submission) resignDue(next int64, call func(string, []byte) []byte) (price int64, due bool, note string) {
	if s.Resign == nil {
		return 0, false, ""
	}
	price = s.Price
	if s.PricedAt > 0 && next-s.PricedAt >= escalateBlocks && s.Price < s.MaxPrice && s.GasUsage > 0 {
		var acc account.Account
		if err := acc.ReadReply(call("ACCT", s.Identity.GetBytes())); err != nil {
			note = fmt.Sprintf("gas price kept at %d: the node did not answer the account's balance; ", s.Price)
		} else {
			price = max(s.Price, min(2*s.Price, s.MaxPrice, acc.Balance/s.GasUsage))
		}
	}
	return price, price > s.Price || next-s.Height >= common.MaxTransactionAgeBlocks-resignMargin, note
}

// FundingAdvice says what a reveal declaring gas costs the identity, which
// pays it: its fee at startPrice, and at most its fee at maxPrice, up to
// which the wallet signs it again at a doubling price while it waits (fix
// plan 02, review F4 e).
func FundingAdvice(identity common.Address, gas, startPrice, maxPrice int64) string {
	qwd := func(price int64) float64 { return float64(gas) * float64(price) / math.Pow10(int(common.Decimals)) }
	return fmt.Sprintf("The identity %s pays the reveal's fee: %.8f QWD at gas price %d. While the reveal waits it is signed "+
		"again at a doubling price, up to %d and what the balance pays (at most %.8f QWD): fund the identity before the bind matures.",
		identity.GetHex(), qwd(startPrice), startPrice, maxPrice, qwd(maxPrice))
}
