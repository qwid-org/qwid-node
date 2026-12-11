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

// MockDeliveryBridgeMetaData contains all meta data concerning the MockDeliveryBridge contract.
var MockDeliveryBridgeMetaData = &bind.MetaData{
	ABI: "[{\"type\":\"function\",\"name\":\"configure\",\"inputs\":[{\"name\":\"sale\",\"type\":\"address\",\"internalType\":\"address\"},{\"name\":\"tag\",\"type\":\"bytes32\",\"internalType\":\"bytes32\"},{\"name\":\"account\",\"type\":\"bytes20\",\"internalType\":\"bytes20\"}],\"outputs\":[],\"stateMutability\":\"nonpayable\"},{\"type\":\"function\",\"name\":\"deliveryAccount\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"bytes20\",\"internalType\":\"bytes20\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"isSettled\",\"inputs\":[{\"name\":\"sale\",\"type\":\"address\",\"internalType\":\"address\"},{\"name\":\"id\",\"type\":\"uint256\",\"internalType\":\"uint256\"},{\"name\":\"txHash\",\"type\":\"bytes32\",\"internalType\":\"bytes32\"},{\"name\":\"recipient\",\"type\":\"bytes20\",\"internalType\":\"bytes20\"},{\"name\":\"amount\",\"type\":\"uint64\",\"internalType\":\"uint64\"},{\"name\":\"earliestDelivery\",\"type\":\"uint64\",\"internalType\":\"uint64\"},{\"name\":\"settleDeadline\",\"type\":\"uint64\",\"internalType\":\"uint64\"}],\"outputs\":[{\"name\":\"\",\"type\":\"bool\",\"internalType\":\"bool\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"qwidChainTag\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"bytes32\",\"internalType\":\"bytes32\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"record\",\"inputs\":[{\"name\":\"sale\",\"type\":\"address\",\"internalType\":\"address\"},{\"name\":\"id\",\"type\":\"uint256\",\"internalType\":\"uint256\"},{\"name\":\"txHash\",\"type\":\"bytes32\",\"internalType\":\"bytes32\"},{\"name\":\"recipient\",\"type\":\"bytes20\",\"internalType\":\"bytes20\"},{\"name\":\"amount\",\"type\":\"uint64\",\"internalType\":\"uint64\"},{\"name\":\"earliestDelivery\",\"type\":\"uint64\",\"internalType\":\"uint64\"},{\"name\":\"settleDeadline\",\"type\":\"uint64\",\"internalType\":\"uint64\"}],\"outputs\":[],\"stateMutability\":\"nonpayable\"},{\"type\":\"function\",\"name\":\"saleContract\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"address\",\"internalType\":\"address\"}],\"stateMutability\":\"view\"}]",
	Bin: "0x608060405234801561000f575f80fd5b5061037f8061001d5f395ff3fe608060405234801561000f575f80fd5b5060043610610060575f3560e01c8063213fdf2514610064578063311a3858146100aa578063c4590f8d146100d5578063daf6ca30146100f8578063ddf7ee1414610122578063e07782f514610135575b5f80fd5b6100a8610072366004610231565b5f80546001600160a01b039094166001600160a01b03199485161790556001919091556002805460609290921c91909216179055565b005b6002546100b79060601b81565b6040516001600160601b031990911681526020015b60405180910390f35b6100e86100e3366004610281565b61014c565b60405190151581526020016100cc565b5f5461010a906001600160a01b031681565b6040516001600160a01b0390911681526020016100cc565b6100a8610130366004610281565b6101a1565b61013e60015481565b6040519081526020016100cc565b5f60035f8989898989898960405160200161016d97969594939291906102f4565b60408051808303601f190181529181528151602092830120835290820192909252015f205460ff1698975050505050505050565b600160035f898989898989896040516020016101c397969594939291906102f4565b60408051808303601f190181529181528151602092830120835290820192909252015f20805460ff191691151591909117905550505050505050565b80356001600160a01b0381168114610215575f80fd5b919050565b80356001600160601b031981168114610215575f80fd5b5f805f60608486031215610243575f80fd5b61024c846101ff565b9250602084013591506102616040850161021a565b90509250925092565b803567ffffffffffffffff81168114610215575f80fd5b5f805f805f805f60e0888a031215610297575f80fd5b6102a0886101ff565b965060208801359550604088013594506102bc6060890161021a565b93506102ca6080890161026a565b92506102d860a0890161026a565b91506102e660c0890161026a565b905092959891949750929550565b6001600160a01b03979097168752602087019590955260408601939093526001600160601b031991909116606085015267ffffffffffffffff908116608085015290811660a08401521660c082015260e0019056fea264697066735822122045e8afcc14cbb1f5600cee13eef612f8b618fef6ca015abe5816431d3624045464736f6c63430008180033",
}

// MockDeliveryBridgeABI is the input ABI used to generate the binding from.
// Deprecated: Use MockDeliveryBridgeMetaData.ABI instead.
var MockDeliveryBridgeABI = MockDeliveryBridgeMetaData.ABI

// MockDeliveryBridgeBin is the compiled bytecode used for deploying new contracts.
// Deprecated: Use MockDeliveryBridgeMetaData.Bin instead.
var MockDeliveryBridgeBin = MockDeliveryBridgeMetaData.Bin

// DeployMockDeliveryBridge deploys a new Ethereum contract, binding an instance of MockDeliveryBridge to it.
func DeployMockDeliveryBridge(auth *bind.TransactOpts, backend bind.ContractBackend) (common.Address, *types.Transaction, *MockDeliveryBridge, error) {
	parsed, err := MockDeliveryBridgeMetaData.GetAbi()
	if err != nil {
		return common.Address{}, nil, nil, err
	}
	if parsed == nil {
		return common.Address{}, nil, nil, errors.New("GetABI returned nil")
	}

	address, tx, contract, err := bind.DeployContract(auth, *parsed, common.FromHex(MockDeliveryBridgeBin), backend)
	if err != nil {
		return common.Address{}, nil, nil, err
	}
	return address, tx, &MockDeliveryBridge{MockDeliveryBridgeCaller: MockDeliveryBridgeCaller{contract: contract}, MockDeliveryBridgeTransactor: MockDeliveryBridgeTransactor{contract: contract}, MockDeliveryBridgeFilterer: MockDeliveryBridgeFilterer{contract: contract}}, nil
}

// MockDeliveryBridge is an auto generated Go binding around an Ethereum contract.
type MockDeliveryBridge struct {
	MockDeliveryBridgeCaller     // Read-only binding to the contract
	MockDeliveryBridgeTransactor // Write-only binding to the contract
	MockDeliveryBridgeFilterer   // Log filterer for contract events
}

// MockDeliveryBridgeCaller is an auto generated read-only Go binding around an Ethereum contract.
type MockDeliveryBridgeCaller struct {
	contract *bind.BoundContract // Generic contract wrapper for the low level calls
}

// MockDeliveryBridgeTransactor is an auto generated write-only Go binding around an Ethereum contract.
type MockDeliveryBridgeTransactor struct {
	contract *bind.BoundContract // Generic contract wrapper for the low level calls
}

// MockDeliveryBridgeFilterer is an auto generated log filtering Go binding around an Ethereum contract events.
type MockDeliveryBridgeFilterer struct {
	contract *bind.BoundContract // Generic contract wrapper for the low level calls
}

// MockDeliveryBridgeSession is an auto generated Go binding around an Ethereum contract,
// with pre-set call and transact options.
type MockDeliveryBridgeSession struct {
	Contract     *MockDeliveryBridge // Generic contract binding to set the session for
	CallOpts     bind.CallOpts       // Call options to use throughout this session
	TransactOpts bind.TransactOpts   // Transaction auth options to use throughout this session
}

// MockDeliveryBridgeCallerSession is an auto generated read-only Go binding around an Ethereum contract,
// with pre-set call options.
type MockDeliveryBridgeCallerSession struct {
	Contract *MockDeliveryBridgeCaller // Generic contract caller binding to set the session for
	CallOpts bind.CallOpts             // Call options to use throughout this session
}

// MockDeliveryBridgeTransactorSession is an auto generated write-only Go binding around an Ethereum contract,
// with pre-set transact options.
type MockDeliveryBridgeTransactorSession struct {
	Contract     *MockDeliveryBridgeTransactor // Generic contract transactor binding to set the session for
	TransactOpts bind.TransactOpts             // Transaction auth options to use throughout this session
}

// MockDeliveryBridgeRaw is an auto generated low-level Go binding around an Ethereum contract.
type MockDeliveryBridgeRaw struct {
	Contract *MockDeliveryBridge // Generic contract binding to access the raw methods on
}

// MockDeliveryBridgeCallerRaw is an auto generated low-level read-only Go binding around an Ethereum contract.
type MockDeliveryBridgeCallerRaw struct {
	Contract *MockDeliveryBridgeCaller // Generic read-only contract binding to access the raw methods on
}

// MockDeliveryBridgeTransactorRaw is an auto generated low-level write-only Go binding around an Ethereum contract.
type MockDeliveryBridgeTransactorRaw struct {
	Contract *MockDeliveryBridgeTransactor // Generic write-only contract binding to access the raw methods on
}

// NewMockDeliveryBridge creates a new instance of MockDeliveryBridge, bound to a specific deployed contract.
func NewMockDeliveryBridge(address common.Address, backend bind.ContractBackend) (*MockDeliveryBridge, error) {
	contract, err := bindMockDeliveryBridge(address, backend, backend, backend)
	if err != nil {
		return nil, err
	}
	return &MockDeliveryBridge{MockDeliveryBridgeCaller: MockDeliveryBridgeCaller{contract: contract}, MockDeliveryBridgeTransactor: MockDeliveryBridgeTransactor{contract: contract}, MockDeliveryBridgeFilterer: MockDeliveryBridgeFilterer{contract: contract}}, nil
}

// NewMockDeliveryBridgeCaller creates a new read-only instance of MockDeliveryBridge, bound to a specific deployed contract.
func NewMockDeliveryBridgeCaller(address common.Address, caller bind.ContractCaller) (*MockDeliveryBridgeCaller, error) {
	contract, err := bindMockDeliveryBridge(address, caller, nil, nil)
	if err != nil {
		return nil, err
	}
	return &MockDeliveryBridgeCaller{contract: contract}, nil
}

// NewMockDeliveryBridgeTransactor creates a new write-only instance of MockDeliveryBridge, bound to a specific deployed contract.
func NewMockDeliveryBridgeTransactor(address common.Address, transactor bind.ContractTransactor) (*MockDeliveryBridgeTransactor, error) {
	contract, err := bindMockDeliveryBridge(address, nil, transactor, nil)
	if err != nil {
		return nil, err
	}
	return &MockDeliveryBridgeTransactor{contract: contract}, nil
}

// NewMockDeliveryBridgeFilterer creates a new log filterer instance of MockDeliveryBridge, bound to a specific deployed contract.
func NewMockDeliveryBridgeFilterer(address common.Address, filterer bind.ContractFilterer) (*MockDeliveryBridgeFilterer, error) {
	contract, err := bindMockDeliveryBridge(address, nil, nil, filterer)
	if err != nil {
		return nil, err
	}
	return &MockDeliveryBridgeFilterer{contract: contract}, nil
}

// bindMockDeliveryBridge binds a generic wrapper to an already deployed contract.
func bindMockDeliveryBridge(address common.Address, caller bind.ContractCaller, transactor bind.ContractTransactor, filterer bind.ContractFilterer) (*bind.BoundContract, error) {
	parsed, err := MockDeliveryBridgeMetaData.GetAbi()
	if err != nil {
		return nil, err
	}
	return bind.NewBoundContract(address, *parsed, caller, transactor, filterer), nil
}

// Call invokes the (constant) contract method with params as input values and
// sets the output to result. The result type might be a single field for simple
// returns, a slice of interfaces for anonymous returns and a struct for named
// returns.
func (_MockDeliveryBridge *MockDeliveryBridgeRaw) Call(opts *bind.CallOpts, result *[]interface{}, method string, params ...interface{}) error {
	return _MockDeliveryBridge.Contract.MockDeliveryBridgeCaller.contract.Call(opts, result, method, params...)
}

// Transfer initiates a plain transaction to move funds to the contract, calling
// its default method if one is available.
func (_MockDeliveryBridge *MockDeliveryBridgeRaw) Transfer(opts *bind.TransactOpts) (*types.Transaction, error) {
	return _MockDeliveryBridge.Contract.MockDeliveryBridgeTransactor.contract.Transfer(opts)
}

// Transact invokes the (paid) contract method with params as input values.
func (_MockDeliveryBridge *MockDeliveryBridgeRaw) Transact(opts *bind.TransactOpts, method string, params ...interface{}) (*types.Transaction, error) {
	return _MockDeliveryBridge.Contract.MockDeliveryBridgeTransactor.contract.Transact(opts, method, params...)
}

// Call invokes the (constant) contract method with params as input values and
// sets the output to result. The result type might be a single field for simple
// returns, a slice of interfaces for anonymous returns and a struct for named
// returns.
func (_MockDeliveryBridge *MockDeliveryBridgeCallerRaw) Call(opts *bind.CallOpts, result *[]interface{}, method string, params ...interface{}) error {
	return _MockDeliveryBridge.Contract.contract.Call(opts, result, method, params...)
}

// Transfer initiates a plain transaction to move funds to the contract, calling
// its default method if one is available.
func (_MockDeliveryBridge *MockDeliveryBridgeTransactorRaw) Transfer(opts *bind.TransactOpts) (*types.Transaction, error) {
	return _MockDeliveryBridge.Contract.contract.Transfer(opts)
}

// Transact invokes the (paid) contract method with params as input values.
func (_MockDeliveryBridge *MockDeliveryBridgeTransactorRaw) Transact(opts *bind.TransactOpts, method string, params ...interface{}) (*types.Transaction, error) {
	return _MockDeliveryBridge.Contract.contract.Transact(opts, method, params...)
}

// DeliveryAccount is a free data retrieval call binding the contract method 0x311a3858.
//
// Solidity: function deliveryAccount() view returns(bytes20)
func (_MockDeliveryBridge *MockDeliveryBridgeCaller) DeliveryAccount(opts *bind.CallOpts) ([20]byte, error) {
	var out []interface{}
	err := _MockDeliveryBridge.contract.Call(opts, &out, "deliveryAccount")

	if err != nil {
		return *new([20]byte), err
	}

	out0 := *abi.ConvertType(out[0], new([20]byte)).(*[20]byte)

	return out0, err

}

// DeliveryAccount is a free data retrieval call binding the contract method 0x311a3858.
//
// Solidity: function deliveryAccount() view returns(bytes20)
func (_MockDeliveryBridge *MockDeliveryBridgeSession) DeliveryAccount() ([20]byte, error) {
	return _MockDeliveryBridge.Contract.DeliveryAccount(&_MockDeliveryBridge.CallOpts)
}

// DeliveryAccount is a free data retrieval call binding the contract method 0x311a3858.
//
// Solidity: function deliveryAccount() view returns(bytes20)
func (_MockDeliveryBridge *MockDeliveryBridgeCallerSession) DeliveryAccount() ([20]byte, error) {
	return _MockDeliveryBridge.Contract.DeliveryAccount(&_MockDeliveryBridge.CallOpts)
}

// IsSettled is a free data retrieval call binding the contract method 0xc4590f8d.
//
// Solidity: function isSettled(address sale, uint256 id, bytes32 txHash, bytes20 recipient, uint64 amount, uint64 earliestDelivery, uint64 settleDeadline) view returns(bool)
func (_MockDeliveryBridge *MockDeliveryBridgeCaller) IsSettled(opts *bind.CallOpts, sale common.Address, id *big.Int, txHash [32]byte, recipient [20]byte, amount uint64, earliestDelivery uint64, settleDeadline uint64) (bool, error) {
	var out []interface{}
	err := _MockDeliveryBridge.contract.Call(opts, &out, "isSettled", sale, id, txHash, recipient, amount, earliestDelivery, settleDeadline)

	if err != nil {
		return *new(bool), err
	}

	out0 := *abi.ConvertType(out[0], new(bool)).(*bool)

	return out0, err

}

// IsSettled is a free data retrieval call binding the contract method 0xc4590f8d.
//
// Solidity: function isSettled(address sale, uint256 id, bytes32 txHash, bytes20 recipient, uint64 amount, uint64 earliestDelivery, uint64 settleDeadline) view returns(bool)
func (_MockDeliveryBridge *MockDeliveryBridgeSession) IsSettled(sale common.Address, id *big.Int, txHash [32]byte, recipient [20]byte, amount uint64, earliestDelivery uint64, settleDeadline uint64) (bool, error) {
	return _MockDeliveryBridge.Contract.IsSettled(&_MockDeliveryBridge.CallOpts, sale, id, txHash, recipient, amount, earliestDelivery, settleDeadline)
}

// IsSettled is a free data retrieval call binding the contract method 0xc4590f8d.
//
// Solidity: function isSettled(address sale, uint256 id, bytes32 txHash, bytes20 recipient, uint64 amount, uint64 earliestDelivery, uint64 settleDeadline) view returns(bool)
func (_MockDeliveryBridge *MockDeliveryBridgeCallerSession) IsSettled(sale common.Address, id *big.Int, txHash [32]byte, recipient [20]byte, amount uint64, earliestDelivery uint64, settleDeadline uint64) (bool, error) {
	return _MockDeliveryBridge.Contract.IsSettled(&_MockDeliveryBridge.CallOpts, sale, id, txHash, recipient, amount, earliestDelivery, settleDeadline)
}

// QwidChainTag is a free data retrieval call binding the contract method 0xe07782f5.
//
// Solidity: function qwidChainTag() view returns(bytes32)
func (_MockDeliveryBridge *MockDeliveryBridgeCaller) QwidChainTag(opts *bind.CallOpts) ([32]byte, error) {
	var out []interface{}
	err := _MockDeliveryBridge.contract.Call(opts, &out, "qwidChainTag")

	if err != nil {
		return *new([32]byte), err
	}

	out0 := *abi.ConvertType(out[0], new([32]byte)).(*[32]byte)

	return out0, err

}

// QwidChainTag is a free data retrieval call binding the contract method 0xe07782f5.
//
// Solidity: function qwidChainTag() view returns(bytes32)
func (_MockDeliveryBridge *MockDeliveryBridgeSession) QwidChainTag() ([32]byte, error) {
	return _MockDeliveryBridge.Contract.QwidChainTag(&_MockDeliveryBridge.CallOpts)
}

// QwidChainTag is a free data retrieval call binding the contract method 0xe07782f5.
//
// Solidity: function qwidChainTag() view returns(bytes32)
func (_MockDeliveryBridge *MockDeliveryBridgeCallerSession) QwidChainTag() ([32]byte, error) {
	return _MockDeliveryBridge.Contract.QwidChainTag(&_MockDeliveryBridge.CallOpts)
}

// SaleContract is a free data retrieval call binding the contract method 0xdaf6ca30.
//
// Solidity: function saleContract() view returns(address)
func (_MockDeliveryBridge *MockDeliveryBridgeCaller) SaleContract(opts *bind.CallOpts) (common.Address, error) {
	var out []interface{}
	err := _MockDeliveryBridge.contract.Call(opts, &out, "saleContract")

	if err != nil {
		return *new(common.Address), err
	}

	out0 := *abi.ConvertType(out[0], new(common.Address)).(*common.Address)

	return out0, err

}

// SaleContract is a free data retrieval call binding the contract method 0xdaf6ca30.
//
// Solidity: function saleContract() view returns(address)
func (_MockDeliveryBridge *MockDeliveryBridgeSession) SaleContract() (common.Address, error) {
	return _MockDeliveryBridge.Contract.SaleContract(&_MockDeliveryBridge.CallOpts)
}

// SaleContract is a free data retrieval call binding the contract method 0xdaf6ca30.
//
// Solidity: function saleContract() view returns(address)
func (_MockDeliveryBridge *MockDeliveryBridgeCallerSession) SaleContract() (common.Address, error) {
	return _MockDeliveryBridge.Contract.SaleContract(&_MockDeliveryBridge.CallOpts)
}

// Configure is a paid mutator transaction binding the contract method 0x213fdf25.
//
// Solidity: function configure(address sale, bytes32 tag, bytes20 account) returns()
func (_MockDeliveryBridge *MockDeliveryBridgeTransactor) Configure(opts *bind.TransactOpts, sale common.Address, tag [32]byte, account [20]byte) (*types.Transaction, error) {
	return _MockDeliveryBridge.contract.Transact(opts, "configure", sale, tag, account)
}

// Configure is a paid mutator transaction binding the contract method 0x213fdf25.
//
// Solidity: function configure(address sale, bytes32 tag, bytes20 account) returns()
func (_MockDeliveryBridge *MockDeliveryBridgeSession) Configure(sale common.Address, tag [32]byte, account [20]byte) (*types.Transaction, error) {
	return _MockDeliveryBridge.Contract.Configure(&_MockDeliveryBridge.TransactOpts, sale, tag, account)
}

// Configure is a paid mutator transaction binding the contract method 0x213fdf25.
//
// Solidity: function configure(address sale, bytes32 tag, bytes20 account) returns()
func (_MockDeliveryBridge *MockDeliveryBridgeTransactorSession) Configure(sale common.Address, tag [32]byte, account [20]byte) (*types.Transaction, error) {
	return _MockDeliveryBridge.Contract.Configure(&_MockDeliveryBridge.TransactOpts, sale, tag, account)
}

// Record is a paid mutator transaction binding the contract method 0xddf7ee14.
//
// Solidity: function record(address sale, uint256 id, bytes32 txHash, bytes20 recipient, uint64 amount, uint64 earliestDelivery, uint64 settleDeadline) returns()
func (_MockDeliveryBridge *MockDeliveryBridgeTransactor) Record(opts *bind.TransactOpts, sale common.Address, id *big.Int, txHash [32]byte, recipient [20]byte, amount uint64, earliestDelivery uint64, settleDeadline uint64) (*types.Transaction, error) {
	return _MockDeliveryBridge.contract.Transact(opts, "record", sale, id, txHash, recipient, amount, earliestDelivery, settleDeadline)
}

// Record is a paid mutator transaction binding the contract method 0xddf7ee14.
//
// Solidity: function record(address sale, uint256 id, bytes32 txHash, bytes20 recipient, uint64 amount, uint64 earliestDelivery, uint64 settleDeadline) returns()
func (_MockDeliveryBridge *MockDeliveryBridgeSession) Record(sale common.Address, id *big.Int, txHash [32]byte, recipient [20]byte, amount uint64, earliestDelivery uint64, settleDeadline uint64) (*types.Transaction, error) {
	return _MockDeliveryBridge.Contract.Record(&_MockDeliveryBridge.TransactOpts, sale, id, txHash, recipient, amount, earliestDelivery, settleDeadline)
}

// Record is a paid mutator transaction binding the contract method 0xddf7ee14.
//
// Solidity: function record(address sale, uint256 id, bytes32 txHash, bytes20 recipient, uint64 amount, uint64 earliestDelivery, uint64 settleDeadline) returns()
func (_MockDeliveryBridge *MockDeliveryBridgeTransactorSession) Record(sale common.Address, id *big.Int, txHash [32]byte, recipient [20]byte, amount uint64, earliestDelivery uint64, settleDeadline uint64) (*types.Transaction, error) {
	return _MockDeliveryBridge.Contract.Record(&_MockDeliveryBridge.TransactOpts, sale, id, txHash, recipient, amount, earliestDelivery, settleDeadline)
}
