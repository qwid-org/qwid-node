package qtwidgets

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/keyactions"
	"github.com/qwid-org/qwid-node/logger"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/statistics"
	"github.com/therecipe/qt/core"
	"github.com/therecipe/qt/widgets"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func SendPasiveFunctionQuery(pf blocks.PasiveFunction) string {
	clientrpc.InRPC <- SignMessage([]byte("STAT"))
	var reply []byte
	reply = <-clientrpc.OutRPC
	sm := statistics.GetStatsManager()
	st := sm.Stats
	err = common.Unmarshal(reply, common.StatDBPrefix, &st)
	if err != nil {
		return fmt.Sprint("Can not unmarshal statistics", err)
	}
	pf.Height = st.Height
	b, _ := json.Marshal(pf)
	clientrpc.InRPC <- SignMessage(append([]byte("VIEW"), b...))
	reply = <-clientrpc.OutRPC
	if string(reply) == common.RPCViewBusyReply || string(reply) == "Timeout" {
		return string(reply)
	}
	if strings.HasPrefix(string(reply), common.RPCViewErrorPrefix) {
		return string(reply) // reverted or out of gas: shown as the error
	}
	return hex.EncodeToString(reply)
}

func ShowSmartContractPage() *widgets.QTabWidget {
	// create a regular widget
	// give it a QVBoxLayout
	// and make it the central widget of the window
	var outputData *widgets.QTextEdit

	widget := widgets.NewQTabWidget(nil)
	widget.SetLayout(widgets.NewQVBoxLayout())

	addressData := widgets.NewQLineEdit(nil)
	addressData.SetPlaceholderText("Smart Contract Address")
	widget.Layout().AddWidget(addressData)

	inputLine := widgets.NewQLineEdit(nil)
	inputLine.SetPlaceholderText("Smart Contract Input Data")
	widget.Layout().AddWidget(inputLine)

	inputData := widgets.NewQTextEdit(nil)
	inputData.SetPlaceholderText("Smart Contract Input Data")
	widget.Layout().AddWidget(inputData)

	// What the data says, or why there is none.
	argumentsInfo := widgets.NewQLabel(nil, 0)
	argumentsInfo.SetTextFormat(core.Qt__PlainText)
	argumentsInfo.SetWordWrap(true)
	widget.Layout().AddWidget(argumentsInfo)

	listFunctionsABI := widgets.NewQComboBox(nil)
	widget.Layout().AddWidget(listFunctionsABI)
	encoded := "" // the data this page put into inputData itself
	refusal := "" // why the arguments last read gave no data
	encode := func() {
		item := listFunctionsABI.CurrentText()
		if item == "" {
			return
		}
		inputLine.SetPlaceholderText(functionTypes(item))
		abiJSON, _ := os.ReadFile(contractFile("contract.abi"))
		data, readable, err := contractInput(string(abiJSON), item, inputLine.Text())
		if err != nil {
			refusal = "Not encoded: " + err.Error()
			argumentsInfo.SetText(refusal)
			// Data of other arguments must not stay; what the user pasted does.
			if inputData.ToPlainText() == encoded {
				inputData.SetPlainText("")
			}
			encoded = ""
			return
		}
		encoded, refusal = data, ""
		inputData.SetPlainText(data)
		argumentsInfo.SetText("The data says:\n" + readable)
	}
	listFunctionsABI.ConnectCurrentTextChanged(func(string) { encode() })
	inputLine.ConnectTextChanged(func(string) { encode() })
	UpdateCallTextButton := widgets.NewQPushButton2("Update ABI", nil)
	UpdateCallTextButton.ConnectClicked(func(bool) {
		js, _ := os.ReadFile(contractFile("contract.abi"))
		var funcs []map[string]any
		json.Unmarshal(js, &funcs)
		logger.GetLogger().Printf("%+v", funcs)
		ls := []string{}
		for _, v := range funcs {
			if v["name"] != nil {
				typ := v["type"].(string)
				if typ != "function" {
					continue
				}
				name := v["name"].(string)
				inputs := ""
				ii := -1
				var nn any
				for ii, nn = range v["inputs"].([]any) {
					intyp := nn.(map[string]any)["type"].(string)
					inputs += intyp + ","
				}

				if ii == -1 {
					inputs = "()"
				} else if ii == 0 {
					inputs = inputs[:len(inputs)-1]
					if typ == "function" {
						inputs = "(" + inputs + ")"
					} else {
						inputs = "[" + inputs + "]"
					}
				} else {
					inputs = inputs[:len(inputs)-1]
					if typ == "function" {
						inputs = "(" + inputs + ")"
					}
				}

				outputs := ""
				ii = -1
				for ii, nn = range v["outputs"].([]any) {
					intyp := nn.(map[string]any)["type"].(string)
					outputs += intyp + ","
				}
				if ii == -1 {
				} else if ii == 0 {
					outputs = outputs[:len(outputs)-1]
				} else {
					outputs = outputs[:len(outputs)-1]
					outputs = "(" + outputs + ")"
				}

				ls = append(ls, name+inputs+"="+outputs)
			}
		}
		listFunctionsABI.Clear()
		listFunctionsABI.AddItems(ls)
		listFunctionsABI.SetAcceptDrops(true)
	})
	widget.Layout().AddWidget(UpdateCallTextButton)
	CallTextButton := widgets.NewQPushButton2("Call Smart Contract", nil)
	CallTextButton.ConnectClicked(func(bool) {
		var info *string
		v := "Compiled successful"
		info = &v
		defer func(nfo *string) {
			infoBox("Info", *nfo)
		}(info)
		address := common.Address{}
		ba, aerr := common.ParseAddressInput(addressData.Text())
		if aerr != nil {
			v = "Contract address: " + aerr.Error()
			return
		}
		address.Init(ba[:])
		if refusal != "" && strings.TrimSpace(inputData.ToPlainText()) == "" {
			v = refusal // an empty call would be a plain payment
			return
		}
		od, err := contractData(inputData.ToPlainText())
		if err != nil {
			v = err.Error()
			return
		}
		pf := blocks.PasiveFunction{Height: 0,
			OptData: od,
			Address: address,
		}
		ret := SendPasiveFunctionQuery(pf)
		abiJSON, _ := os.ReadFile(contractFile("contract.abi"))
		var shown string
		v, shown = contractCallText(string(abiJSON), od, ret)
		info = &v
		outputData.SetPlainText(shown) // the node's reply, never rich text
		SmartContractData.SetText(inputData.ToPlainText())
		Recipient.SetText(addressData.Text())
	})
	widget.Layout().AddWidget(CallTextButton)

	codeData := widgets.NewQTextEdit(nil)
	codeData.SetPlaceholderText("Smart Contract Code")
	widget.Layout().AddWidget(codeData)

	UpdateTextButton := widgets.NewQPushButton2("Compile Smart Contract Creation", nil)
	UpdateTextButton.ConnectClicked(func(bool) {
		var info *string
		v := "Compiled successful"
		info = &v
		defer func(nfo *string) {
			infoBox("Info", *nfo)
		}(info)

		code := codeData.ToPlainText()

		fo, err := os.Create(contractFile("contract.sol"))
		if err != nil {
			v = fmt.Sprint("file open error: ", err)
			info = &v
			return
		}
		var b []byte
		reader := strings.NewReader(code)

		b = make([]byte, len(code))
		_, err = reader.Read(b)
		if err != nil {
			v = fmt.Sprint("code read error: ", err)
			info = &v
			return
		}
		if _, err := fo.Write(b); err != nil {
			v = fmt.Sprint("code write to file error: ", err)
			info = &v
			return
		}
		err = fo.Close()
		if err != nil {
			v = fmt.Sprint("file close error: ", err)
			info = &v
			return
		}
		cmd := exec.Command("solc", "--evm-version", "paris", "--bin", contractFile("contract.sol")) //
		var out bytes.Buffer
		cmd.Stdout = &out
		err = cmd.Run()
		if err != nil {
			v = fmt.Sprint("Solidity compiler error: ", err)
			info = &v
			return
		}
		fmt.Printf("The date is %s\n", out.Bytes())
		binary := strings.Split(out.String(), "\n")
		outputData.SetText(binary[len(binary)-2])
		SmartContractData.SetText(outputData.ToPlainText())
		Recipient.SetText("0")
		Amount.SetText("0")
		cmd = exec.Command("solc", "--evm-version", "paris", "--abi", contractFile("contract.sol")) //
		cmd.Stdout = &out
		err = cmd.Run()
		if err != nil {
			v = fmt.Sprint("Solidity compiler ABI error: ", err)
			info = &v
			return
		}
		fo, _ = os.Create(contractFile("contract.abi"))
		defer fo.Close()
		abi := strings.Split(out.String(), "\n")
		fo.Write([]byte(abi[len(abi)-2]))

	})
	widget.Layout().AddWidget(UpdateTextButton)

	outputData = widgets.NewQTextEdit(nil)
	outputData.SetPlaceholderText("Smart Contract Output Data")

	widget.Layout().AddWidget(outputData)
	codeTmp, _ := os.ReadFile(contractFile("contract.sol"))
	codeData.SetText(string(codeTmp))
	return widget
}

// contractInput is the data, in hex, of calling the ABI's function item - an
// entry of the page's list, "name(types)=outputs" - with the typed arguments,
// and what that data says. The wallet's own encoder here left out what it could
// not read and went on: an amount above 64 bits, a qwd2 address, a space after
// the comma (review of 4e2ed16c, the Qt part of GHSA-f88m-8fh7-6xr7).
func contractInput(abiJSON, item, arguments string) (data, readable string, err error) {
	signature, _, _ := strings.Cut(item, "=")
	b, readable, err := keyactions.EncodeContractCall(abiJSON, signature, arguments)
	if err != nil {
		return "", "", err
	}
	return hex.EncodeToString(b), readable, nil
}

// functionTypes is what stands between the brackets of a list entry.
func functionTypes(item string) string {
	signature, _, _ := strings.Cut(item, "=")
	_, types, _ := strings.Cut(signature, "(")
	return strings.TrimSuffix(types, ")")
}

// contractCallText is what a contract call shows: the returned values as text
// by the ABI (for the message), and the same with the hex below it (for the
// output field). ret is SendPasiveFunctionQuery's answer; one that is not hex
// is an error's text and stays as it is.
func contractCallText(abiJSON string, input []byte, ret string) (message, output string) {
	raw, err := hex.DecodeString(ret)
	if err != nil {
		return ret, ret
	}
	message, err = keyactions.ReadableResult(abiJSON, input, raw)
	if err != nil {
		message = "Not decoded: " + err.Error() + "."
	}
	return message, "Result:\n" + message + "\n\nReturn data (hex):\n" + ret
}

// contractFile is where the compiler panel keeps its working files: under the
// QWID home rather than "smartContracts/" relative to wherever the GUI was
// started (S10-05), which wrote into, and compiled from, any directory.
func contractFile(name string) string {
	dir := "smartContracts"
	if home, err := os.UserHomeDir(); err == nil {
		dir = filepath.Join(home, ".qwid", "smartContracts")
	}
	_ = os.MkdirAll(dir, 0700)
	return filepath.Join(dir, name)
}

// contractData reads the hex of a contract call or deployment. Text that is
// not hex is refused, as the web wallet refuses it: dropped, the transaction
// would be signed as a plain payment to the contract (GHSA-rvf6-4wrg-qwvh).
func contractData(text string) ([]byte, error) {
	data, err := hex.DecodeString(strings.TrimSpace(text))
	if err != nil {
		return nil, fmt.Errorf("Invalid smart contract data: expected hexadecimal bytes, without 0x (%v). Nothing was sent.", err)
	}
	return data, nil
}
