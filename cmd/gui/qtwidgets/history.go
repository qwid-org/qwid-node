package qtwidgets

import (
	"fmt"
	"strings"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/keyactions"
	"github.com/therecipe/qt/widgets"
)

var WebHistory *widgets.QTextEdit
var numberLines = 2000
var textHistory string

func AddNewHistoryItem(item string) {
	if item == "" || item == "\n" {
		return
	}
	t := item + "\n"
	t += textHistory

	if strings.Count(t, "\n") > numberLines {
		tl := strings.Split(t, "\n")
		t = strings.Join(tl[:numberLines], "\n")
	}
	textHistory = t
}

func ShowHistoryPage() *widgets.QTabWidget {
	// create a regular widget
	// give it a QVBoxLayout
	// and make it the central widget of the window
	widget := widgets.NewQTabWidget(nil)
	widget.SetLayout(widgets.NewQVBoxLayout())

	UpdateTextButton := widgets.NewQPushButton2("Update", nil)
	UpdateTextButton.ConnectClicked(func(bool) {
		WebHistory.SetPlainText(textHistory) // node text, never rich text
		cursor := WebHistory.TextCursor()
		cursor.MovePosition(11, 0, 0)
	})
	widget.Layout().AddWidget(UpdateTextButton)
	var before int64
	var owner [common.AddressLength]byte
	staking := widgets.NewQPushButton2("Load staking history", nil)
	staking.ConnectClicked(func(bool) {
		if MainWallet == nil || !MainWallet.Check() {
			return
		}
		if owner != MainWallet.MainAddress.ByteValue {
			before = 0
			owner = MainWallet.MainAddress.ByteValue
		}
		rows, next, err := keyactions.StakingHistoryPage(owner, before, nodeCall)
		if err != nil {
			WebHistory.SetPlainText(err.Error())
			return
		}
		var page strings.Builder
		for _, row := range rows {
			fmt.Fprintf(&page, "Block %d · %s · %s QWD · delegated %d\n", row.Height, row.Action, row.Amount, row.Delegated)
		}
		if len(rows) == 0 {
			page.WriteString("No staking history")
		}
		WebHistory.SetPlainText(page.String())
		before = next
		if next != 0 {
			staking.SetText("Older staking events")
		} else {
			staking.SetText("Refresh staking history")
		}
	})
	widget.Layout().AddWidget(staking)

	WebHistory = widgets.NewQTextEdit(nil)
	widget.Layout().AddWidget(WebHistory)

	return widget
}
