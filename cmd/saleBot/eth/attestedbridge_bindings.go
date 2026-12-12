// Code generated - DO NOT EDIT.
// This file is a generated binding and any manual changes will be lost.

package eth

import (
	"context"
	"errors"
	"math/big"
	"strings"
	"time"

	ethereum "github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/accounts/abi/bind"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/event"
)

// Reference imports to suppress errors if they are not otherwise used.
var (
	_ = errors.New
	_ = big.NewInt
	_ = strings.NewReader
	_ = ethereum.NotFound
	_ = bind.Bind
	_ = common.Big1
	_ = types.BloomLookup
	_ = event.NewSubscription
	_ = abi.ConvertType
	_ = time.Tick
	_ = context.Background
)

// QwidAttestedBridgeMetaData contains all meta data concerning the QwidAttestedBridge contract.
var QwidAttestedBridgeMetaData = &bind.MetaData{
	ABI: "[{\"type\":\"constructor\",\"inputs\":[{\"name\":\"attesters\",\"type\":\"address[3]\",\"internalType\":\"address[3]\"},{\"name\":\"tag\",\"type\":\"bytes32\",\"internalType\":\"bytes32\"},{\"name\":\"account\",\"type\":\"bytes20\",\"internalType\":\"bytes20\"},{\"name\":\"sale\",\"type\":\"address\",\"internalType\":\"address\"}],\"stateMutability\":\"nonpayable\"},{\"type\":\"function\",\"name\":\"THRESHOLD\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"uint8\",\"internalType\":\"uint8\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"approvals\",\"inputs\":[{\"name\":\"\",\"type\":\"bytes32\",\"internalType\":\"bytes32\"}],\"outputs\":[{\"name\":\"\",\"type\":\"uint8\",\"internalType\":\"uint8\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"approve\",\"inputs\":[{\"name\":\"id\",\"type\":\"uint256\",\"internalType\":\"uint256\"},{\"name\":\"txHash\",\"type\":\"bytes32\",\"internalType\":\"bytes32\"},{\"name\":\"recipient\",\"type\":\"bytes20\",\"internalType\":\"bytes20\"},{\"name\":\"amount\",\"type\":\"uint64\",\"internalType\":\"uint64\"},{\"name\":\"earliestDelivery\",\"type\":\"uint64\",\"internalType\":\"uint64\"},{\"name\":\"settleDeadline\",\"type\":\"uint64\",\"internalType\":\"uint64\"}],\"outputs\":[],\"stateMutability\":\"nonpayable\"},{\"type\":\"function\",\"name\":\"approved\",\"inputs\":[{\"name\":\"\",\"type\":\"bytes32\",\"internalType\":\"bytes32\"},{\"name\":\"\",\"type\":\"address\",\"internalType\":\"address\"}],\"outputs\":[{\"name\":\"\",\"type\":\"bool\",\"internalType\":\"bool\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"attester0\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"address\",\"internalType\":\"address\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"attester1\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"address\",\"internalType\":\"address\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"attester2\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"address\",\"internalType\":\"address\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"deliveryAccount\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"bytes20\",\"internalType\":\"bytes20\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"isAttester\",\"inputs\":[{\"name\":\"who\",\"type\":\"address\",\"internalType\":\"address\"}],\"outputs\":[{\"name\":\"\",\"type\":\"bool\",\"internalType\":\"bool\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"isSettled\",\"inputs\":[{\"name\":\"sale\",\"type\":\"address\",\"internalType\":\"address\"},{\"name\":\"id\",\"type\":\"uint256\",\"internalType\":\"uint256\"},{\"name\":\"txHash\",\"type\":\"bytes32\",\"internalType\":\"bytes32\"},{\"name\":\"recipient\",\"type\":\"bytes20\",\"internalType\":\"bytes20\"},{\"name\":\"amount\",\"type\":\"uint64\",\"internalType\":\"uint64\"},{\"name\":\"earliestDelivery\",\"type\":\"uint64\",\"internalType\":\"uint64\"},{\"name\":\"settleDeadline\",\"type\":\"uint64\",\"internalType\":\"uint64\"}],\"outputs\":[{\"name\":\"\",\"type\":\"bool\",\"internalType\":\"bool\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"qwidChainTag\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"bytes32\",\"internalType\":\"bytes32\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"saleContract\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"address\",\"internalType\":\"address\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"statementOf\",\"inputs\":[{\"name\":\"id\",\"type\":\"uint256\",\"internalType\":\"uint256\"},{\"name\":\"txHash\",\"type\":\"bytes32\",\"internalType\":\"bytes32\"},{\"name\":\"recipient\",\"type\":\"bytes20\",\"internalType\":\"bytes20\"},{\"name\":\"amount\",\"type\":\"uint64\",\"internalType\":\"uint64\"},{\"name\":\"earliestDelivery\",\"type\":\"uint64\",\"internalType\":\"uint64\"},{\"name\":\"settleDeadline\",\"type\":\"uint64\",\"internalType\":\"uint64\"}],\"outputs\":[{\"name\":\"\",\"type\":\"bytes32\",\"internalType\":\"bytes32\"}],\"stateMutability\":\"view\"},{\"type\":\"event\",\"name\":\"Approved\",\"inputs\":[{\"name\":\"statement\",\"type\":\"bytes32\",\"indexed\":true,\"internalType\":\"bytes32\"},{\"name\":\"attester\",\"type\":\"address\",\"indexed\":true,\"internalType\":\"address\"},{\"name\":\"id\",\"type\":\"uint256\",\"indexed\":true,\"internalType\":\"uint256\"},{\"name\":\"txHash\",\"type\":\"bytes32\",\"indexed\":false,\"internalType\":\"bytes32\"},{\"name\":\"approvals\",\"type\":\"uint8\",\"indexed\":false,\"internalType\":\"uint8\"}],\"anonymous\":false},{\"type\":\"event\",\"name\":\"DeliverySettled\",\"inputs\":[{\"name\":\"statement\",\"type\":\"bytes32\",\"indexed\":true,\"internalType\":\"bytes32\"},{\"name\":\"id\",\"type\":\"uint256\",\"indexed\":true,\"internalType\":\"uint256\"},{\"name\":\"txHash\",\"type\":\"bytes32\",\"indexed\":false,\"internalType\":\"bytes32\"}],\"anonymous\":false},{\"type\":\"error\",\"name\":\"AlreadyApproved\",\"inputs\":[]},{\"type\":\"error\",\"name\":\"InvalidBridge\",\"inputs\":[]},{\"type\":\"error\",\"name\":\"InvalidStatement\",\"inputs\":[]},{\"type\":\"error\",\"name\":\"NotAttester\",\"inputs\":[]}]",
	Bin: "0x610140604052348015610010575f80fd5b5060405162000b7638038062000b76833981016040819052610031916101a4565b8351602085015160408601516001600160a01b038316158061005a57506001600160a01b038216155b8061006c57506001600160a01b038116155b806100885750816001600160a01b0316836001600160a01b0316145b806100a45750806001600160a01b0316836001600160a01b0316145b806100c05750806001600160a01b0316826001600160a01b0316145b156100de57604051635b43e1a760e01b815260040160405180910390fd5b8515806100f357506001600160601b03198516155b8061010557506001600160a01b038416155b1561012357604051635b43e1a760e01b815260040160405180910390fd5b6001600160a01b0390811660c05290811660a05290811660805260e0939093526001600160601b03199091166101005216610120525061024b565b634e487b7160e01b5f52604160045260245ffd5b80516001600160a01b0381168114610188575f80fd5b919050565b80516001600160601b031981168114610188575f80fd5b5f805f8060c085870312156101b7575f80fd5b85601f8601126101c5575f80fd5b604051606081016001600160401b03811182821017156101e7576101e761015e565b6040528060608701888111156101fb575f80fd5b875b8181101561021c5761020e81610172565b8352602092830192016101fd565b505191955090935061023290506080860161018d565b915061024060a08601610172565b905092959194509250565b60805160a05160c05160e05161010051610120516108b3620002c35f395f818161027b0152818161030c015261066b01525f8181610160015261036201525f81816102a2015261033301525f81816101cf015261062e01525f818161011801526105f201525f818160d401526105b701526108b35ff3fe608060405234801561000f575f80fd5b50600436106100cb575f3560e01c80639d11dec811610088578063bf7c213111610063578063bf7c213114610241578063c4590f8d14610263578063daf6ca3014610276578063e07782f51461029d575f80fd5b80639d11dec8146101ca578063b6ebe539146101f1578063b984b2cd14610214575f80fd5b80630a1be302146100cf578063102449ae14610113578063215d27d91461013a578063311a38581461015b578063785ffb371461019b5780638bb4bb23146101b5575b5f80fd5b6100f67f000000000000000000000000000000000000000000000000000000000000000081565b6040516001600160a01b0390911681526020015b60405180910390f35b6100f67f000000000000000000000000000000000000000000000000000000000000000081565b61014d61014836600461070c565b6102c4565b60405190815260200161010a565b6101827f000000000000000000000000000000000000000000000000000000000000000081565b6040516001600160601b0319909116815260200161010a565b6101a3600281565b60405160ff909116815260200161010a565b6101c86101c336600461070c565b6103e1565b005b6100f67f000000000000000000000000000000000000000000000000000000000000000081565b6102046101ff366004610784565b6105a1565b604051901515815260200161010a565b6102046102223660046107a4565b600160209081525f928352604080842090915290825290205460ff1681565b6101a361024f3660046107ce565b5f6020819052908152604090205460ff1681565b6102046102713660046107e5565b610668565b6100f67f000000000000000000000000000000000000000000000000000000000000000081565b61014d7f000000000000000000000000000000000000000000000000000000000000000081565b6040805161016060208083018290526014610180840152735177696453616c652f61747465737465642f763160601b6101a08085019190915246848601526001600160a01b037f00000000000000000000000000000000000000000000000000000000000000001660608501527f000000000000000000000000000000000000000000000000000000000000000060808501526001600160601b03197f0000000000000000000000000000000000000000000000000000000000000000811660a086015260c085019b909b5260e08401999099529690981661010082015267ffffffffffffffff948516610120820152928416610140840152921694810194909452805180850390930183526101c0909301909252805191012090565b6103ea336105a1565b610407576040516332ae601560e21b815260040160405180910390fd5b84158061041c57506001600160601b03198416155b8061042f575067ffffffffffffffff8316155b8061044e57508067ffffffffffffffff168267ffffffffffffffff1610155b1561046c5760405163090bd44d60e31b815260040160405180910390fd5b5f61047b8787878787876102c4565b5f81815260016020908152604080832033845290915290205490915060ff16156104b85760405163080fc0bd60e11b815260040160405180910390fd5b5f8181526001602081815260408084203385528252808420805460ff191684179055848452908390528220546104f39160ff90911690610858565b5f8381526020818152604091829020805460ff191660ff851690811790915582518b8152918201529192508991339185917fc61f915d898d9ad0583fb632ed9a65c0d5356d4b125dccc0fdca715577f80701910160405180910390a460011960ff8216016105975787827ff61c2d7b0194ffdb228d3bca1052ac7c56d7592bb6840eb6d13224ded55fd38e8960405161058e91815260200190565b60405180910390a35b5050505050505050565b5f6001600160a01b0382161580159061066257507f00000000000000000000000000000000000000000000000000000000000000006001600160a01b0316826001600160a01b0316148061062657507f00000000000000000000000000000000000000000000000000000000000000006001600160a01b0316826001600160a01b0316145b8061066257507f00000000000000000000000000000000000000000000000000000000000000006001600160a01b0316826001600160a01b0316145b92915050565b5f7f00000000000000000000000000000000000000000000000000000000000000006001600160a01b0316886001600160a01b03161480156106cd575060025f806106b78a8a8a8a8a8a6102c4565b815260208101919091526040015f205460ff1610155b98975050505050505050565b80356001600160601b0319811681146106f0575f80fd5b919050565b803567ffffffffffffffff811681146106f0575f80fd5b5f805f805f8060c08789031215610721575f80fd5b8635955060208701359450610738604088016106d9565b9350610746606088016106f5565b9250610754608088016106f5565b915061076260a088016106f5565b90509295509295509295565b80356001600160a01b03811681146106f0575f80fd5b5f60208284031215610794575f80fd5b61079d8261076e565b9392505050565b5f80604083850312156107b5575f80fd5b823591506107c56020840161076e565b90509250929050565b5f602082840312156107de575f80fd5b5035919050565b5f805f805f805f60e0888a0312156107fb575f80fd5b6108048861076e565b96506020880135955060408801359450610820606089016106d9565b935061082e608089016106f5565b925061083c60a089016106f5565b915061084a60c089016106f5565b905092959891949750929550565b60ff818116838216019081111561066257634e487b7160e01b5f52601160045260245ffdfea264697066735822122025b35c3ad08a8814a421088b3cca5f72fe3376f9839a7294be8c7ce33fe7147e64736f6c63430008180033",
}

// QwidAttestedBridgeABI is the input ABI used to generate the binding from.
// Deprecated: Use QwidAttestedBridgeMetaData.ABI instead.
var QwidAttestedBridgeABI = QwidAttestedBridgeMetaData.ABI

// QwidAttestedBridgeBin is the compiled bytecode used for deploying new contracts.
// Deprecated: Use QwidAttestedBridgeMetaData.Bin instead.
var QwidAttestedBridgeBin = QwidAttestedBridgeMetaData.Bin

// DeployQwidAttestedBridge deploys a new Ethereum contract, binding an instance of QwidAttestedBridge to it.
func DeployQwidAttestedBridge(auth *bind.TransactOpts, backend bind.ContractBackend, attesters [3]common.Address, tag [32]byte, account [20]byte, sale common.Address) (common.Address, *types.Transaction, *QwidAttestedBridge, error) {
	parsed, err := QwidAttestedBridgeMetaData.GetAbi()
	if err != nil {
		return common.Address{}, nil, nil, err
	}
	if parsed == nil {
		return common.Address{}, nil, nil, errors.New("GetABI returned nil")
	}

	address, tx, contract, err := bind.DeployContract(auth, *parsed, common.FromHex(QwidAttestedBridgeBin), backend, attesters, tag, account, sale)
	if err != nil {
		return common.Address{}, nil, nil, err
	}
	return address, tx, &QwidAttestedBridge{QwidAttestedBridgeCaller: QwidAttestedBridgeCaller{contract: contract}, QwidAttestedBridgeTransactor: QwidAttestedBridgeTransactor{contract: contract}, QwidAttestedBridgeFilterer: QwidAttestedBridgeFilterer{contract: contract}}, nil
}

// QwidAttestedBridge is an auto generated Go binding around an Ethereum contract.
type QwidAttestedBridge struct {
	QwidAttestedBridgeCaller     // Read-only binding to the contract
	QwidAttestedBridgeTransactor // Write-only binding to the contract
	QwidAttestedBridgeFilterer   // Log filterer for contract events
}

// QwidAttestedBridgeCaller is an auto generated read-only Go binding around an Ethereum contract.
type QwidAttestedBridgeCaller struct {
	contract *bind.BoundContract // Generic contract wrapper for the low level calls
}

// QwidAttestedBridgeTransactor is an auto generated write-only Go binding around an Ethereum contract.
type QwidAttestedBridgeTransactor struct {
	contract *bind.BoundContract // Generic contract wrapper for the low level calls
}

// QwidAttestedBridgeFilterer is an auto generated log filtering Go binding around an Ethereum contract events.
type QwidAttestedBridgeFilterer struct {
	contract *bind.BoundContract // Generic contract wrapper for the low level calls
}

// QwidAttestedBridgeSession is an auto generated Go binding around an Ethereum contract,
// with pre-set call and transact options.
type QwidAttestedBridgeSession struct {
	Contract     *QwidAttestedBridge // Generic contract binding to set the session for
	CallOpts     bind.CallOpts       // Call options to use throughout this session
	TransactOpts bind.TransactOpts   // Transaction auth options to use throughout this session
}

// QwidAttestedBridgeCallerSession is an auto generated read-only Go binding around an Ethereum contract,
// with pre-set call options.
type QwidAttestedBridgeCallerSession struct {
	Contract *QwidAttestedBridgeCaller // Generic contract caller binding to set the session for
	CallOpts bind.CallOpts             // Call options to use throughout this session
}

// QwidAttestedBridgeTransactorSession is an auto generated write-only Go binding around an Ethereum contract,
// with pre-set transact options.
type QwidAttestedBridgeTransactorSession struct {
	Contract     *QwidAttestedBridgeTransactor // Generic contract transactor binding to set the session for
	TransactOpts bind.TransactOpts             // Transaction auth options to use throughout this session
}

// QwidAttestedBridgeRaw is an auto generated low-level Go binding around an Ethereum contract.
type QwidAttestedBridgeRaw struct {
	Contract *QwidAttestedBridge // Generic contract binding to access the raw methods on
}

// QwidAttestedBridgeCallerRaw is an auto generated low-level read-only Go binding around an Ethereum contract.
type QwidAttestedBridgeCallerRaw struct {
	Contract *QwidAttestedBridgeCaller // Generic read-only contract binding to access the raw methods on
}

// QwidAttestedBridgeTransactorRaw is an auto generated low-level write-only Go binding around an Ethereum contract.
type QwidAttestedBridgeTransactorRaw struct {
	Contract *QwidAttestedBridgeTransactor // Generic write-only contract binding to access the raw methods on
}

// NewQwidAttestedBridge creates a new instance of QwidAttestedBridge, bound to a specific deployed contract.
func NewQwidAttestedBridge(address common.Address, backend bind.ContractBackend) (*QwidAttestedBridge, error) {
	contract, err := bindQwidAttestedBridge(address, backend, backend, backend)
	if err != nil {
		return nil, err
	}
	return &QwidAttestedBridge{QwidAttestedBridgeCaller: QwidAttestedBridgeCaller{contract: contract}, QwidAttestedBridgeTransactor: QwidAttestedBridgeTransactor{contract: contract}, QwidAttestedBridgeFilterer: QwidAttestedBridgeFilterer{contract: contract}}, nil
}

// NewQwidAttestedBridgeCaller creates a new read-only instance of QwidAttestedBridge, bound to a specific deployed contract.
func NewQwidAttestedBridgeCaller(address common.Address, caller bind.ContractCaller) (*QwidAttestedBridgeCaller, error) {
	contract, err := bindQwidAttestedBridge(address, caller, nil, nil)
	if err != nil {
		return nil, err
	}
	return &QwidAttestedBridgeCaller{contract: contract}, nil
}

// NewQwidAttestedBridgeTransactor creates a new write-only instance of QwidAttestedBridge, bound to a specific deployed contract.
func NewQwidAttestedBridgeTransactor(address common.Address, transactor bind.ContractTransactor) (*QwidAttestedBridgeTransactor, error) {
	contract, err := bindQwidAttestedBridge(address, nil, transactor, nil)
	if err != nil {
		return nil, err
	}
	return &QwidAttestedBridgeTransactor{contract: contract}, nil
}

// NewQwidAttestedBridgeFilterer creates a new log filterer instance of QwidAttestedBridge, bound to a specific deployed contract.
func NewQwidAttestedBridgeFilterer(address common.Address, filterer bind.ContractFilterer) (*QwidAttestedBridgeFilterer, error) {
	contract, err := bindQwidAttestedBridge(address, nil, nil, filterer)
	if err != nil {
		return nil, err
	}
	return &QwidAttestedBridgeFilterer{contract: contract}, nil
}

// bindQwidAttestedBridge binds a generic wrapper to an already deployed contract.
func bindQwidAttestedBridge(address common.Address, caller bind.ContractCaller, transactor bind.ContractTransactor, filterer bind.ContractFilterer) (*bind.BoundContract, error) {
	parsed, err := QwidAttestedBridgeMetaData.GetAbi()
	if err != nil {
		return nil, err
	}
	return bind.NewBoundContract(address, *parsed, caller, transactor, filterer), nil
}

// Call invokes the (constant) contract method with params as input values and
// sets the output to result. The result type might be a single field for simple
// returns, a slice of interfaces for anonymous returns and a struct for named
// returns.
func (_QwidAttestedBridge *QwidAttestedBridgeRaw) Call(opts *bind.CallOpts, result *[]interface{}, method string, params ...interface{}) error {
	return _QwidAttestedBridge.Contract.QwidAttestedBridgeCaller.contract.Call(opts, result, method, params...)
}

// Transfer initiates a plain transaction to move funds to the contract, calling
// its default method if one is available.
func (_QwidAttestedBridge *QwidAttestedBridgeRaw) Transfer(opts *bind.TransactOpts) (*types.Transaction, error) {
	return _QwidAttestedBridge.Contract.QwidAttestedBridgeTransactor.contract.Transfer(opts)
}

// Transact invokes the (paid) contract method with params as input values.
func (_QwidAttestedBridge *QwidAttestedBridgeRaw) Transact(opts *bind.TransactOpts, method string, params ...interface{}) (*types.Transaction, error) {
	return _QwidAttestedBridge.Contract.QwidAttestedBridgeTransactor.contract.Transact(opts, method, params...)
}

// Call invokes the (constant) contract method with params as input values and
// sets the output to result. The result type might be a single field for simple
// returns, a slice of interfaces for anonymous returns and a struct for named
// returns.
func (_QwidAttestedBridge *QwidAttestedBridgeCallerRaw) Call(opts *bind.CallOpts, result *[]interface{}, method string, params ...interface{}) error {
	return _QwidAttestedBridge.Contract.contract.Call(opts, result, method, params...)
}

// Transfer initiates a plain transaction to move funds to the contract, calling
// its default method if one is available.
func (_QwidAttestedBridge *QwidAttestedBridgeTransactorRaw) Transfer(opts *bind.TransactOpts) (*types.Transaction, error) {
	return _QwidAttestedBridge.Contract.contract.Transfer(opts)
}

// Transact invokes the (paid) contract method with params as input values.
func (_QwidAttestedBridge *QwidAttestedBridgeTransactorRaw) Transact(opts *bind.TransactOpts, method string, params ...interface{}) (*types.Transaction, error) {
	return _QwidAttestedBridge.Contract.contract.Transact(opts, method, params...)
}

// THRESHOLD is a free data retrieval call binding the contract method 0x785ffb37.
//
// Solidity: function THRESHOLD() view returns(uint8)
func (_QwidAttestedBridge *QwidAttestedBridgeCaller) THRESHOLD(opts *bind.CallOpts) (uint8, error) {
	var out []interface{}
	err := _QwidAttestedBridge.contract.Call(opts, &out, "THRESHOLD")

	if err != nil {
		return *new(uint8), err
	}

	out0 := *abi.ConvertType(out[0], new(uint8)).(*uint8)

	return out0, err

}

// THRESHOLD is a free data retrieval call binding the contract method 0x785ffb37.
//
// Solidity: function THRESHOLD() view returns(uint8)
func (_QwidAttestedBridge *QwidAttestedBridgeSession) THRESHOLD() (uint8, error) {
	return _QwidAttestedBridge.Contract.THRESHOLD(&_QwidAttestedBridge.CallOpts)
}

// THRESHOLD is a free data retrieval call binding the contract method 0x785ffb37.
//
// Solidity: function THRESHOLD() view returns(uint8)
func (_QwidAttestedBridge *QwidAttestedBridgeCallerSession) THRESHOLD() (uint8, error) {
	return _QwidAttestedBridge.Contract.THRESHOLD(&_QwidAttestedBridge.CallOpts)
}

// Approvals is a free data retrieval call binding the contract method 0xbf7c2131.
//
// Solidity: function approvals(bytes32 ) view returns(uint8)
func (_QwidAttestedBridge *QwidAttestedBridgeCaller) Approvals(opts *bind.CallOpts, arg0 [32]byte) (uint8, error) {
	var out []interface{}
	err := _QwidAttestedBridge.contract.Call(opts, &out, "approvals", arg0)

	if err != nil {
		return *new(uint8), err
	}

	out0 := *abi.ConvertType(out[0], new(uint8)).(*uint8)

	return out0, err

}

// Approvals is a free data retrieval call binding the contract method 0xbf7c2131.
//
// Solidity: function approvals(bytes32 ) view returns(uint8)
func (_QwidAttestedBridge *QwidAttestedBridgeSession) Approvals(arg0 [32]byte) (uint8, error) {
	return _QwidAttestedBridge.Contract.Approvals(&_QwidAttestedBridge.CallOpts, arg0)
}

// Approvals is a free data retrieval call binding the contract method 0xbf7c2131.
//
// Solidity: function approvals(bytes32 ) view returns(uint8)
func (_QwidAttestedBridge *QwidAttestedBridgeCallerSession) Approvals(arg0 [32]byte) (uint8, error) {
	return _QwidAttestedBridge.Contract.Approvals(&_QwidAttestedBridge.CallOpts, arg0)
}

// Approved is a free data retrieval call binding the contract method 0xb984b2cd.
//
// Solidity: function approved(bytes32 , address ) view returns(bool)
func (_QwidAttestedBridge *QwidAttestedBridgeCaller) Approved(opts *bind.CallOpts, arg0 [32]byte, arg1 common.Address) (bool, error) {
	var out []interface{}
	err := _QwidAttestedBridge.contract.Call(opts, &out, "approved", arg0, arg1)

	if err != nil {
		return *new(bool), err
	}

	out0 := *abi.ConvertType(out[0], new(bool)).(*bool)

	return out0, err

}

// Approved is a free data retrieval call binding the contract method 0xb984b2cd.
//
// Solidity: function approved(bytes32 , address ) view returns(bool)
func (_QwidAttestedBridge *QwidAttestedBridgeSession) Approved(arg0 [32]byte, arg1 common.Address) (bool, error) {
	return _QwidAttestedBridge.Contract.Approved(&_QwidAttestedBridge.CallOpts, arg0, arg1)
}

// Approved is a free data retrieval call binding the contract method 0xb984b2cd.
//
// Solidity: function approved(bytes32 , address ) view returns(bool)
func (_QwidAttestedBridge *QwidAttestedBridgeCallerSession) Approved(arg0 [32]byte, arg1 common.Address) (bool, error) {
	return _QwidAttestedBridge.Contract.Approved(&_QwidAttestedBridge.CallOpts, arg0, arg1)
}

// Attester0 is a free data retrieval call binding the contract method 0x0a1be302.
//
// Solidity: function attester0() view returns(address)
func (_QwidAttestedBridge *QwidAttestedBridgeCaller) Attester0(opts *bind.CallOpts) (common.Address, error) {
	var out []interface{}
	err := _QwidAttestedBridge.contract.Call(opts, &out, "attester0")

	if err != nil {
		return *new(common.Address), err
	}

	out0 := *abi.ConvertType(out[0], new(common.Address)).(*common.Address)

	return out0, err

}

// Attester0 is a free data retrieval call binding the contract method 0x0a1be302.
//
// Solidity: function attester0() view returns(address)
func (_QwidAttestedBridge *QwidAttestedBridgeSession) Attester0() (common.Address, error) {
	return _QwidAttestedBridge.Contract.Attester0(&_QwidAttestedBridge.CallOpts)
}

// Attester0 is a free data retrieval call binding the contract method 0x0a1be302.
//
// Solidity: function attester0() view returns(address)
func (_QwidAttestedBridge *QwidAttestedBridgeCallerSession) Attester0() (common.Address, error) {
	return _QwidAttestedBridge.Contract.Attester0(&_QwidAttestedBridge.CallOpts)
}

// Attester1 is a free data retrieval call binding the contract method 0x102449ae.
//
// Solidity: function attester1() view returns(address)
func (_QwidAttestedBridge *QwidAttestedBridgeCaller) Attester1(opts *bind.CallOpts) (common.Address, error) {
	var out []interface{}
	err := _QwidAttestedBridge.contract.Call(opts, &out, "attester1")

	if err != nil {
		return *new(common.Address), err
	}

	out0 := *abi.ConvertType(out[0], new(common.Address)).(*common.Address)

	return out0, err

}

// Attester1 is a free data retrieval call binding the contract method 0x102449ae.
//
// Solidity: function attester1() view returns(address)
func (_QwidAttestedBridge *QwidAttestedBridgeSession) Attester1() (common.Address, error) {
	return _QwidAttestedBridge.Contract.Attester1(&_QwidAttestedBridge.CallOpts)
}

// Attester1 is a free data retrieval call binding the contract method 0x102449ae.
//
// Solidity: function attester1() view returns(address)
func (_QwidAttestedBridge *QwidAttestedBridgeCallerSession) Attester1() (common.Address, error) {
	return _QwidAttestedBridge.Contract.Attester1(&_QwidAttestedBridge.CallOpts)
}

// Attester2 is a free data retrieval call binding the contract method 0x9d11dec8.
//
// Solidity: function attester2() view returns(address)
func (_QwidAttestedBridge *QwidAttestedBridgeCaller) Attester2(opts *bind.CallOpts) (common.Address, error) {
	var out []interface{}
	err := _QwidAttestedBridge.contract.Call(opts, &out, "attester2")

	if err != nil {
		return *new(common.Address), err
	}

	out0 := *abi.ConvertType(out[0], new(common.Address)).(*common.Address)

	return out0, err

}

// Attester2 is a free data retrieval call binding the contract method 0x9d11dec8.
//
// Solidity: function attester2() view returns(address)
func (_QwidAttestedBridge *QwidAttestedBridgeSession) Attester2() (common.Address, error) {
	return _QwidAttestedBridge.Contract.Attester2(&_QwidAttestedBridge.CallOpts)
}

// Attester2 is a free data retrieval call binding the contract method 0x9d11dec8.
//
// Solidity: function attester2() view returns(address)
func (_QwidAttestedBridge *QwidAttestedBridgeCallerSession) Attester2() (common.Address, error) {
	return _QwidAttestedBridge.Contract.Attester2(&_QwidAttestedBridge.CallOpts)
}

// DeliveryAccount is a free data retrieval call binding the contract method 0x311a3858.
//
// Solidity: function deliveryAccount() view returns(bytes20)
func (_QwidAttestedBridge *QwidAttestedBridgeCaller) DeliveryAccount(opts *bind.CallOpts) ([20]byte, error) {
	var out []interface{}
	err := _QwidAttestedBridge.contract.Call(opts, &out, "deliveryAccount")

	if err != nil {
		return *new([20]byte), err
	}

	out0 := *abi.ConvertType(out[0], new([20]byte)).(*[20]byte)

	return out0, err

}

// DeliveryAccount is a free data retrieval call binding the contract method 0x311a3858.
//
// Solidity: function deliveryAccount() view returns(bytes20)
func (_QwidAttestedBridge *QwidAttestedBridgeSession) DeliveryAccount() ([20]byte, error) {
	return _QwidAttestedBridge.Contract.DeliveryAccount(&_QwidAttestedBridge.CallOpts)
}

// DeliveryAccount is a free data retrieval call binding the contract method 0x311a3858.
//
// Solidity: function deliveryAccount() view returns(bytes20)
func (_QwidAttestedBridge *QwidAttestedBridgeCallerSession) DeliveryAccount() ([20]byte, error) {
	return _QwidAttestedBridge.Contract.DeliveryAccount(&_QwidAttestedBridge.CallOpts)
}

// IsAttester is a free data retrieval call binding the contract method 0xb6ebe539.
//
// Solidity: function isAttester(address who) view returns(bool)
func (_QwidAttestedBridge *QwidAttestedBridgeCaller) IsAttester(opts *bind.CallOpts, who common.Address) (bool, error) {
	var out []interface{}
	err := _QwidAttestedBridge.contract.Call(opts, &out, "isAttester", who)

	if err != nil {
		return *new(bool), err
	}

	out0 := *abi.ConvertType(out[0], new(bool)).(*bool)

	return out0, err

}

// IsAttester is a free data retrieval call binding the contract method 0xb6ebe539.
//
// Solidity: function isAttester(address who) view returns(bool)
func (_QwidAttestedBridge *QwidAttestedBridgeSession) IsAttester(who common.Address) (bool, error) {
	return _QwidAttestedBridge.Contract.IsAttester(&_QwidAttestedBridge.CallOpts, who)
}

// IsAttester is a free data retrieval call binding the contract method 0xb6ebe539.
//
// Solidity: function isAttester(address who) view returns(bool)
func (_QwidAttestedBridge *QwidAttestedBridgeCallerSession) IsAttester(who common.Address) (bool, error) {
	return _QwidAttestedBridge.Contract.IsAttester(&_QwidAttestedBridge.CallOpts, who)
}

// IsSettled is a free data retrieval call binding the contract method 0xc4590f8d.
//
// Solidity: function isSettled(address sale, uint256 id, bytes32 txHash, bytes20 recipient, uint64 amount, uint64 earliestDelivery, uint64 settleDeadline) view returns(bool)
func (_QwidAttestedBridge *QwidAttestedBridgeCaller) IsSettled(opts *bind.CallOpts, sale common.Address, id *big.Int, txHash [32]byte, recipient [20]byte, amount uint64, earliestDelivery uint64, settleDeadline uint64) (bool, error) {
	var out []interface{}
	err := _QwidAttestedBridge.contract.Call(opts, &out, "isSettled", sale, id, txHash, recipient, amount, earliestDelivery, settleDeadline)

	if err != nil {
		return *new(bool), err
	}

	out0 := *abi.ConvertType(out[0], new(bool)).(*bool)

	return out0, err

}

// IsSettled is a free data retrieval call binding the contract method 0xc4590f8d.
//
// Solidity: function isSettled(address sale, uint256 id, bytes32 txHash, bytes20 recipient, uint64 amount, uint64 earliestDelivery, uint64 settleDeadline) view returns(bool)
func (_QwidAttestedBridge *QwidAttestedBridgeSession) IsSettled(sale common.Address, id *big.Int, txHash [32]byte, recipient [20]byte, amount uint64, earliestDelivery uint64, settleDeadline uint64) (bool, error) {
	return _QwidAttestedBridge.Contract.IsSettled(&_QwidAttestedBridge.CallOpts, sale, id, txHash, recipient, amount, earliestDelivery, settleDeadline)
}

// IsSettled is a free data retrieval call binding the contract method 0xc4590f8d.
//
// Solidity: function isSettled(address sale, uint256 id, bytes32 txHash, bytes20 recipient, uint64 amount, uint64 earliestDelivery, uint64 settleDeadline) view returns(bool)
func (_QwidAttestedBridge *QwidAttestedBridgeCallerSession) IsSettled(sale common.Address, id *big.Int, txHash [32]byte, recipient [20]byte, amount uint64, earliestDelivery uint64, settleDeadline uint64) (bool, error) {
	return _QwidAttestedBridge.Contract.IsSettled(&_QwidAttestedBridge.CallOpts, sale, id, txHash, recipient, amount, earliestDelivery, settleDeadline)
}

// QwidChainTag is a free data retrieval call binding the contract method 0xe07782f5.
//
// Solidity: function qwidChainTag() view returns(bytes32)
func (_QwidAttestedBridge *QwidAttestedBridgeCaller) QwidChainTag(opts *bind.CallOpts) ([32]byte, error) {
	var out []interface{}
	err := _QwidAttestedBridge.contract.Call(opts, &out, "qwidChainTag")

	if err != nil {
		return *new([32]byte), err
	}

	out0 := *abi.ConvertType(out[0], new([32]byte)).(*[32]byte)

	return out0, err

}

// QwidChainTag is a free data retrieval call binding the contract method 0xe07782f5.
//
// Solidity: function qwidChainTag() view returns(bytes32)
func (_QwidAttestedBridge *QwidAttestedBridgeSession) QwidChainTag() ([32]byte, error) {
	return _QwidAttestedBridge.Contract.QwidChainTag(&_QwidAttestedBridge.CallOpts)
}

// QwidChainTag is a free data retrieval call binding the contract method 0xe07782f5.
//
// Solidity: function qwidChainTag() view returns(bytes32)
func (_QwidAttestedBridge *QwidAttestedBridgeCallerSession) QwidChainTag() ([32]byte, error) {
	return _QwidAttestedBridge.Contract.QwidChainTag(&_QwidAttestedBridge.CallOpts)
}

// SaleContract is a free data retrieval call binding the contract method 0xdaf6ca30.
//
// Solidity: function saleContract() view returns(address)
func (_QwidAttestedBridge *QwidAttestedBridgeCaller) SaleContract(opts *bind.CallOpts) (common.Address, error) {
	var out []interface{}
	err := _QwidAttestedBridge.contract.Call(opts, &out, "saleContract")

	if err != nil {
		return *new(common.Address), err
	}

	out0 := *abi.ConvertType(out[0], new(common.Address)).(*common.Address)

	return out0, err

}

// SaleContract is a free data retrieval call binding the contract method 0xdaf6ca30.
//
// Solidity: function saleContract() view returns(address)
func (_QwidAttestedBridge *QwidAttestedBridgeSession) SaleContract() (common.Address, error) {
	return _QwidAttestedBridge.Contract.SaleContract(&_QwidAttestedBridge.CallOpts)
}

// SaleContract is a free data retrieval call binding the contract method 0xdaf6ca30.
//
// Solidity: function saleContract() view returns(address)
func (_QwidAttestedBridge *QwidAttestedBridgeCallerSession) SaleContract() (common.Address, error) {
	return _QwidAttestedBridge.Contract.SaleContract(&_QwidAttestedBridge.CallOpts)
}

// StatementOf is a free data retrieval call binding the contract method 0x215d27d9.
//
// Solidity: function statementOf(uint256 id, bytes32 txHash, bytes20 recipient, uint64 amount, uint64 earliestDelivery, uint64 settleDeadline) view returns(bytes32)
func (_QwidAttestedBridge *QwidAttestedBridgeCaller) StatementOf(opts *bind.CallOpts, id *big.Int, txHash [32]byte, recipient [20]byte, amount uint64, earliestDelivery uint64, settleDeadline uint64) ([32]byte, error) {
	var out []interface{}
	err := _QwidAttestedBridge.contract.Call(opts, &out, "statementOf", id, txHash, recipient, amount, earliestDelivery, settleDeadline)

	if err != nil {
		return *new([32]byte), err
	}

	out0 := *abi.ConvertType(out[0], new([32]byte)).(*[32]byte)

	return out0, err

}

// StatementOf is a free data retrieval call binding the contract method 0x215d27d9.
//
// Solidity: function statementOf(uint256 id, bytes32 txHash, bytes20 recipient, uint64 amount, uint64 earliestDelivery, uint64 settleDeadline) view returns(bytes32)
func (_QwidAttestedBridge *QwidAttestedBridgeSession) StatementOf(id *big.Int, txHash [32]byte, recipient [20]byte, amount uint64, earliestDelivery uint64, settleDeadline uint64) ([32]byte, error) {
	return _QwidAttestedBridge.Contract.StatementOf(&_QwidAttestedBridge.CallOpts, id, txHash, recipient, amount, earliestDelivery, settleDeadline)
}

// StatementOf is a free data retrieval call binding the contract method 0x215d27d9.
//
// Solidity: function statementOf(uint256 id, bytes32 txHash, bytes20 recipient, uint64 amount, uint64 earliestDelivery, uint64 settleDeadline) view returns(bytes32)
func (_QwidAttestedBridge *QwidAttestedBridgeCallerSession) StatementOf(id *big.Int, txHash [32]byte, recipient [20]byte, amount uint64, earliestDelivery uint64, settleDeadline uint64) ([32]byte, error) {
	return _QwidAttestedBridge.Contract.StatementOf(&_QwidAttestedBridge.CallOpts, id, txHash, recipient, amount, earliestDelivery, settleDeadline)
}

// Approve is a paid mutator transaction binding the contract method 0x8bb4bb23.
//
// Solidity: function approve(uint256 id, bytes32 txHash, bytes20 recipient, uint64 amount, uint64 earliestDelivery, uint64 settleDeadline) returns()
func (_QwidAttestedBridge *QwidAttestedBridgeTransactor) Approve(opts *bind.TransactOpts, id *big.Int, txHash [32]byte, recipient [20]byte, amount uint64, earliestDelivery uint64, settleDeadline uint64) (*types.Transaction, error) {
	return _QwidAttestedBridge.contract.Transact(opts, "approve", id, txHash, recipient, amount, earliestDelivery, settleDeadline)
}

// Approve is a paid mutator transaction binding the contract method 0x8bb4bb23.
//
// Solidity: function approve(uint256 id, bytes32 txHash, bytes20 recipient, uint64 amount, uint64 earliestDelivery, uint64 settleDeadline) returns()
func (_QwidAttestedBridge *QwidAttestedBridgeSession) Approve(id *big.Int, txHash [32]byte, recipient [20]byte, amount uint64, earliestDelivery uint64, settleDeadline uint64) (*types.Transaction, error) {
	return _QwidAttestedBridge.Contract.Approve(&_QwidAttestedBridge.TransactOpts, id, txHash, recipient, amount, earliestDelivery, settleDeadline)
}

// Approve is a paid mutator transaction binding the contract method 0x8bb4bb23.
//
// Solidity: function approve(uint256 id, bytes32 txHash, bytes20 recipient, uint64 amount, uint64 earliestDelivery, uint64 settleDeadline) returns()
func (_QwidAttestedBridge *QwidAttestedBridgeTransactorSession) Approve(id *big.Int, txHash [32]byte, recipient [20]byte, amount uint64, earliestDelivery uint64, settleDeadline uint64) (*types.Transaction, error) {
	return _QwidAttestedBridge.Contract.Approve(&_QwidAttestedBridge.TransactOpts, id, txHash, recipient, amount, earliestDelivery, settleDeadline)
}

// QwidAttestedBridgeApprovedIterator is returned from FilterApproved and is used to iterate over the raw logs and unpacked data for Approved events raised by the QwidAttestedBridge contract.
type QwidAttestedBridgeApprovedIterator struct {
	Event *QwidAttestedBridgeApproved // Event containing the contract specifics and raw log

	contract *bind.BoundContract // Generic contract to use for unpacking event data
	event    string              // Event name to use for unpacking event data

	logs chan types.Log        // Log channel receiving the found contract events
	sub  ethereum.Subscription // Subscription for errors, completion and termination
	done bool                  // Whether the subscription completed delivering logs
	fail error                 // Occurred error to stop iteration
}

// Next advances the iterator to the subsequent event, returning whether there
// are any more events found. In case of a retrieval or parsing error, false is
// returned and Error() can be queried for the exact failure.
func (it *QwidAttestedBridgeApprovedIterator) Next() bool {
	// If the iterator failed, stop iterating
	if it.fail != nil {
		return false
	}
	// If the iterator completed, deliver directly whatever's available
	if it.done {
		select {
		case log := <-it.logs:
			it.Event = new(QwidAttestedBridgeApproved)
			if err := it.contract.UnpackLog(it.Event, it.event, log); err != nil {
				it.fail = err
				return false
			}
			it.Event.Raw = log
			return true

		default:
			return false
		}
	}
	// Iterator still in progress, wait for either a data or an error event
	select {
	case log := <-it.logs:
		it.Event = new(QwidAttestedBridgeApproved)
		if err := it.contract.UnpackLog(it.Event, it.event, log); err != nil {
			it.fail = err
			return false
		}
		it.Event.Raw = log
		return true

	case err := <-it.sub.Err():
		it.done = true
		it.fail = err
		return it.Next()
	}
}

// Error returns any retrieval or parsing error occurred during filtering.
func (it *QwidAttestedBridgeApprovedIterator) Error() error {
	return it.fail
}

// Close terminates the iteration process, releasing any pending underlying
// resources.
func (it *QwidAttestedBridgeApprovedIterator) Close() error {
	it.sub.Unsubscribe()
	return nil
}

// QwidAttestedBridgeApproved represents a Approved event raised by the QwidAttestedBridge contract.
type QwidAttestedBridgeApproved struct {
	Statement [32]byte
	Attester  common.Address
	Id        *big.Int
	TxHash    [32]byte
	Approvals uint8
	Raw       types.Log // Blockchain specific contextual infos
}

// FilterApproved is a free log retrieval operation binding the contract event 0xc61f915d898d9ad0583fb632ed9a65c0d5356d4b125dccc0fdca715577f80701.
//
// Solidity: event Approved(bytes32 indexed statement, address indexed attester, uint256 indexed id, bytes32 txHash, uint8 approvals)
func (_QwidAttestedBridge *QwidAttestedBridgeFilterer) FilterApproved(opts *bind.FilterOpts, statement [][32]byte, attester []common.Address, id []*big.Int) (*QwidAttestedBridgeApprovedIterator, error) {

	var statementRule []interface{}
	for _, statementItem := range statement {
		statementRule = append(statementRule, statementItem)
	}
	var attesterRule []interface{}
	for _, attesterItem := range attester {
		attesterRule = append(attesterRule, attesterItem)
	}
	var idRule []interface{}
	for _, idItem := range id {
		idRule = append(idRule, idItem)
	}

	logs, sub, err := _QwidAttestedBridge.contract.FilterLogs(opts, "Approved", statementRule, attesterRule, idRule)
	if err != nil {
		return nil, err
	}
	return &QwidAttestedBridgeApprovedIterator{contract: _QwidAttestedBridge.contract, event: "Approved", logs: logs, sub: sub}, nil
}

// WatchApproved is a free log subscription operation binding the contract event 0xc61f915d898d9ad0583fb632ed9a65c0d5356d4b125dccc0fdca715577f80701.
//
// Solidity: event Approved(bytes32 indexed statement, address indexed attester, uint256 indexed id, bytes32 txHash, uint8 approvals)
func (_QwidAttestedBridge *QwidAttestedBridgeFilterer) WatchApproved(opts *bind.WatchOpts, sink chan<- *QwidAttestedBridgeApproved, statement [][32]byte, attester []common.Address, id []*big.Int) (event.Subscription, error) {

	var statementRule []interface{}
	for _, statementItem := range statement {
		statementRule = append(statementRule, statementItem)
	}
	var attesterRule []interface{}
	for _, attesterItem := range attester {
		attesterRule = append(attesterRule, attesterItem)
	}
	var idRule []interface{}
	for _, idItem := range id {
		idRule = append(idRule, idItem)
	}

	logs, sub, err := _QwidAttestedBridge.contract.WatchLogs(opts, "Approved", statementRule, attesterRule, idRule)
	if err != nil {
		return nil, err
	}
	return event.NewSubscription(func(quit <-chan struct{}) error {
		defer sub.Unsubscribe()
		for {
			select {
			case log := <-logs:
				// New log arrived, parse the event and forward to the user
				event := new(QwidAttestedBridgeApproved)
				if err := _QwidAttestedBridge.contract.UnpackLog(event, "Approved", log); err != nil {
					// If the signature doesn't match, skip this log.
					if errors.Is(err, bind.ErrEventSignatureMismatch) {
						continue
					}
					return err
				}
				event.Raw = log

				select {
				case sink <- event:
				case err := <-sub.Err():
					return err
				case <-quit:
					return nil
				}
			case err := <-sub.Err():
				return err
			case <-quit:
				return nil
			}
		}
	}), nil
}

// ParseApproved is a log parse operation binding the contract event 0xc61f915d898d9ad0583fb632ed9a65c0d5356d4b125dccc0fdca715577f80701.
//
// Solidity: event Approved(bytes32 indexed statement, address indexed attester, uint256 indexed id, bytes32 txHash, uint8 approvals)
func (_QwidAttestedBridge *QwidAttestedBridgeFilterer) ParseApproved(log types.Log) (*QwidAttestedBridgeApproved, error) {
	event := new(QwidAttestedBridgeApproved)
	if err := _QwidAttestedBridge.contract.UnpackLog(event, "Approved", log); err != nil {
		return nil, err
	}
	event.Raw = log
	return event, nil
}

// QwidAttestedBridgeDeliverySettledIterator is returned from FilterDeliverySettled and is used to iterate over the raw logs and unpacked data for DeliverySettled events raised by the QwidAttestedBridge contract.
type QwidAttestedBridgeDeliverySettledIterator struct {
	Event *QwidAttestedBridgeDeliverySettled // Event containing the contract specifics and raw log

	contract *bind.BoundContract // Generic contract to use for unpacking event data
	event    string              // Event name to use for unpacking event data

	logs chan types.Log        // Log channel receiving the found contract events
	sub  ethereum.Subscription // Subscription for errors, completion and termination
	done bool                  // Whether the subscription completed delivering logs
	fail error                 // Occurred error to stop iteration
}

// Next advances the iterator to the subsequent event, returning whether there
// are any more events found. In case of a retrieval or parsing error, false is
// returned and Error() can be queried for the exact failure.
func (it *QwidAttestedBridgeDeliverySettledIterator) Next() bool {
	// If the iterator failed, stop iterating
	if it.fail != nil {
		return false
	}
	// If the iterator completed, deliver directly whatever's available
	if it.done {
		select {
		case log := <-it.logs:
			it.Event = new(QwidAttestedBridgeDeliverySettled)
			if err := it.contract.UnpackLog(it.Event, it.event, log); err != nil {
				it.fail = err
				return false
			}
			it.Event.Raw = log
			return true

		default:
			return false
		}
	}
	// Iterator still in progress, wait for either a data or an error event
	select {
	case log := <-it.logs:
		it.Event = new(QwidAttestedBridgeDeliverySettled)
		if err := it.contract.UnpackLog(it.Event, it.event, log); err != nil {
			it.fail = err
			return false
		}
		it.Event.Raw = log
		return true

	case err := <-it.sub.Err():
		it.done = true
		it.fail = err
		return it.Next()
	}
}

// Error returns any retrieval or parsing error occurred during filtering.
func (it *QwidAttestedBridgeDeliverySettledIterator) Error() error {
	return it.fail
}

// Close terminates the iteration process, releasing any pending underlying
// resources.
func (it *QwidAttestedBridgeDeliverySettledIterator) Close() error {
	it.sub.Unsubscribe()
	return nil
}

// QwidAttestedBridgeDeliverySettled represents a DeliverySettled event raised by the QwidAttestedBridge contract.
type QwidAttestedBridgeDeliverySettled struct {
	Statement [32]byte
	Id        *big.Int
	TxHash    [32]byte
	Raw       types.Log // Blockchain specific contextual infos
}

// FilterDeliverySettled is a free log retrieval operation binding the contract event 0xf61c2d7b0194ffdb228d3bca1052ac7c56d7592bb6840eb6d13224ded55fd38e.
//
// Solidity: event DeliverySettled(bytes32 indexed statement, uint256 indexed id, bytes32 txHash)
func (_QwidAttestedBridge *QwidAttestedBridgeFilterer) FilterDeliverySettled(opts *bind.FilterOpts, statement [][32]byte, id []*big.Int) (*QwidAttestedBridgeDeliverySettledIterator, error) {

	var statementRule []interface{}
	for _, statementItem := range statement {
		statementRule = append(statementRule, statementItem)
	}
	var idRule []interface{}
	for _, idItem := range id {
		idRule = append(idRule, idItem)
	}

	logs, sub, err := _QwidAttestedBridge.contract.FilterLogs(opts, "DeliverySettled", statementRule, idRule)
	if err != nil {
		return nil, err
	}
	return &QwidAttestedBridgeDeliverySettledIterator{contract: _QwidAttestedBridge.contract, event: "DeliverySettled", logs: logs, sub: sub}, nil
}

// WatchDeliverySettled is a free log subscription operation binding the contract event 0xf61c2d7b0194ffdb228d3bca1052ac7c56d7592bb6840eb6d13224ded55fd38e.
//
// Solidity: event DeliverySettled(bytes32 indexed statement, uint256 indexed id, bytes32 txHash)
func (_QwidAttestedBridge *QwidAttestedBridgeFilterer) WatchDeliverySettled(opts *bind.WatchOpts, sink chan<- *QwidAttestedBridgeDeliverySettled, statement [][32]byte, id []*big.Int) (event.Subscription, error) {

	var statementRule []interface{}
	for _, statementItem := range statement {
		statementRule = append(statementRule, statementItem)
	}
	var idRule []interface{}
	for _, idItem := range id {
		idRule = append(idRule, idItem)
	}

	logs, sub, err := _QwidAttestedBridge.contract.WatchLogs(opts, "DeliverySettled", statementRule, idRule)
	if err != nil {
		return nil, err
	}
	return event.NewSubscription(func(quit <-chan struct{}) error {
		defer sub.Unsubscribe()
		for {
			select {
			case log := <-logs:
				// New log arrived, parse the event and forward to the user
				event := new(QwidAttestedBridgeDeliverySettled)
				if err := _QwidAttestedBridge.contract.UnpackLog(event, "DeliverySettled", log); err != nil {
					// If the signature doesn't match, skip this log.
					if errors.Is(err, bind.ErrEventSignatureMismatch) {
						continue
					}
					return err
				}
				event.Raw = log

				select {
				case sink <- event:
				case err := <-sub.Err():
					return err
				case <-quit:
					return nil
				}
			case err := <-sub.Err():
				return err
			case <-quit:
				return nil
			}
		}
	}), nil
}

// ParseDeliverySettled is a log parse operation binding the contract event 0xf61c2d7b0194ffdb228d3bca1052ac7c56d7592bb6840eb6d13224ded55fd38e.
//
// Solidity: event DeliverySettled(bytes32 indexed statement, uint256 indexed id, bytes32 txHash)
func (_QwidAttestedBridge *QwidAttestedBridgeFilterer) ParseDeliverySettled(log types.Log) (*QwidAttestedBridgeDeliverySettled, error) {
	event := new(QwidAttestedBridgeDeliverySettled)
	if err := _QwidAttestedBridge.contract.UnpackLog(event, "DeliverySettled", log); err != nil {
		return nil, err
	}
	event.Raw = log
	return event, nil
}
