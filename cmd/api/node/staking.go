//go:build !qwid256

package node

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/qwid-org/qwid-node/account"
)

// Validator is one delegated account as the node's VALS reply gives it.
type Validator struct {
	ID              int
	Address         [20]byte
	Operator        [20]byte // zero: none
	PendingOperator [20]byte
	HasPending      bool
	PendingFrom     int64
	// TotalText is the account's total stake as VALS writes it: QWD as a
	// decimal number made from a float, so not exact for large totals.
	TotalText string
	Stakers   int
}

func addr20(s string) (a [20]byte, ok bool) {
	b, err := hex.DecodeString(s)
	if err != nil || len(b) != 20 {
		return a, false
	}
	copy(a[:], b)
	return a, true
}

func parseValidators(reply []byte) ([]Validator, error) {
	var in struct {
		Validators *[]struct {
			ID      int         `json:"id"`
			Address string      `json:"delegatedAddress"`
			Op      string      `json:"operatorAddress"`
			Total   json.Number `json:"totalStaked"`
			Stakers int         `json:"stakerCount"`
			Pending string      `json:"pendingOperatorAddress"`
			From    int64       `json:"pendingOperatorFrom"`
		} `json:"validators"`
	}
	dec := json.NewDecoder(bytes.NewReader(reply))
	dec.UseNumber()
	if err := dec.Decode(&in); err != nil || in.Validators == nil {
		return nil, noAnswer("VALS", reply)
	}
	out := make([]Validator, 0, len(*in.Validators))
	for _, v := range *in.Validators {
		a, ok1 := addr20(v.Address)
		op, ok2 := addr20(v.Op)
		if v.ID < 1 || v.ID > 255 || !ok1 || !ok2 || v.Stakers < 0 || v.Total.String() == "" {
			return nil, noAnswer("VALS", reply)
		}
		if _, err := v.Total.Float64(); err != nil {
			return nil, noAnswer("VALS", reply)
		}
		x := Validator{ID: v.ID, Address: a, Operator: op, TotalText: v.Total.String(), Stakers: v.Stakers}
		if v.Pending != "" {
			p, ok := addr20(v.Pending)
			if !ok {
				return nil, noAnswer("VALS", reply)
			}
			x.PendingOperator, x.HasPending, x.PendingFrom = p, true, v.From
		}
		out = append(out, x)
	}
	return out, nil
}

func parsePositions(reply []byte) ([]account.StakingPosition, error) {
	ps, err := account.DecodePositions(reply)
	if err != nil {
		return nil, noAnswer("ACCS", reply)
	}
	return ps, nil
}

func parseStakers(reply []byte) ([]account.StakerRow, bool, error) {
	rows, more, err := account.DecodeStakers(reply)
	if err != nil {
		return nil, false, noAnswer("STKR", reply)
	}
	return rows, more, nil
}

func (n *rpcNode) Validators() ([]Validator, error) {
	r, err := n.request("VALS", nil)
	if err != nil {
		return nil, err
	}
	return parseValidators(r)
}

func (n *rpcNode) Positions(addr [20]byte) ([]account.StakingPosition, error) {
	r, err := n.request("ACCS", addr[:])
	if err != nil {
		return nil, err
	}
	return parsePositions(r)
}

func (n *rpcNode) Stakers(id int, after [20]byte, limit int) ([]account.StakerRow, bool, error) {
	if id < 1 || id > 255 || limit < 1 || limit > 200 {
		return nil, false, fmt.Errorf("stakers of %d, limit %d: out of range", id, limit)
	}
	p := append([]byte{byte(id)}, after[:]...)
	p = binary.LittleEndian.AppendUint16(p, uint16(limit))
	r, err := n.request("STKR", p)
	if err != nil {
		return nil, false, err
	}
	return parseStakers(r)
}

// SetValidators sets what Validators answers.
func (f *Fake) SetValidators(v []Validator) { f.mu.Lock(); f.validators = v; f.mu.Unlock() }

// SetPositions sets what Positions answers for addr.
func (f *Fake) SetPositions(addr [20]byte, p []account.StakingPosition) {
	f.mu.Lock()
	if f.positions == nil {
		f.positions = map[[20]byte][]account.StakingPosition{}
	}
	f.positions[addr] = p
	f.mu.Unlock()
}

// SetStakers sets the stakers of delegated account id; Stakers pages them in
// address order.
func (f *Fake) SetStakers(id int, rows []account.StakerRow) {
	rows = append([]account.StakerRow(nil), rows...)
	sort.Slice(rows, func(i, j int) bool { return bytes.Compare(rows[i].Staker[:], rows[j].Staker[:]) < 0 })
	f.mu.Lock()
	if f.stakers == nil {
		f.stakers = map[int][]account.StakerRow{}
	}
	f.stakers[id] = rows
	f.mu.Unlock()
}

func (f *Fake) Validators() ([]Validator, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ValidatorsCalls++
	if err := f.failed("Validators"); err != nil {
		return nil, err
	}
	return append([]Validator(nil), f.validators...), nil
}

func (f *Fake) Positions(addr [20]byte) ([]account.StakingPosition, error) {
	if f.OnPositions != nil {
		f.OnPositions()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.PositionsCalls++
	if err := f.failed("Positions"); err != nil {
		return nil, err
	}
	return f.positions[addr], nil
}

func (f *Fake) Stakers(id int, after [20]byte, limit int) ([]account.StakerRow, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.StakersCalls++
	if err := f.failed("Stakers"); err != nil {
		return nil, false, err
	}
	var out []account.StakerRow
	for _, r := range f.stakers[id] {
		if after != ([20]byte{}) && bytes.Compare(r.Staker[:], after[:]) <= 0 {
			continue
		}
		if len(out) == limit {
			return out, true, nil
		}
		out = append(out, r)
	}
	return out, false, nil
}
