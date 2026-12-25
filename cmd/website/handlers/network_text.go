package handlers

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"

	"github.com/qwid-org/qwid-node/common"
)

// What a user reads about the network (audit 2026-12-15, "Chain-ID texts").
// Chain ID 1 is QWID mainnet; every other configured id is a test network.
// The page, the welcome messages and the mails take their wording from here
// and nowhere else, so none of them can say "testnet" on mainnet or promise
// real funds on a test network.

// MainnetChainID is the chain id of QWID mainnet.
const MainnetChainID int16 = 1

// ChainIDFromEnv reads the website's CHAIN_ID setting: empty is the compiled
// default (the public test network's), otherwise a whole number 1..32767.
func ChainIDFromEnv(v string) (int16, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return common.GetChainID(), nil
	}
	n, err := strconv.ParseInt(v, 10, 16)
	if err != nil || n < 1 {
		return 0, fmt.Errorf("CHAIN_ID=%q is not a chain id (a whole number 1..32767; 1 is mainnet)", v)
	}
	return int16(n), nil
}

// NetworkText is the wording of one network.
type NetworkText struct {
	Mainnet bool
	// Coin is how an amount's unit is written: "QWD" or "test QWD".
	Coin string
	// Notice, RegisterNote and MoveNote are HTML fragments of the page.
	Notice, RegisterNote, MoveNote string
}

const ownKeysHTML = `To hold your own keys, generate a wallet locally with the open-source CLI or desktop app (<a href="https://github.com/qwid-org/qwid-node" target="_blank" rel="noopener">github.com/qwid-org/qwid-node</a>).`

// NetworkTexts is the wording for the chain id this process runs with.
func NetworkTexts() NetworkText {
	if common.GetChainID() == MainnetChainID {
		return NetworkText{
			Mainnet:      true,
			Coin:         "QWD",
			Notice:       `<strong>QWID mainnet wallet.</strong> QWD on this network are real funds. This wallet is <strong>custodial</strong>: your keys are generated and stored on this server, encrypted with your password, and the server uses them while you are logged in. Keep here only what you are prepared to lose. ` + ownKeysHTML,
			RegisterNote: fmt.Sprintf(`New here? Register with your email &mdash; confirm it to receive %d QWD in a wallet whose keys this service holds. Transfer your bonus to your own QWID wallet using Send. Leave enough for the network fee.`, welcomeAmountQWD),
			MoveNote:     `<strong>Move your welcome QWD to your own wallet.</strong> This service holds the keys to this wallet. Use Send to transfer your welcome funds to a QWID address whose keys you control. Leave enough for the network fee.`,
		}
	}
	return NetworkText{
		Coin:         "test QWD",
		Notice:       `<strong>Testnet demo wallet.</strong> Test QWD have no monetary value and do not carry over to mainnet. This wallet is <strong>custodial</strong>: your keys are generated and stored on this server, encrypted with your password, and the server uses them while you are logged in. Do not use it for anything of value. ` + ownKeysHTML,
		RegisterNote: fmt.Sprintf(`New here? Register with your email &mdash; confirm it to receive %d test QWD in a demo wallet whose keys this service holds. Transfer your bonus to your own QWID testnet wallet using Send. Leave enough for the network fee.`, welcomeAmountQWD),
		MoveNote:     `<strong>Move your welcome QWD to your own wallet.</strong> This service holds the keys to this demo wallet. Use Send to transfer your welcome funds to a QWID testnet address whose keys you control. Leave enough for the network fee.`,
	}
}

// RenderPage fills the page's network markers ({{net:coin}}, {{net:notice}},
// {{net:register}}, {{net:move}}) and hides the Buy QWD tab while no usable
// sale is configured ({{sale:tab}}): every sale route would answer 503.
func RenderPage(src []byte) []byte {
	n := NetworkTexts()
	saleTab := ""
	if _, err := loadSaleConfig(); err != nil {
		saleTab = ` style="display:none"`
	}
	for marker, text := range map[string]string{
		"{{net:coin}}": n.Coin, "{{net:notice}}": n.Notice, "{{net:register}}": n.RegisterNote, "{{net:move}}": n.MoveNote,
		"{{sale:tab}}": saleTab,
	} {
		src = bytes.ReplaceAll(src, []byte(marker), []byte(text))
	}
	return src
}

// confirmationMailBody is the mail that carries a confirmation link.
func confirmationMailBody(username, link string) string {
	custody := "This is a custodial testnet demo wallet: test QWD have no monetary value and do not carry over to mainnet. This service holds the demo wallet keys. Use Send to transfer your welcome funds to your own QWID testnet wallet. Leave enough for the network fee.\n\n"
	if NetworkTexts().Mainnet {
		custody = "This is a custodial wallet on QWID mainnet: QWD here are real funds, and this service holds the wallet's keys. Use Send to transfer your welcome funds to your own QWID wallet. Leave enough for the network fee.\n\n"
	}
	return fmt.Sprintf("Hello %s,\n\n"+
		"please confirm your email address for your QWID wallet by opening this link:\n\n%s\n\n"+
		"Once it is confirmed, %d %s are sent to your wallet. The link is valid for 24 hours.\n\n"+
		custody+
		"NOTE: this wallet has NO 24-word recovery phrase - recovery phrases are never sent over the network. Your password and this site's encrypted wallet file are the only way to reach its funds.\n\n"+
		"If you did not create a QWID wallet, ignore this message.\n\n-- QWID\n",
		username, link, welcomeAmountQWD, NetworkTexts().Coin)
}

// welcomeSentMessage is what a user reads once the welcome payment was sent.
func welcomeSentMessage() string {
	if NetworkTexts().Mainnet {
		return fmt.Sprintf("%d QWD are on their way to your wallet. This service holds the wallet's keys. Use Send to transfer your welcome funds to your own QWID wallet. Leave enough for the network fee.", welcomeAmountQWD)
	}
	return fmt.Sprintf("%d test QWD are on their way to your wallet. This service holds the demo wallet keys. Use Send to transfer your welcome funds to your own QWID testnet wallet. Leave enough for the network fee.", welcomeAmountQWD)
}
