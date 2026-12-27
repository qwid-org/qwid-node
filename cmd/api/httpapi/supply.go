package httpapi

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/qwid-org/qwid-node/common"
)

// NonCirculating is an account the operator declares to hold coins of the
// project, which the circulating supply leaves out. Address and label are
// public: /v1/supply lists them.
type NonCirculating struct {
	Address [20]byte
	Label   string
}

// supplyNow is the supply at one height, in base units.
type supplyNow struct {
	height, total int64
	// circulating is meaningful only while the operator named accounts.
	circulating int64
	held        []heldCoins
}

type heldCoins struct {
	NonCirculating
	// staked includes the rewards the account can withdraw.
	balance, staked int64
}

var errSupply = errors.New("the node's figures do not add up")

// readSupply reads the node around one tip. retry: the tip moved, so the
// balances may be of another block than the supply.
func (sv *server) readSupply() (s supplyNow, retry bool, err error) {
	before, err := sv.n.Tip()
	if err != nil {
		return s, false, err
	}
	b, found, err := sv.n.Block(before.Height)
	if err != nil {
		return s, false, err
	}
	if !found {
		return s, true, nil
	}
	s.height, s.total = before.Height, b.BaseBlock.Supply
	s.circulating = s.total
	for _, a := range sv.cfg.NonCirculating {
		acc, _, _, err := sv.n.Account(a.Address)
		if err != nil {
			return s, false, err
		}
		ps, err := sv.n.Positions(a.Address)
		if err != nil {
			return s, false, err
		}
		h := heldCoins{NonCirculating: a, balance: acc.Balance}
		for _, p := range ps {
			for _, v := range []int64{p.Entry.Stake, p.Entry.Rewards, p.Accrued} {
				var ok bool
				if h.staked, ok = common.AddInt64Checked(h.staked, v); !ok || v < 0 {
					return s, false, errSupply
				}
			}
		}
		if h.balance < 0 || h.balance > s.circulating || h.staked > s.circulating-h.balance {
			return s, false, errSupply
		}
		s.circulating -= h.balance + h.staked
		s.held = append(s.held, h)
	}
	after, err := sv.n.Tip()
	return s, after != before, err
}

// supplyCached is the supply, read at most once a block interval; false when
// the node cannot be read now.
func (sv *server) supplyCached() (supplyNow, bool) {
	sv.supMu.Lock()
	defer sv.supMu.Unlock()
	if !sv.supAt.IsZero() && time.Since(sv.supAt) < sv.cacheInterval() {
		return sv.sup, true
	}
	if time.Since(sv.supFailAt) < valFailPause {
		return supplyNow{}, false
	}
	for try := 0; try < accountTries; try++ {
		s, retry, err := sv.readSupply()
		if err != nil {
			break
		}
		if !retry {
			sv.sup, sv.supAt = s, time.Now()
			return s, true
		}
	}
	sv.supFailAt = time.Now()
	return supplyNow{}, false
}

func (sv *server) maxSupply() int64 {
	if g := sv.cfg.Genesis; g != nil {
		return g.MaxSupply
	}
	return 0
}

func (sv *server) supply(w http.ResponseWriter, r *http.Request) {
	s, ok := sv.supplyCached()
	if !ok {
		nodeDown(w)
		return
	}
	w.Header().Set("Access-Control-Allow-Origin", "*")
	list := make([]map[string]any, 0, len(s.held))
	for _, h := range s.held {
		m := map[string]any{"label": h.Label, "balance": amountText(h.balance), "staked": amountText(h.staked)}
		putAddress(m, "address", h.Address)
		list = append(list, m)
	}
	body := map[string]any{"height": s.height, "decimals": 8, "total": amountText(s.total), "nonCirculating": list}
	if len(sv.cfg.NonCirculating) > 0 {
		body["circulating"] = amountText(s.circulating)
	}
	if m := sv.maxSupply(); m > 0 {
		body["max"] = amountText(m)
	}
	writeJSON(w, body)
}

// qwdText is base units as a plain decimal number of QWD.
func qwdText(v int64) string { return fmt.Sprintf("%d.%08d", v/100_000_000, v%100_000_000) }

// supplyFigure answers one figure in QWD as bare text, the form the coin
// listing sites read.
func (sv *server) supplyFigure(w http.ResponseWriter, r *http.Request) {
	var v int64
	figure := r.PathValue("figure")
	switch {
	case figure == "max" && sv.maxSupply() > 0:
		v = sv.maxSupply()
	case figure == "total", figure == "circulating" && len(sv.cfg.NonCirculating) > 0:
		s, ok := sv.supplyCached()
		if !ok {
			nodeDown(w)
			return
		}
		if v = s.total; figure == "circulating" {
			v = s.circulating
		}
	case figure == "max", figure == "circulating":
		// Never a guess: total is not the circulating supply.
		writeError(w, http.StatusNotFound, "not_found", "this service does not know the "+figure+" supply")
		return
	default:
		writeError(w, http.StatusNotFound, "not_found", "the figures are total, circulating and max")
		return
	}
	h := w.Header()
	h.Set("Access-Control-Allow-Origin", "*")
	h.Set("Content-Type", "text/plain; charset=utf-8")
	h.Set("X-Content-Type-Options", "nosniff")
	io.WriteString(w, qwdText(v))
}
