package common

// The ABI selectors of the token interface block execution relies on: a
// deployment whose initcode carries all five is token-shaped
// (transactionsDefinition.TokenShaped) and gets the registration views; the
// DEX reads balanceOf and moves tokens with transfer(address,int64).
var (
	SelectorName      = Hex2Bytes("06fdde03") // name()
	SelectorSymbol    = Hex2Bytes("95d89b41") // symbol()
	SelectorDecimals  = Hex2Bytes("313ce567") // decimals()
	SelectorBalanceOf = Hex2Bytes("70a08231") // balanceOf(address)
	SelectorTransfer  = Hex2Bytes("6afd307b") // transfer(address,int64)
)
