package account

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"github.com/qwid-org/qwid-node/common"
)

type DexAccountsType struct {
	AllDexAccounts map[[common.AddressLength]byte]DexAccount `json:"all_dex_accounts"`
}

// Marshal converts DexAccountsType to a binary format.
func (da DexAccountsType) Marshal() []byte {
	var buffer bytes.Buffer

	// Number of accounts
	accountCount := len(da.AllDexAccounts)
	buffer.Write(common.GetByteInt64(int64(accountCount)))

	// Iterate over map and marshal each account
	for address, acc := range da.AllDexAccounts {
		buffer.Write(address[:]) // Write address
		accb := acc.Marshal()
		buffer.Write(common.BytesToLenAndBytes(accb)) // Marshal and write account
	}

	return buffer.Bytes()
}

// Unmarshal decodes DexAccountsType from a binary format.
func (da *DexAccountsType) Unmarshal(data []byte) error {
	buffer := bytes.NewBuffer(data)

	// Number of accounts. Guard the 8-byte read (GetInt64FromByte panics on a
	// short slice), bound the count by the bytes present, and reject a negative
	// count before make (QWID-2026-14).
	if buffer.Len() < 8 {
		return fmt.Errorf("not enough data to unmarshal dex accounts: have %d", buffer.Len())
	}
	accountCount := common.GetInt64FromByte(buffer.Next(8))
	if accountCount < 0 || accountCount > int64(buffer.Len())/int64(common.AddressLength) {
		return fmt.Errorf("invalid dex account count %d for %d bytes", accountCount, buffer.Len())
	}

	da.AllDexAccounts = make(map[[common.AddressLength]byte]DexAccount, safeMapHint(accountCount))

	// Read each account
	for i := int64(0); i < accountCount; i++ {
		var address [common.AddressLength]byte
		var acc DexAccount

		// Read address
		if n, err := buffer.Read(address[:]); err != nil || n != common.AddressLength {
			return fmt.Errorf("failed to read address: %w", err)
		}

		// The rest of the data; unmarshal it. Guard the 4-byte length read and
		// reject an over-long length — an over-long length would read past the
		// snapshot (QWID-2026-14). The length is written big-endian by
		// BytesToLenAndBytes; the decoder previously read it little-endian, which
		// only round-tripped a SINGLE dex account by accident (the unchecked
		// Next(huge) grabbed all remaining bytes). Read it big-endian to match
		// the encoder, exactly as the staking decoder does.
		if buffer.Len() < 4 {
			return fmt.Errorf("not enough data for dex account length at index %d", i)
		}
		nb := int(binary.BigEndian.Uint32(buffer.Next(4)))
		if nb > buffer.Len() {
			return fmt.Errorf("invalid dex account length %d for remaining %d at index %d", nb, buffer.Len(), i)
		}

		if err := acc.Unmarshal(buffer.Next(nb)); err != nil {
			return fmt.Errorf("failed to unmarshal account: %w", err)
		}

		da.AllDexAccounts[address] = acc
	}

	return nil
}
