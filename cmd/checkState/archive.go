package main

import (
	"bytes"
	"encoding/json"
	"fmt"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/core/stateDB"
)

func checkArchive(b stateDB.Backend, r *stateDB.CheckResult) {
	finding := func(format string, args ...any) { r.Findings = append(r.Findings, fmt.Errorf(format, args...)) }
	get := func(key []byte) ([]byte, bool) {
		v, ok, err := b.GetOptional(key)
		if err != nil {
			r.ReadErrors = append(r.ReadErrors, fmt.Errorf("reading %x: %w", key, err))
			return nil, false
		}
		if !ok {
			finding("missing record %x", key)
		}
		return v, ok
	}
	scan := func(prefix []byte, visit func([]byte, []byte)) {
		var after []byte
		for {
			keys, err := b.KeysAfter(prefix, after, 512)
			if err != nil {
				r.ReadErrors = append(r.ReadErrors, err)
				return
			}
			if len(keys) == 0 {
				return
			}
			for _, k := range keys {
				if v, ok := get(k); ok {
					visit(k, v)
				}
			}
			after = keys[len(keys)-1]
		}
	}
	var included, expected uint64
	scan(common.IncludedTxDBPrefix[:], func(k, v []byte) {
		included++
		if len(k) != 2+common.HashLength || len(v) != 8 || common.GetInt64FromByte(v) <= 0 {
			finding("invalid inclusion record %x", k)
			return
		}
		get(append(common.BlockByHeightDBPrefix[:], v...))
	})
	scan(common.BlockByHeightDBPrefix[:], func(k, v []byte) {
		if len(k) != 10 || len(v) != common.HashLength {
			finding("invalid block index %x", k)
			return
		}
		h := common.GetInt64FromByte(k[2:])
		raw, ok := get(append(common.BlocksDBPrefix[:], v...))
		if !ok {
			return
		}
		block, err := blocks.DecodeArchivedBlock(raw, v)
		if err != nil || block.GetHeader().Height != h {
			finding("block index at %d does not match stored block %x", h, v)
			return
		}
		if h == 0 {
			return
		}
		seen := make(map[common.Hash]bool, len(block.TransactionsHashes))
		for _, hash := range block.TransactionsHashes {
			if seen[hash] {
				finding("duplicate transaction %x in block %d", hash.GetBytes(), h)
				continue
			}
			seen[hash] = true
			expected++
			ix, ok := get(append(common.IncludedTxDBPrefix[:], hash.GetBytes()...))
			if ok && !bytes.Equal(ix, k[2:]) {
				finding("wrong IX height for %x in block %d", hash.GetBytes(), h)
			}
		}
	})
	// HOSTSUPPLY-08: a state commit marker names the block it is the state
	// after; the block index must hold that block at its height. A marker
	// above E, or with a malformed key, is the store check's finding.
	durable := int64(-1)
	if st, err := stateDB.OpenStore(b); err == nil {
		durable = st.Height()
	}
	scan(common.StateCommitDBPrefix[:], func(k, v []byte) {
		h := int64(-1)
		if len(k) == 10 {
			h = common.GetInt64FromByte(k[2:])
		}
		if h < 0 || h > durable {
			return
		}
		if len(v) != 2*common.HashLength {
			finding("state commit marker at %d has %d bytes, want %d (state root and block hash)", h, len(v), 2*common.HashLength)
			return
		}
		if idx, ok := get(append(common.BlockByHeightDBPrefix[:], k[2:]...)); ok && !bytes.Equal(idx, v[common.HashLength:]) {
			finding("state commit marker at %d names block %x, the block index holds %x", h, v[common.HashLength:], idx)
		}
	})
	if included != expected && len(r.ReadErrors) == 0 {
		finding("IX contains %d records for %d canonical block transactions", included, expected)
	}
	cut, found, err := b.GetOptional(append(common.PubKeyRegistrationJournalDBPrefix[:], "CUT"...))
	if err != nil {
		r.ReadErrors = append(r.ReadErrors, err)
		return
	}
	floor := int64(-1)
	if found {
		if len(cut) != 8 {
			finding("invalid PJ cutoff")
			return
		}
		floor = common.GetInt64FromByte(cut)
	}
	scan(common.PubKeyRegistrationJournalDBPrefix[:], func(k, v []byte) {
		switch string(k[2:]) {
		case "TOP", "CUT", "/D1", "/I1":
			return
		}
		if len(k) != 10+common.AddressLength || (len(v) != common.AddressLength && len(v) != common.AddressLength+8 && len(v) != common.AddressLength+9) {
			finding("invalid registration journal entry %x", k)
			return
		}
		height := common.GetInt64FromByte(k[2:10])
		get(append(common.BlockByHeightDBPrefix[:], k[2:10]...))
		derived := k[10:]
		rec, ok := get(append(common.PubKeyRegistrationHeightDBPrefix[:], derived...))
		if ok && (len(rec) < 8 || height < 0 || common.GetInt64FromByte(rec[:8]) < height) {
			finding("journal entry %x exceeds current registration height", k)
		}
		raw, ok := get(append(common.PubKeyMarshalDBPrefix[:], derived...))
		if ok {
			var pk common.PubKey
			if json.Unmarshal(raw, &pk) != nil || !bytes.Equal(pk.MainAddress.GetBytes(), v[:common.AddressLength]) {
				finding("wrong key record for journal entry %x", k)
			}
		}
	})
	scan(common.PubKeyRegistrationHeightDBPrefix[:], func(k, v []byte) {
		if len(k) != 2+common.AddressLength {
			finding("invalid PR key %x", k)
			return
		}
		get(append(common.PubKeyMarshalDBPrefix[:], k[2:]...))
		if len(v) == 8 || len(v) == 9 {
			get(append(common.BlockByHeightDBPrefix[:], v[:8]...))
		}
	})
	scan(common.PubKeyMarshalDBPrefix[:], func(k, v []byte) {
		var pk common.PubKey
		if len(k) != 2+common.AddressLength || json.Unmarshal(v, &pk) != nil || !bytes.Equal(pk.Address.GetBytes(), k[2:]) {
			finding("invalid PM record %x", k)
			return
		}
		get(append(common.PubKeyRegistrationHeightDBPrefix[:], k[2:]...))
		raw, ok := get(append(common.PubKeyBytesMerkleTrieDBPrefix[:], pk.MainAddress.GetBytes()...))
		if !ok {
			return
		}
		const width = common.AddressLength + 1
		for len(raw) >= width {
			if bytes.Equal(raw[1:width], k[2:]) {
				return
			}
			raw = raw[width:]
		}
		finding("key %x missing from its owner's list", k)
	})
	scan(common.PubKeyBytesMerkleTrieDBPrefix[:], func(k, v []byte) {
		const width = common.AddressLength + 1
		if len(k) != 2+common.AddressLength || len(v)%width != 0 {
			finding("invalid registry list %x", k)
			return
		}
		for len(v) > 0 {
			derived := v[1:width]
			get(append(common.PubKeyMarshalDBPrefix[:], derived...))
			if v[0] > 1 {
				finding("invalid slot in registry list %x", k)
			}
			v = v[width:]
			pr, ok := get(append(common.PubKeyRegistrationHeightDBPrefix[:], derived...))
			if !ok {
				continue
			}
			if (len(pr) != 8 && len(pr) != 9) || (len(pr) == 9 && (pr[8] == 0 || pr[8] > 3)) {
				finding("invalid PR record for %x", derived)
				continue
			}
			height := common.GetInt64FromByte(pr[:8])
			if height < 0 {
				finding("negative registration height for %x", derived)
				continue
			}
			if height > 0 && height > floor {
				key := append(common.PubKeyRegistrationJournalDBPrefix[:], pr[:8]...)
				pj, ok := get(append(key, derived...))
				if ok && (len(pj) < common.AddressLength || !bytes.Equal(pj[:common.AddressLength], k[2:])) {
					finding("wrong journal owner for %x", derived)
				}
			}
		}
	})
}
