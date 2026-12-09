package main

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
)

// Keep the full Go journal for each intermediate height in consensus order.
func exportBatch(db, genesis string, last, count int64, output string) error {
	if output == "" || count < 1 || count > 32 || last < count {
		return errors.New("batch requires -out, count 1..32 and height >= count")
	}
	scratch, err := os.MkdirTemp("", "qwid-batch-export-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(scratch)
	tmp := filepath.Join(scratch, "block")
	witness := []byte{'B', byte(count)}
	journal := append([]byte("QWID/block-envelope-batch/v1"), byte(count))
	for i := int64(0); i < count; i++ {
		if err := run(db, genesis, last-count+1+i, tmp); err != nil {
			return err
		}
		raw, err := os.ReadFile(tmp)
		if err != nil {
			return err
		}
		if len(witness)+4+len(raw) > 64<<20 {
			return errors.New("batch witness exceeds 64 MiB")
		}
		one, err := os.ReadFile(tmp + ".go-journal")
		if err != nil {
			return err
		}
		witness = binary.BigEndian.AppendUint32(witness, uint32(len(raw)))
		witness = append(witness, raw...)
		journal = append(journal, one...)
	}
	if err = os.WriteFile(output+".go-journal", journal, 0600); err != nil {
		return err
	}
	return os.WriteFile(output, witness, 0600)
}
