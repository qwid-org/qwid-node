package qtwidgets

import (
	"fmt"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/therecipe/qt/widgets"
)

func ShowVotingPage() *widgets.QTabWidget {

	// create a regular widget
	// give it a QVBoxLayout
	// and make it the central widget of the window
	widget := widgets.NewQTabWidget(nil)
	widget.SetLayout(widgets.NewQVBoxLayout())

	pausePrimary := widgets.NewQRadioButton(nil)
	pausePrimary.SetText("Pause Primary Encryption")
	widget.Layout().AddWidget(pausePrimary)

	unpausePrimary := widgets.NewQRadioButton(nil)
	unpausePrimary.SetText("Unpause Primary Encryption")
	widget.Layout().AddWidget(unpausePrimary)

	invalidatePrimary := widgets.NewQRadioButton(nil)
	invalidatePrimary.SetText("Replace Primary Encryption")
	widget.Layout().AddWidget(invalidatePrimary)

	// Review 2026-12-18: a vote may name only a scheme of the protocol's list
	// (blocks.SchemeVoteChoices); a name typed by hand could be one liboqs
	// runs but the list does not hold, which made every nonce of the node
	// invalid on its peers. The node refuses such a vote too.
	newEncryption1 := widgets.NewQComboBox(nil)
	widget.Layout().AddWidget(newEncryption1)

	spareNote := widgets.NewQLabel2("The secondary scheme is the spare: it is usable exactly while the primary is paused, "+
		"so it is not paused or unpaused on its own. Only which scheme the spare is can be voted on.", nil, 0)
	spareNote.SetWordWrap(true)
	widget.Layout().AddWidget(spareNote)

	invalidateSecondary := widgets.NewQRadioButton(nil)
	invalidateSecondary.SetText("Replace Secondary Encryption")
	widget.Layout().AddWidget(invalidateSecondary)

	newEncryption2 := widgets.NewQComboBox(nil)
	widget.Layout().AddWidget(newEncryption2)

	fillChoices := func() {
		newEncryption1.Clear()
		newEncryption1.AddItems(blocks.SchemeVoteChoices(true, common.SigName(), common.SigName2()))
		newEncryption2.Clear()
		newEncryption2.AddItems(blocks.SchemeVoteChoices(false, common.SigName(), common.SigName2()))
	}
	fillChoices()

	// connect the clicked signal
	// and add it to the central widgets layout
	button := widgets.NewQPushButton2("Vote", nil)
	button.ConnectClicked(func(bool) {
		var info *string
		v := "Transaction sent"
		info = &v
		defer func(nfo *string) {
			infoBox("Info", *nfo)
		}(info)
		defer fillChoices()

		if !MainWallet.Check() {
			v = fmt.Sprint("Load wallet first")
			info = &v
			return
		}
		// slotVote is one slot's vote config: the scheme and its pause flag.
		slotVote := func(name string, primary, isPaused bool) ([]byte, error) {
			if err := blocks.SchemeVoteRefusal(name, primary); err != nil {
				return nil, err
			}
			config, err := oqs.GenerateEncConfig(name)
			if err != nil {
				return nil, err
			}
			return oqs.GenerateBytesFromParams(config.SigName, config.PubKeyLength, config.PrivateKeyLength, config.SignatureLength, isPaused)
		}
		var enb1, enb2 []byte
		var err error
		switch {
		case pausePrimary.IsChecked():
			// A pause or un-pause names the primary in force: a vote naming
			// another scheme is a replacement.
			enb1, err = slotVote(common.SigName(), true, true)
		case unpausePrimary.IsChecked():
			enb1, err = slotVote(common.SigName(), true, false)
		case invalidatePrimary.IsChecked():
			if newEncryption1.CurrentText() == "" {
				v = "choose the scheme to replace the primary with"
				return
			}
			enb1, err = slotVote(newEncryption1.CurrentText(), true, true)
		case invalidateSecondary.IsChecked():
			if newEncryption2.CurrentText() == "" {
				v = "choose the scheme to replace the spare with"
				return
			}
			enb2, err = slotVote(newEncryption2.CurrentText(), false, true)
		default:
			v = fmt.Sprint("you need to fulfill form")
			return
		}
		if err != nil {
			v = err.Error()
			return
		}
		enb := append(common.BytesToLenAndBytes(enb1), common.BytesToLenAndBytes(enb2)...)

		// Name the voting account; the node casts its single vote only for the
		// wallet it mines with.
		vote := append([]byte("VOTE"), MainWallet.MainAddress.GetBytes()...)
		clientrpc.InRPC <- SignMessage(append(vote, enb...))
		reply := <-clientrpc.OutRPC
		v = string(reply)
	})
	widget.Layout().AddWidget(button)

	return widget
}
