package handlers

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/contracttool"
	"github.com/qwid-org/qwid-node/logger"
)

// SourceDir holds the files cmd/verifySource wrote, one per contract; empty
// shows no sources. The explorer only reads it: it compiles nothing.
var SourceDir string

// verifiedSource is the verified source of the contract at addr, nil without
// one. The file's name is made of the address's 20 bytes, never of the text a
// visitor sent.
func verifiedSource(addr [common.AddressLength]byte) *contracttool.VerifiedSource {
	if SourceDir == "" {
		return nil
	}
	name := hex.EncodeToString(addr[:])
	v, err := readVerifiedSource(filepath.Join(SourceDir, name+".json"))
	if err == nil && v.Address != name {
		err = errors.New("it is of another contract: " + v.Address)
	}
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			logger.Limited().Printf("verified source of %s is not shown: %v", name, err)
		}
		return nil
	}
	return v
}

func readVerifiedSource(path string) (*contracttool.VerifiedSource, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, contracttool.MaxVerifiedBytes+1))
	if err != nil {
		return nil, err
	}
	if len(b) > contracttool.MaxVerifiedBytes {
		return nil, errors.New("the file is too large")
	}
	v := new(contracttool.VerifiedSource)
	return v, json.Unmarshal(b, v)
}
