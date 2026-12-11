package handlers

import (
	"encoding/hex"
	"encoding/json"
	"net/http"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/internal/salerecipient"
)

// SignSaleRecipient is called by the local approval page using its unlocked
// wallet session. The public website receives only the resulting public proof.
func SignSaleRecipient(w http.ResponseWriter, r *http.Request) {
	signSaleRecipient(w, r, false)
}

// SignSaleRecipientOnce opens a wallet only for this request.
func SignSaleRecipientOnce(w http.ResponseWriter, r *http.Request) {
	signSaleRecipient(w, r, true)
}

func signSaleRecipient(w http.ResponseWriter, r *http.Request, once bool) {
	if r.Method != http.MethodPost {
		jsonError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.Header.Get("Origin") != "http://"+r.Host {
		jsonError(w, "Approve in the local QWID wallet", http.StatusForbidden)
		return
	}
	var req struct {
		walletCredentials
		Challenge salerecipient.Challenge `json:"challenge"`
	}
	c := &req.Challenge
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
	var err error
	if once {
		err = decoder.Decode(&req)
	} else {
		err = decoder.Decode(c)
	}
	if err != nil {
		jsonError(w, "Invalid sale challenge", 400)
		return
	}
	if _, err := c.Message(); err != nil {
		jsonError(w, err.Error(), 400)
		return
	}
	if !chainTagReady(w) {
		return
	}
	tag, err := common.ChainTag()
	if err != nil || c.ChainTag != hex.EncodeToString(tag[:]) {
		jsonError(w, "The local node is on a different QWID network", 409)
		return
	}
	wl := currentWallet()
	if once {
		wl = unlockLocalWallet(w, r, req.walletCredentials)
		if wl == nil {
			return
		}
		defer wl.Wipe()
	} else if !walletReady(wl) {
		jsonError(w, "Unlock your local QWID wallet", 401)
		return
	}
	proof, err := c.Sign(wl)
	if err != nil {
		jsonError(w, err.Error(), 400)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	jsonResponse(w, proof)
}
