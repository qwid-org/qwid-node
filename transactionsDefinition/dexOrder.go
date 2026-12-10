package transactionsDefinition

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"strings"

	"github.com/qwid-org/qwid-node/common"
)

// DEX order data (OptData of a transaction to delegated account 512+op):
//
//	token amount (8 bytes) [ || coin limit (8 bytes) ]
//
// The coin limit (S7-07) is in base units and bounds the coins of a trade:
// at most this much paid for a buy (op 3), at least this much received for a
// sell (op 4). 0 or absent means no limit, which is what orders carried before
// the field existed. Being part of OptData it is covered by the signature, so
// a producer cannot loosen it.

// DexOrderOptData encodes a DEX order; coinLimit 0 omits the limit.
func DexOrderOptData(amountToken, coinLimit int64) []byte {
	b := common.GetByteInt64(amountToken)
	if coinLimit > 0 {
		b = append(b, common.GetByteInt64(coinLimit)...)
	}
	return b
}

// DexShapeRefusal checks the signed fields of a DEX order before admission.
func DexShapeRefusal(optData []byte, op int, amount int64) (quantity, limit int64, hasLimit bool, err error) {
	if len(optData) != 8 && len(optData) != 16 {
		return 0, 0, false, fmt.Errorf("DEX transaction opt data must be 8 or 16 bytes, got %d", len(optData))
	}
	quantity = common.GetInt64FromByte(optData[:8])
	if len(optData) == 16 {
		limit = common.GetInt64FromByte(optData[8:])
		if limit < 0 || (limit > 0 && op != 3 && op != 4) {
			return 0, 0, false, fmt.Errorf("invalid DEX price limit for operation %d", op)
		}
		hasLimit = limit > 0
	}
	if op < 2 || op > 5 || quantity <= 0 || (op == 2 && amount <= 0) || (op == 5 && amount != 0) {
		return 0, 0, false, fmt.Errorf("invalid DEX operation %d, amount %d or quantity %d", op, amount, quantity)
	}
	return
}

// DexOrderFromInput converts the amount and the optional coin limit a browser
// sends (as floats) into the token amount and the signed OptData of a DEX
// order. The amount is in TOKENS and is scaled by the token's own decimals
// (common.ToBaseUnitsChecked), as the Qt wallet does; scaling it by the
// coin's 8 decimals made a 2-decimal token trade 10^6 times the typed amount.
// The limit is in QWD (common.CoinToBaseUnitsChecked, AUD-M6): a limit that is
// NaN, negative, too large or positive but below one base unit is refused
// instead of silently becoming 0 ("no limit"); an explicit 0 or omitted limit
// stays "no limit". A negative or unrepresentable amount is refused.
func DexOrderFromInput(amount, limit float64, tokenDecimals uint8) (am int64, optData []byte, err error) {
	am, err = common.ToBaseUnitsChecked(amount, tokenDecimals)
	if err != nil {
		return 0, nil, fmt.Errorf("DEX amount: %w", err)
	}
	lim, err := common.CoinToBaseUnitsChecked(limit)
	if err != nil {
		return 0, nil, fmt.Errorf("DEX limit: %w", err)
	}
	return am, DexOrderOptData(am, lim), nil
}

// DexOrderPrecheck refuses, before any node query, an order whose limit is
// unusable or whose amount is not a non-negative number. The amount's own
// scaling needs the token's decimals and is checked by DexOrderFromInput.
func DexOrderPrecheck(amount, limit float64) error {
	if math.IsNaN(amount) || math.IsInf(amount, 0) || amount < 0 {
		return fmt.Errorf("DEX amount: must be a non-negative number")
	}
	if _, err := common.CoinToBaseUnitsChecked(limit); err != nil {
		return fmt.Errorf("DEX limit: %w", err)
	}
	return nil
}

// maxDexTokenDecimals mirrors blocks.MaxTokenDecimals: the node registers no
// token with more decimals for the DEX, so LTKN never lists one.
const maxDexTokenDecimals = 18

// TokenDecimalsFromLTKN returns the decimals of token in a node's LTKN reply
// (the registered DEX tokens, keyed by lower-case hex address). A token that
// is not listed, or a reply that is not the token list, is an error: wallets
// must not guess a token's scale.
func TokenDecimalsFromLTKN(reply []byte, token common.Address) (uint8, error) {
	decimals, _, err := TokenDisplayFromLTKN(reply, token)
	return decimals, err
}

// TokenDisplayFromLTKN reads the scale and symbol from the same registered
// token. An empty reply is the node's answer for "not registered".
func TokenDisplayFromLTKN(reply []byte, token common.Address) (uint8, string, error) {
	if len(reply) == 0 {
		return 0, "", fmt.Errorf("token %s is not registered for the DEX", hex.EncodeToString(token.GetBytes()))
	}
	var tokens map[string]struct {
		Decimals uint8  `json:"decimals"`
		Symbol   string `json:"symbols"`
	}
	if err := json.Unmarshal(reply, &tokens); err != nil {
		return 0, "", fmt.Errorf("could not read the node's token list")
	}
	key := hex.EncodeToString(token.GetBytes())
	for k, v := range tokens {
		if strings.EqualFold(strings.TrimPrefix(k, "0x"), key) {
			if v.Decimals > maxDexTokenDecimals {
				return 0, "", fmt.Errorf("token declares %d decimals, more than %d", v.Decimals, maxDexTokenDecimals)
			}
			return v.Decimals, v.Symbol, nil
		}
	}
	return 0, "", fmt.Errorf("token %s is not registered for the DEX", key)
}

// ltknPageSize is the page a wallet asks LTKN for (the node's maximum).
const ltknPageSize = 256

// maxLTKNPages bounds one walk of the token list.
// ponytail: wallets list at most 256 x 256 tokens; plan 07's LTKN cache and
// rate limit decide the real bound.
const maxLTKNPages = 256

// LTKNPage is the payload (after "LTKN") of a page request: 'P', the page
// size (uint16 BE) and, after the first page, the last address seen.
func LTKNPage(after []byte) []byte {
	p := binary.BigEndian.AppendUint16([]byte{'P'}, ltknPageSize)
	return append(p, after...)
}

// WalkLTKN reads the node's registered tokens a page at a time (call sends
// one LTKN payload and returns the reply) and returns them as one JSON
// object keyed by hex address - the shape TokenDisplayFromLTKN reads - or
// nil when there are none. A reply that is neither empty nor such an object
// ("Timeout", an error text) is an error. A short page ends the walk, and so
// does a page that does not move past the cursor (an older node answering
// the whole list whatever the payload).
func WalkLTKN(call func(payload []byte) []byte) ([]byte, error) {
	all := map[string]json.RawMessage{}
	var after []byte
	for page := 0; page < maxLTKNPages; page++ {
		reply := call(LTKNPage(after))
		if len(reply) == 0 {
			break
		}
		var m map[string]json.RawMessage
		if err := json.Unmarshal(reply, &m); err != nil {
			return nil, fmt.Errorf("could not read the node's token list: %.60q", reply)
		}
		last := ""
		for k, v := range m {
			all[k] = v
			if k > last {
				last = k
			}
		}
		next, err := hex.DecodeString(last)
		if err != nil || len(next) != common.AddressLength {
			return nil, fmt.Errorf("could not read the node's token list: bad token address %q", last)
		}
		if len(m) < ltknPageSize || (after != nil && bytes.Compare(next, after) <= 0) {
			break
		}
		after = next
	}
	if len(all) == 0 {
		return nil, nil
	}
	return json.Marshal(all)
}
