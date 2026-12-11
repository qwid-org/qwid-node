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

// MockFeedMetaData contains all meta data concerning the MockFeed contract.
var MockFeedMetaData = &bind.MetaData{
	ABI: "[{\"type\":\"constructor\",\"inputs\":[{\"name\":\"answer_\",\"type\":\"int256\",\"internalType\":\"int256\"}],\"stateMutability\":\"nonpayable\"},{\"type\":\"function\",\"name\":\"answer\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"int256\",\"internalType\":\"int256\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"decimals\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"uint8\",\"internalType\":\"uint8\"}],\"stateMutability\":\"pure\"},{\"type\":\"function\",\"name\":\"latestRoundData\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"uint80\",\"internalType\":\"uint80\"},{\"name\":\"\",\"type\":\"int256\",\"internalType\":\"int256\"},{\"name\":\"\",\"type\":\"uint256\",\"internalType\":\"uint256\"},{\"name\":\"\",\"type\":\"uint256\",\"internalType\":\"uint256\"},{\"name\":\"\",\"type\":\"uint80\",\"internalType\":\"uint80\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"set\",\"inputs\":[{\"name\":\"answer_\",\"type\":\"int256\",\"internalType\":\"int256\"},{\"name\":\"updatedAt_\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"outputs\":[],\"stateMutability\":\"nonpayable\"},{\"type\":\"function\",\"name\":\"updatedAt\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"stateMutability\":\"view\"}]",
	Bin: "0x608060405234801561000f575f80fd5b5060405161017638038061017683398101604081905261002e91610039565b5f5542600155610050565b5f60208284031215610049575f80fd5b5051919050565b6101198061005d5f395ff3fe6080604052348015600e575f80fd5b5060043610604e575f3560e01c8063313ce5671460525780637519ab5014606657806385bb7d6914607b578063a22c5540146082578063feaf968c146099575b5f80fd5b604051600881526020015b60405180910390f35b606e60015481565b604051908152602001605d565b606e5f5481565b6097608d36600460c4565b5f91909155600155565b005b5f546001805460408051838152602081019490945283018190526060830152608082015260a001605d565b5f806040838503121560d4575f80fd5b5050803592602090910135915056fea264697066735822122098043ba812996aa1a8fc67fba33c3f2a849cdbd7ae87f64f2c4874b005cac4ce64736f6c63430008180033",
}

// MockFeedABI is the input ABI used to generate the binding from.
// Deprecated: Use MockFeedMetaData.ABI instead.
var MockFeedABI = MockFeedMetaData.ABI

// MockFeedBin is the compiled bytecode used for deploying new contracts.
// Deprecated: Use MockFeedMetaData.Bin instead.
var MockFeedBin = MockFeedMetaData.Bin

// DeployMockFeed deploys a new Ethereum contract, binding an instance of MockFeed to it.
func DeployMockFeed(auth *bind.TransactOpts, backend bind.ContractBackend, answer_ *big.Int) (common.Address, *types.Transaction, *MockFeed, error) {
	parsed, err := MockFeedMetaData.GetAbi()
	if err != nil {
		return common.Address{}, nil, nil, err
	}
	if parsed == nil {
		return common.Address{}, nil, nil, errors.New("GetABI returned nil")
	}

	address, tx, contract, err := bind.DeployContract(auth, *parsed, common.FromHex(MockFeedBin), backend, answer_)
	if err != nil {
		return common.Address{}, nil, nil, err
	}
	return address, tx, &MockFeed{MockFeedCaller: MockFeedCaller{contract: contract}, MockFeedTransactor: MockFeedTransactor{contract: contract}, MockFeedFilterer: MockFeedFilterer{contract: contract}}, nil
}

// MockFeed is an auto generated Go binding around an Ethereum contract.
type MockFeed struct {
	MockFeedCaller     // Read-only binding to the contract
	MockFeedTransactor // Write-only binding to the contract
	MockFeedFilterer   // Log filterer for contract events
}

// MockFeedCaller is an auto generated read-only Go binding around an Ethereum contract.
type MockFeedCaller struct {
	contract *bind.BoundContract // Generic contract wrapper for the low level calls
}

// MockFeedTransactor is an auto generated write-only Go binding around an Ethereum contract.
type MockFeedTransactor struct {
	contract *bind.BoundContract // Generic contract wrapper for the low level calls
}

// MockFeedFilterer is an auto generated log filtering Go binding around an Ethereum contract events.
type MockFeedFilterer struct {
	contract *bind.BoundContract // Generic contract wrapper for the low level calls
}

// MockFeedSession is an auto generated Go binding around an Ethereum contract,
// with pre-set call and transact options.
type MockFeedSession struct {
	Contract     *MockFeed         // Generic contract binding to set the session for
	CallOpts     bind.CallOpts     // Call options to use throughout this session
	TransactOpts bind.TransactOpts // Transaction auth options to use throughout this session
}

// MockFeedCallerSession is an auto generated read-only Go binding around an Ethereum contract,
// with pre-set call options.
type MockFeedCallerSession struct {
	Contract *MockFeedCaller // Generic contract caller binding to set the session for
	CallOpts bind.CallOpts   // Call options to use throughout this session
}

// MockFeedTransactorSession is an auto generated write-only Go binding around an Ethereum contract,
// with pre-set transact options.
type MockFeedTransactorSession struct {
	Contract     *MockFeedTransactor // Generic contract transactor binding to set the session for
	TransactOpts bind.TransactOpts   // Transaction auth options to use throughout this session
}

// MockFeedRaw is an auto generated low-level Go binding around an Ethereum contract.
type MockFeedRaw struct {
	Contract *MockFeed // Generic contract binding to access the raw methods on
}

// MockFeedCallerRaw is an auto generated low-level read-only Go binding around an Ethereum contract.
type MockFeedCallerRaw struct {
	Contract *MockFeedCaller // Generic read-only contract binding to access the raw methods on
}

// MockFeedTransactorRaw is an auto generated low-level write-only Go binding around an Ethereum contract.
type MockFeedTransactorRaw struct {
	Contract *MockFeedTransactor // Generic write-only contract binding to access the raw methods on
}

// NewMockFeed creates a new instance of MockFeed, bound to a specific deployed contract.
func NewMockFeed(address common.Address, backend bind.ContractBackend) (*MockFeed, error) {
	contract, err := bindMockFeed(address, backend, backend, backend)
	if err != nil {
		return nil, err
	}
	return &MockFeed{MockFeedCaller: MockFeedCaller{contract: contract}, MockFeedTransactor: MockFeedTransactor{contract: contract}, MockFeedFilterer: MockFeedFilterer{contract: contract}}, nil
}

// NewMockFeedCaller creates a new read-only instance of MockFeed, bound to a specific deployed contract.
func NewMockFeedCaller(address common.Address, caller bind.ContractCaller) (*MockFeedCaller, error) {
	contract, err := bindMockFeed(address, caller, nil, nil)
	if err != nil {
		return nil, err
	}
	return &MockFeedCaller{contract: contract}, nil
}

// NewMockFeedTransactor creates a new write-only instance of MockFeed, bound to a specific deployed contract.
func NewMockFeedTransactor(address common.Address, transactor bind.ContractTransactor) (*MockFeedTransactor, error) {
	contract, err := bindMockFeed(address, nil, transactor, nil)
	if err != nil {
		return nil, err
	}
	return &MockFeedTransactor{contract: contract}, nil
}

// NewMockFeedFilterer creates a new log filterer instance of MockFeed, bound to a specific deployed contract.
func NewMockFeedFilterer(address common.Address, filterer bind.ContractFilterer) (*MockFeedFilterer, error) {
	contract, err := bindMockFeed(address, nil, nil, filterer)
	if err != nil {
		return nil, err
	}
	return &MockFeedFilterer{contract: contract}, nil
}

// bindMockFeed binds a generic wrapper to an already deployed contract.
func bindMockFeed(address common.Address, caller bind.ContractCaller, transactor bind.ContractTransactor, filterer bind.ContractFilterer) (*bind.BoundContract, error) {
	parsed, err := MockFeedMetaData.GetAbi()
	if err != nil {
		return nil, err
	}
	return bind.NewBoundContract(address, *parsed, caller, transactor, filterer), nil
}

// Call invokes the (constant) contract method with params as input values and
// sets the output to result. The result type might be a single field for simple
// returns, a slice of interfaces for anonymous returns and a struct for named
// returns.
func (_MockFeed *MockFeedRaw) Call(opts *bind.CallOpts, result *[]interface{}, method string, params ...interface{}) error {
	return _MockFeed.Contract.MockFeedCaller.contract.Call(opts, result, method, params...)
}

// Transfer initiates a plain transaction to move funds to the contract, calling
// its default method if one is available.
func (_MockFeed *MockFeedRaw) Transfer(opts *bind.TransactOpts) (*types.Transaction, error) {
	return _MockFeed.Contract.MockFeedTransactor.contract.Transfer(opts)
}

// Transact invokes the (paid) contract method with params as input values.
func (_MockFeed *MockFeedRaw) Transact(opts *bind.TransactOpts, method string, params ...interface{}) (*types.Transaction, error) {
	return _MockFeed.Contract.MockFeedTransactor.contract.Transact(opts, method, params...)
}

// Call invokes the (constant) contract method with params as input values and
// sets the output to result. The result type might be a single field for simple
// returns, a slice of interfaces for anonymous returns and a struct for named
// returns.
func (_MockFeed *MockFeedCallerRaw) Call(opts *bind.CallOpts, result *[]interface{}, method string, params ...interface{}) error {
	return _MockFeed.Contract.contract.Call(opts, result, method, params...)
}

// Transfer initiates a plain transaction to move funds to the contract, calling
// its default method if one is available.
func (_MockFeed *MockFeedTransactorRaw) Transfer(opts *bind.TransactOpts) (*types.Transaction, error) {
	return _MockFeed.Contract.contract.Transfer(opts)
}

// Transact invokes the (paid) contract method with params as input values.
func (_MockFeed *MockFeedTransactorRaw) Transact(opts *bind.TransactOpts, method string, params ...interface{}) (*types.Transaction, error) {
	return _MockFeed.Contract.contract.Transact(opts, method, params...)
}

// Answer is a free data retrieval call binding the contract method 0x85bb7d69.
//
// Solidity: function answer() view returns(int256)
func (_MockFeed *MockFeedCaller) Answer(opts *bind.CallOpts) (*big.Int, error) {
	var out []interface{}
	err := _MockFeed.contract.Call(opts, &out, "answer")

	if err != nil {
		return *new(*big.Int), err
	}

	out0 := *abi.ConvertType(out[0], new(*big.Int)).(**big.Int)

	return out0, err

}

// Answer is a free data retrieval call binding the contract method 0x85bb7d69.
//
// Solidity: function answer() view returns(int256)
func (_MockFeed *MockFeedSession) Answer() (*big.Int, error) {
	return _MockFeed.Contract.Answer(&_MockFeed.CallOpts)
}

// Answer is a free data retrieval call binding the contract method 0x85bb7d69.
//
// Solidity: function answer() view returns(int256)
func (_MockFeed *MockFeedCallerSession) Answer() (*big.Int, error) {
	return _MockFeed.Contract.Answer(&_MockFeed.CallOpts)
}

// Decimals is a free data retrieval call binding the contract method 0x313ce567.
//
// Solidity: function decimals() pure returns(uint8)
func (_MockFeed *MockFeedCaller) Decimals(opts *bind.CallOpts) (uint8, error) {
	var out []interface{}
	err := _MockFeed.contract.Call(opts, &out, "decimals")

	if err != nil {
		return *new(uint8), err
	}

	out0 := *abi.ConvertType(out[0], new(uint8)).(*uint8)

	return out0, err

}

// Decimals is a free data retrieval call binding the contract method 0x313ce567.
//
// Solidity: function decimals() pure returns(uint8)
func (_MockFeed *MockFeedSession) Decimals() (uint8, error) {
	return _MockFeed.Contract.Decimals(&_MockFeed.CallOpts)
}

// Decimals is a free data retrieval call binding the contract method 0x313ce567.
//
// Solidity: function decimals() pure returns(uint8)
func (_MockFeed *MockFeedCallerSession) Decimals() (uint8, error) {
	return _MockFeed.Contract.Decimals(&_MockFeed.CallOpts)
}

// LatestRoundData is a free data retrieval call binding the contract method 0xfeaf968c.
//
// Solidity: function latestRoundData() view returns(uint80, int256, uint256, uint256, uint80)
func (_MockFeed *MockFeedCaller) LatestRoundData(opts *bind.CallOpts) (*big.Int, *big.Int, *big.Int, *big.Int, *big.Int, error) {
	var out []interface{}
	err := _MockFeed.contract.Call(opts, &out, "latestRoundData")

	if err != nil {
		return *new(*big.Int), *new(*big.Int), *new(*big.Int), *new(*big.Int), *new(*big.Int), err
	}

	out0 := *abi.ConvertType(out[0], new(*big.Int)).(**big.Int)
	out1 := *abi.ConvertType(out[1], new(*big.Int)).(**big.Int)
	out2 := *abi.ConvertType(out[2], new(*big.Int)).(**big.Int)
	out3 := *abi.ConvertType(out[3], new(*big.Int)).(**big.Int)
	out4 := *abi.ConvertType(out[4], new(*big.Int)).(**big.Int)

	return out0, out1, out2, out3, out4, err

}

// LatestRoundData is a free data retrieval call binding the contract method 0xfeaf968c.
//
// Solidity: function latestRoundData() view returns(uint80, int256, uint256, uint256, uint80)
func (_MockFeed *MockFeedSession) LatestRoundData() (*big.Int, *big.Int, *big.Int, *big.Int, *big.Int, error) {
	return _MockFeed.Contract.LatestRoundData(&_MockFeed.CallOpts)
}

// LatestRoundData is a free data retrieval call binding the contract method 0xfeaf968c.
//
// Solidity: function latestRoundData() view returns(uint80, int256, uint256, uint256, uint80)
func (_MockFeed *MockFeedCallerSession) LatestRoundData() (*big.Int, *big.Int, *big.Int, *big.Int, *big.Int, error) {
	return _MockFeed.Contract.LatestRoundData(&_MockFeed.CallOpts)
}

// UpdatedAt is a free data retrieval call binding the contract method 0x7519ab50.
//
// Solidity: function updatedAt() view returns(uint256)
func (_MockFeed *MockFeedCaller) UpdatedAt(opts *bind.CallOpts) (*big.Int, error) {
	var out []interface{}
	err := _MockFeed.contract.Call(opts, &out, "updatedAt")

	if err != nil {
		return *new(*big.Int), err
	}

	out0 := *abi.ConvertType(out[0], new(*big.Int)).(**big.Int)

	return out0, err

}

// UpdatedAt is a free data retrieval call binding the contract method 0x7519ab50.
//
// Solidity: function updatedAt() view returns(uint256)
func (_MockFeed *MockFeedSession) UpdatedAt() (*big.Int, error) {
	return _MockFeed.Contract.UpdatedAt(&_MockFeed.CallOpts)
}

// UpdatedAt is a free data retrieval call binding the contract method 0x7519ab50.
//
// Solidity: function updatedAt() view returns(uint256)
func (_MockFeed *MockFeedCallerSession) UpdatedAt() (*big.Int, error) {
	return _MockFeed.Contract.UpdatedAt(&_MockFeed.CallOpts)
}

// Set is a paid mutator transaction binding the contract method 0xa22c5540.
//
// Solidity: function set(int256 answer_, uint256 updatedAt_) returns()
func (_MockFeed *MockFeedTransactor) Set(opts *bind.TransactOpts, answer_ *big.Int, updatedAt_ *big.Int) (*types.Transaction, error) {
	return _MockFeed.contract.Transact(opts, "set", answer_, updatedAt_)
}

// Set is a paid mutator transaction binding the contract method 0xa22c5540.
//
// Solidity: function set(int256 answer_, uint256 updatedAt_) returns()
func (_MockFeed *MockFeedSession) Set(answer_ *big.Int, updatedAt_ *big.Int) (*types.Transaction, error) {
	return _MockFeed.Contract.Set(&_MockFeed.TransactOpts, answer_, updatedAt_)
}

// Set is a paid mutator transaction binding the contract method 0xa22c5540.
//
// Solidity: function set(int256 answer_, uint256 updatedAt_) returns()
func (_MockFeed *MockFeedTransactorSession) Set(answer_ *big.Int, updatedAt_ *big.Int) (*types.Transaction, error) {
	return _MockFeed.Contract.Set(&_MockFeed.TransactOpts, answer_, updatedAt_)
}
