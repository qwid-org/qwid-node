// Code generated - DO NOT EDIT.
// This file is a generated binding and any manual changes will be lost.

package eth

import (
	"errors"
	"math/big"
	"strings"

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
)

// QwidSalePurchase is an auto generated low-level Go binding around an user-defined struct.
type QwidSalePurchase struct {
	Buyer      common.Address
	Qwid       [20]byte
	Asset      uint8
	AmountPaid *big.Int
	QwdAmount  uint64
	CreatedAt  uint64
	Status     uint8
}

// QwidSaleMetaData contains all meta data concerning the QwidSale contract.
var QwidSaleMetaData = &bind.MetaData{
	ABI: "[{\"type\":\"constructor\",\"inputs\":[{\"name\":\"owner_\",\"type\":\"address\",\"internalType\":\"address\"},{\"name\":\"confirmer_\",\"type\":\"address\",\"internalType\":\"address\"},{\"name\":\"treasury_\",\"type\":\"address\",\"internalType\":\"address\"},{\"name\":\"usdc_\",\"type\":\"address\",\"internalType\":\"contractIERC20\"},{\"name\":\"ethUsdFeed_\",\"type\":\"address\",\"internalType\":\"contractAggregatorV3Interface\"},{\"name\":\"usdcUsdFeed_\",\"type\":\"address\",\"internalType\":\"contractAggregatorV3Interface\"},{\"name\":\"priceUsd_\",\"type\":\"uint256\",\"internalType\":\"uint256\"},{\"name\":\"start_\",\"type\":\"uint64\",\"internalType\":\"uint64\"},{\"name\":\"end_\",\"type\":\"uint64\",\"internalType\":\"uint64\"},{\"name\":\"bridge_\",\"type\":\"address\",\"internalType\":\"contractIQwidDeliveryBridge\"}],\"stateMutability\":\"nonpayable\"},{\"type\":\"function\",\"name\":\"REFUND_TIMEOUT\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"VOUCHER_TYPEHASH\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"bytes32\",\"internalType\":\"bytes32\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"WITHDRAWAL_PERIOD\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"accept\",\"inputs\":[{\"name\":\"id\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"outputs\":[],\"stateMutability\":\"nonpayable\"},{\"type\":\"function\",\"name\":\"acceptOwnership\",\"inputs\":[],\"outputs\":[],\"stateMutability\":\"nonpayable\"},{\"type\":\"function\",\"name\":\"boughtUsd\",\"inputs\":[{\"name\":\"\",\"type\":\"address\",\"internalType\":\"address\"}],\"outputs\":[{\"name\":\"\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"buyWithETH\",\"inputs\":[{\"name\":\"qwid\",\"type\":\"bytes20\",\"internalType\":\"bytes20\"},{\"name\":\"minQwd\",\"type\":\"uint64\",\"internalType\":\"uint64\"},{\"name\":\"voucher\",\"type\":\"bytes\",\"internalType\":\"bytes\"}],\"outputs\":[{\"name\":\"id\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"stateMutability\":\"payable\"},{\"type\":\"function\",\"name\":\"buyWithUSDC\",\"inputs\":[{\"name\":\"qwid\",\"type\":\"bytes20\",\"internalType\":\"bytes20\"},{\"name\":\"usdcAmount\",\"type\":\"uint256\",\"internalType\":\"uint256\"},{\"name\":\"minQwd\",\"type\":\"uint64\",\"internalType\":\"uint64\"},{\"name\":\"voucher\",\"type\":\"bytes\",\"internalType\":\"bytes\"}],\"outputs\":[{\"name\":\"id\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"stateMutability\":\"nonpayable\"},{\"type\":\"function\",\"name\":\"campaignEnd\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"uint64\",\"internalType\":\"uint64\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"campaignStart\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"uint64\",\"internalType\":\"uint64\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"cancelPurchase\",\"inputs\":[{\"name\":\"id\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"outputs\":[],\"stateMutability\":\"nonpayable\"},{\"type\":\"function\",\"name\":\"cancelPurchaseTo\",\"inputs\":[{\"name\":\"id\",\"type\":\"uint256\",\"internalType\":\"uint256\"},{\"name\":\"recipient\",\"type\":\"address\",\"internalType\":\"addresspayable\"}],\"outputs\":[],\"stateMutability\":\"nonpayable\"},{\"type\":\"function\",\"name\":\"confirm\",\"inputs\":[{\"name\":\"id\",\"type\":\"uint256\",\"internalType\":\"uint256\"},{\"name\":\"qwidTxHash\",\"type\":\"bytes32\",\"internalType\":\"bytes32\"}],\"outputs\":[],\"stateMutability\":\"nonpayable\"},{\"type\":\"function\",\"name\":\"confirmer\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"address\",\"internalType\":\"address\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"deliveryBridge\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"address\",\"internalType\":\"contractIQwidDeliveryBridge\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"eip712Domain\",\"inputs\":[],\"outputs\":[{\"name\":\"fields\",\"type\":\"bytes1\",\"internalType\":\"bytes1\"},{\"name\":\"name\",\"type\":\"string\",\"internalType\":\"string\"},{\"name\":\"version\",\"type\":\"string\",\"internalType\":\"string\"},{\"name\":\"chainId\",\"type\":\"uint256\",\"internalType\":\"uint256\"},{\"name\":\"verifyingContract\",\"type\":\"address\",\"internalType\":\"address\"},{\"name\":\"salt\",\"type\":\"bytes32\",\"internalType\":\"bytes32\"},{\"name\":\"extensions\",\"type\":\"uint256[]\",\"internalType\":\"uint256[]\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"ethUsdFeed\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"address\",\"internalType\":\"contractAggregatorV3Interface\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"externalSaleRefunded\",\"inputs\":[{\"name\":\"\",\"type\":\"bytes32\",\"internalType\":\"bytes32\"}],\"outputs\":[{\"name\":\"\",\"type\":\"bool\",\"internalType\":\"bool\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"externalSaleUsd\",\"inputs\":[{\"name\":\"\",\"type\":\"bytes32\",\"internalType\":\"bytes32\"}],\"outputs\":[{\"name\":\"\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"hardCapUsd\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"maxFeedAge\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"maxUsd\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"minUsd\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"nextId\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"owner\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"address\",\"internalType\":\"address\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"ownerRefund\",\"inputs\":[{\"name\":\"id\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"outputs\":[],\"stateMutability\":\"nonpayable\"},{\"type\":\"function\",\"name\":\"pause\",\"inputs\":[],\"outputs\":[],\"stateMutability\":\"nonpayable\"},{\"type\":\"function\",\"name\":\"paused\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"bool\",\"internalType\":\"bool\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"pendingOwner\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"address\",\"internalType\":\"address\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"perAddressCapUsd\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"priceUsd\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"purchases\",\"inputs\":[{\"name\":\"id\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"outputs\":[{\"name\":\"\",\"type\":\"tuple\",\"internalType\":\"structQwidSale.Purchase\",\"components\":[{\"name\":\"buyer\",\"type\":\"address\",\"internalType\":\"address\"},{\"name\":\"qwid\",\"type\":\"bytes20\",\"internalType\":\"bytes20\"},{\"name\":\"asset\",\"type\":\"uint8\",\"internalType\":\"enumQwidSale.Asset\"},{\"name\":\"amountPaid\",\"type\":\"uint256\",\"internalType\":\"uint256\"},{\"name\":\"qwdAmount\",\"type\":\"uint64\",\"internalType\":\"uint64\"},{\"name\":\"createdAt\",\"type\":\"uint64\",\"internalType\":\"uint64\"},{\"name\":\"status\",\"type\":\"uint8\",\"internalType\":\"enumQwidSale.Status\"}]}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"quoteETH\",\"inputs\":[{\"name\":\"weiAmount\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"outputs\":[{\"name\":\"\",\"type\":\"uint64\",\"internalType\":\"uint64\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"quoteUSDC\",\"inputs\":[{\"name\":\"usdcAmount\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"outputs\":[{\"name\":\"\",\"type\":\"uint64\",\"internalType\":\"uint64\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"recordExternalRefund\",\"inputs\":[{\"name\":\"referenceId\",\"type\":\"bytes32\",\"internalType\":\"bytes32\"}],\"outputs\":[],\"stateMutability\":\"nonpayable\"},{\"type\":\"function\",\"name\":\"recordExternalSale\",\"inputs\":[{\"name\":\"referenceId\",\"type\":\"bytes32\",\"internalType\":\"bytes32\"},{\"name\":\"usd\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"outputs\":[],\"stateMutability\":\"nonpayable\"},{\"type\":\"function\",\"name\":\"refund\",\"inputs\":[{\"name\":\"id\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"outputs\":[],\"stateMutability\":\"nonpayable\"},{\"type\":\"function\",\"name\":\"refundTo\",\"inputs\":[{\"name\":\"id\",\"type\":\"uint256\",\"internalType\":\"uint256\"},{\"name\":\"recipient\",\"type\":\"address\",\"internalType\":\"addresspayable\"}],\"outputs\":[],\"stateMutability\":\"nonpayable\"},{\"type\":\"function\",\"name\":\"reject\",\"inputs\":[{\"name\":\"id\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"outputs\":[],\"stateMutability\":\"nonpayable\"},{\"type\":\"function\",\"name\":\"remainingQwd\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"uint64\",\"internalType\":\"uint64\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"renounceOwnership\",\"inputs\":[],\"outputs\":[],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"reservedQwd\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"uint64\",\"internalType\":\"uint64\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"setConfirmer\",\"inputs\":[{\"name\":\"confirmer_\",\"type\":\"address\",\"internalType\":\"address\"}],\"outputs\":[],\"stateMutability\":\"nonpayable\"},{\"type\":\"function\",\"name\":\"setLimits\",\"inputs\":[{\"name\":\"minUsd_\",\"type\":\"uint256\",\"internalType\":\"uint256\"},{\"name\":\"maxUsd_\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"outputs\":[],\"stateMutability\":\"nonpayable\"},{\"type\":\"function\",\"name\":\"setMaxFeedAge\",\"inputs\":[{\"name\":\"age\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"outputs\":[],\"stateMutability\":\"nonpayable\"},{\"type\":\"function\",\"name\":\"setPerAddressCapUsd\",\"inputs\":[{\"name\":\"cap\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"outputs\":[],\"stateMutability\":\"nonpayable\"},{\"type\":\"function\",\"name\":\"setPrice\",\"inputs\":[{\"name\":\"priceUsd_\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"outputs\":[],\"stateMutability\":\"nonpayable\"},{\"type\":\"function\",\"name\":\"setRemainingQwd\",\"inputs\":[{\"name\":\"remaining\",\"type\":\"uint64\",\"internalType\":\"uint64\"}],\"outputs\":[],\"stateMutability\":\"nonpayable\"},{\"type\":\"function\",\"name\":\"setTreasury\",\"inputs\":[{\"name\":\"treasury_\",\"type\":\"address\",\"internalType\":\"address\"}],\"outputs\":[],\"stateMutability\":\"nonpayable\"},{\"type\":\"function\",\"name\":\"setVoucherSigner\",\"inputs\":[{\"name\":\"signer\",\"type\":\"address\",\"internalType\":\"address\"}],\"outputs\":[],\"stateMutability\":\"nonpayable\"},{\"type\":\"function\",\"name\":\"totalRaisedUsd\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"transferOwnership\",\"inputs\":[{\"name\":\"newOwner\",\"type\":\"address\",\"internalType\":\"address\"}],\"outputs\":[],\"stateMutability\":\"nonpayable\"},{\"type\":\"function\",\"name\":\"treasury\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"address\",\"internalType\":\"address\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"unpause\",\"inputs\":[],\"outputs\":[],\"stateMutability\":\"nonpayable\"},{\"type\":\"function\",\"name\":\"usdc\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"address\",\"internalType\":\"contractIERC20\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"usdcUsdFeed\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"address\",\"internalType\":\"contractAggregatorV3Interface\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"usedQwidTx\",\"inputs\":[{\"name\":\"\",\"type\":\"bytes32\",\"internalType\":\"bytes32\"}],\"outputs\":[{\"name\":\"\",\"type\":\"bool\",\"internalType\":\"bool\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"usedVoucherNonce\",\"inputs\":[{\"name\":\"\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"outputs\":[{\"name\":\"\",\"type\":\"bool\",\"internalType\":\"bool\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"voucherSigner\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"address\",\"internalType\":\"address\"}],\"stateMutability\":\"view\"},{\"type\":\"event\",\"name\":\"Accepted\",\"inputs\":[{\"name\":\"id\",\"type\":\"uint256\",\"indexed\":true,\"internalType\":\"uint256\"}],\"anonymous\":false},{\"type\":\"event\",\"name\":\"Confirmed\",\"inputs\":[{\"name\":\"id\",\"type\":\"uint256\",\"indexed\":true,\"internalType\":\"uint256\"},{\"name\":\"qwidTxHash\",\"type\":\"bytes32\",\"indexed\":false,\"internalType\":\"bytes32\"}],\"anonymous\":false},{\"type\":\"event\",\"name\":\"EIP712DomainChanged\",\"inputs\":[],\"anonymous\":false},{\"type\":\"event\",\"name\":\"ExternalSaleRecorded\",\"inputs\":[{\"name\":\"referenceId\",\"type\":\"bytes32\",\"indexed\":true,\"internalType\":\"bytes32\"},{\"name\":\"usd\",\"type\":\"uint256\",\"indexed\":false,\"internalType\":\"uint256\"}],\"anonymous\":false},{\"type\":\"event\",\"name\":\"ExternalSaleRefunded\",\"inputs\":[{\"name\":\"referenceId\",\"type\":\"bytes32\",\"indexed\":true,\"internalType\":\"bytes32\"},{\"name\":\"usd\",\"type\":\"uint256\",\"indexed\":false,\"internalType\":\"uint256\"}],\"anonymous\":false},{\"type\":\"event\",\"name\":\"OwnershipTransferStarted\",\"inputs\":[{\"name\":\"previousOwner\",\"type\":\"address\",\"indexed\":true,\"internalType\":\"address\"},{\"name\":\"newOwner\",\"type\":\"address\",\"indexed\":true,\"internalType\":\"address\"}],\"anonymous\":false},{\"type\":\"event\",\"name\":\"OwnershipTransferred\",\"inputs\":[{\"name\":\"previousOwner\",\"type\":\"address\",\"indexed\":true,\"internalType\":\"address\"},{\"name\":\"newOwner\",\"type\":\"address\",\"indexed\":true,\"internalType\":\"address\"}],\"anonymous\":false},{\"type\":\"event\",\"name\":\"Paused\",\"inputs\":[{\"name\":\"account\",\"type\":\"address\",\"indexed\":false,\"internalType\":\"address\"}],\"anonymous\":false},{\"type\":\"event\",\"name\":\"Purchased\",\"inputs\":[{\"name\":\"id\",\"type\":\"uint256\",\"indexed\":true,\"internalType\":\"uint256\"},{\"name\":\"buyer\",\"type\":\"address\",\"indexed\":true,\"internalType\":\"address\"},{\"name\":\"qwid\",\"type\":\"bytes20\",\"indexed\":false,\"internalType\":\"bytes20\"},{\"name\":\"asset\",\"type\":\"uint8\",\"indexed\":false,\"internalType\":\"enumQwidSale.Asset\"},{\"name\":\"amountPaid\",\"type\":\"uint256\",\"indexed\":false,\"internalType\":\"uint256\"},{\"name\":\"qwdAmount\",\"type\":\"uint64\",\"indexed\":false,\"internalType\":\"uint64\"}],\"anonymous\":false},{\"type\":\"event\",\"name\":\"Refunded\",\"inputs\":[{\"name\":\"id\",\"type\":\"uint256\",\"indexed\":true,\"internalType\":\"uint256\"},{\"name\":\"by\",\"type\":\"address\",\"indexed\":true,\"internalType\":\"address\"}],\"anonymous\":false},{\"type\":\"event\",\"name\":\"Unpaused\",\"inputs\":[{\"name\":\"account\",\"type\":\"address\",\"indexed\":false,\"internalType\":\"address\"}],\"anonymous\":false},{\"type\":\"error\",\"name\":\"BadFeedAnswer\",\"inputs\":[]},{\"type\":\"error\",\"name\":\"BadFeedDecimals\",\"inputs\":[{\"name\":\"decimals\",\"type\":\"uint8\",\"internalType\":\"uint8\"}]},{\"type\":\"error\",\"name\":\"BadStatus\",\"inputs\":[{\"name\":\"status\",\"type\":\"uint8\",\"internalType\":\"enumQwidSale.Status\"}]},{\"type\":\"error\",\"name\":\"BadVoucher\",\"inputs\":[]},{\"type\":\"error\",\"name\":\"CampaignClosed\",\"inputs\":[]},{\"type\":\"error\",\"name\":\"CapExceeded\",\"inputs\":[{\"name\":\"bought\",\"type\":\"uint256\",\"internalType\":\"uint256\"},{\"name\":\"cap\",\"type\":\"uint256\",\"internalType\":\"uint256\"}]},{\"type\":\"error\",\"name\":\"DeliveryUnproven\",\"inputs\":[]},{\"type\":\"error\",\"name\":\"EnforcedPause\",\"inputs\":[]},{\"type\":\"error\",\"name\":\"ExpectedPause\",\"inputs\":[]},{\"type\":\"error\",\"name\":\"InvalidExternalSale\",\"inputs\":[]},{\"type\":\"error\",\"name\":\"InvalidShortString\",\"inputs\":[]},{\"type\":\"error\",\"name\":\"NotBuyer\",\"inputs\":[]},{\"type\":\"error\",\"name\":\"NotConfirmer\",\"inputs\":[]},{\"type\":\"error\",\"name\":\"OutsideLimits\",\"inputs\":[{\"name\":\"usd\",\"type\":\"uint256\",\"internalType\":\"uint256\"}]},{\"type\":\"error\",\"name\":\"OwnableInvalidOwner\",\"inputs\":[{\"name\":\"owner\",\"type\":\"address\",\"internalType\":\"address\"}]},{\"type\":\"error\",\"name\":\"OwnableUnauthorizedAccount\",\"inputs\":[{\"name\":\"account\",\"type\":\"address\",\"internalType\":\"address\"}]},{\"type\":\"error\",\"name\":\"QwidTxReused\",\"inputs\":[{\"name\":\"qwidTxHash\",\"type\":\"bytes32\",\"internalType\":\"bytes32\"}]},{\"type\":\"error\",\"name\":\"ReentrancyGuardReentrantCall\",\"inputs\":[]},{\"type\":\"error\",\"name\":\"RemainingTooLarge\",\"inputs\":[{\"name\":\"remaining\",\"type\":\"uint64\",\"internalType\":\"uint64\"}]},{\"type\":\"error\",\"name\":\"RenounceDisabled\",\"inputs\":[]},{\"type\":\"error\",\"name\":\"SafeERC20FailedOperation\",\"inputs\":[{\"name\":\"token\",\"type\":\"address\",\"internalType\":\"address\"}]},{\"type\":\"error\",\"name\":\"Slippage\",\"inputs\":[{\"name\":\"qwd\",\"type\":\"uint64\",\"internalType\":\"uint64\"},{\"name\":\"minQwd\",\"type\":\"uint64\",\"internalType\":\"uint64\"}]},{\"type\":\"error\",\"name\":\"SoldOut\",\"inputs\":[{\"name\":\"qwd\",\"type\":\"uint64\",\"internalType\":\"uint64\"},{\"name\":\"remaining\",\"type\":\"uint64\",\"internalType\":\"uint64\"}]},{\"type\":\"error\",\"name\":\"StaleFeed\",\"inputs\":[]},{\"type\":\"error\",\"name\":\"StringTooLong\",\"inputs\":[{\"name\":\"str\",\"type\":\"string\",\"internalType\":\"string\"}]},{\"type\":\"error\",\"name\":\"TooEarly\",\"inputs\":[]},{\"type\":\"error\",\"name\":\"TooLate\",\"inputs\":[]},{\"type\":\"error\",\"name\":\"TransferFailed\",\"inputs\":[]},{\"type\":\"error\",\"name\":\"VoucherAmount\",\"inputs\":[]},{\"type\":\"error\",\"name\":\"VoucherExpired\",\"inputs\":[]},{\"type\":\"error\",\"name\":\"VoucherRequired\",\"inputs\":[]},{\"type\":\"error\",\"name\":\"VoucherUsed\",\"inputs\":[]},{\"type\":\"error\",\"name\":\"ZeroAddress\",\"inputs\":[]},{\"type\":\"error\",\"name\":\"ZeroQwd\",\"inputs\":[]},{\"type\":\"error\",\"name\":\"ZeroQwidAddress\",\"inputs\":[]}]",
	Bin: "0x610220604052610e10600e556001600f553480156200001c575f80fd5b5060405162003acb38038062003acb8339810160408190526200003f91620004f4565b60408051808201825260088152675177696453616c6560c01b602080830191909152825180840190935260018352603160f81b90830152908b6001600160a01b038116620000a757604051631e4fbdf760e01b81525f60048201526024015b60405180910390fd5b620000b281620003dc565b506001805460ff60a01b19168155600255620000d0826003620003fa565b61012052620000e1816004620003fa565b61014052815160208084019190912060e052815190820120610100524660a0526200016e60e05161010051604080517f8b73c3c69bb8fe3d512ecc4cf759cc79239f7b179b0ffacaa9a75d522b39400f60208201529081019290925260608201524660808201523060a08201525f9060c00160405160208183030381529060405280519060200120905090565b60805250503060c0526001600160a01b03891615806200019557506001600160a01b038816155b15620001b45760405163d92e233d60e01b815260040160405180910390fd5b806001600160a01b03163b5f03620001df57604051633577d30b60e01b815260040160405180910390fd5b6001600160a01b038116610200526001600160401b0380831690841610158062000212575042826001600160401b031611155b156200023157604051635a4d284d60e11b815260040160405180910390fd5b6001600160401b038084166101c05282166101e0526040805163313ce56760e01b815290515f916001600160a01b0389169163313ce567916004808201926020929091908290030181865afa1580156200028d573d5f803e3d5ffd5b505050506040513d601f19601f82011682018060405250810190620002b39190620005ca565b905060ff8116600814620002e057604051632794014b60e01b815260ff821660048201526024016200009e565b6001600160a01b0386166101a08190526040805163313ce56760e01b8152905163313ce567916004808201926020929091908290030181865afa1580156200032a573d5f803e3d5ffd5b505050506040513d601f19601f82011682018060405250810190620003509190620005ca565b905060ff81166008146200037d57604051632794014b60e01b815260ff821660048201526024016200009e565b505060088054600160401b600160e01b031916680100000000000000006001600160a01b039a8b16021790555050600980546001600160a01b03191695871695909517909455509083166101605290911661018052600a5550620007cf565b600180546001600160a01b0319169055620003f78162000432565b50565b5f6020835110156200041957620004118362000481565b90506200042c565b8162000426848262000691565b5060ff90505b92915050565b5f80546001600160a01b038381166001600160a01b0319831681178455604051919092169283917f8be0079c531659141344cd1fd0a4f28419497f9722a3daafe3b4186f6b6457e09190a35050565b5f80829050601f81511115620004ae578260405163305a27a960e01b81526004016200009e91906200075d565b8051620004bb82620007ab565b179392505050565b6001600160a01b0381168114620003f7575f80fd5b80516001600160401b0381168114620004ef575f80fd5b919050565b5f805f805f805f805f806101408b8d0312156200050f575f80fd5b8a516200051c81620004c3565b60208c0151909a506200052f81620004c3565b60408c01519099506200054281620004c3565b60608c01519098506200055581620004c3565b60808c01519097506200056881620004c3565b60a08c01519096506200057b81620004c3565b60c08c015190955093506200059360e08c01620004d8565b9250620005a46101008c01620004d8565b91506101208b0151620005b781620004c3565b809150509295989b9194979a5092959850565b5f60208284031215620005db575f80fd5b815160ff81168114620005ec575f80fd5b9392505050565b634e487b7160e01b5f52604160045260245ffd5b600181811c908216806200061c57607f821691505b6020821081036200063b57634e487b7160e01b5f52602260045260245ffd5b50919050565b601f8211156200068c57805f5260205f20601f840160051c81016020851015620006685750805b601f840160051c820191505b8181101562000689575f815560010162000674565b50505b505050565b81516001600160401b03811115620006ad57620006ad620005f3565b620006c581620006be845462000607565b8462000641565b602080601f831160018114620006fb575f8415620006e35750858301515b5f19600386901b1c1916600185901b17855562000755565b5f85815260208120601f198616915b828110156200072b578886015182559484019460019091019084016200070a565b50858210156200074957878501515f19600388901b60f8161c191681555b505060018460011b0185555b505050505050565b5f602080835283518060208501525f5b818110156200078b578581018301518582016040015282016200076d565b505f604082860101526040601f19601f8301168501019250505092915050565b805160208083015191908110156200063b575f1960209190910360031b1b16919050565b60805160a05160c05160e05161010051610120516101405161016051610180516101a0516101c0516101e0516102005161322f6200089c5f395f8181610a0b015261106501525f81816104ce0152611f7601525f81816106b20152611f4401525f818161057f01528181610b4d0152610d0d01525f81816107b901528181611422015261160d01525f818161050101528181610d6701526120a201525f61215e01525f61212c01525f612a8501525f612a5d01525f6129b801525f6129e201525f612a0c015261322f5ff3fe60806040526004361061037c575f3560e01c806379ba5097116101d3578063ab53f3a8116100fd578063c3634ddc1161009d578063e30c39781161006d578063e30c397814610abc578063f0f4426014610ad9578063f2fde38b14610af8578063f9fd7caf14610b17575f80fd5b8063c3634ddc14610a40578063c4590d3f14610a5f578063c840690914610a7e578063e1bf905a14610a9d575f80fd5b8063b8adaa11116100d8578063b8adaa11146109bc578063bbe3fbfe146109db578063c18ae997146109fa578063c3285a7814610a2d575f80fd5b8063ab53f3a81461095f578063ad30dfb01461097e578063af6e40d01461099d575f80fd5b806388f4c1371161017357806391b7f5ed1161014357806391b7f5ed146108d957806391e56d64146108f857806394739e871461090d578063a44c4e6514610940575f80fd5b806388f4c1371461085b5780638b3948bd1461087a5780638cf668871461088f5780638da5cb5b146108bd575f80fd5b806381e7cb7c116101ae57806381e7cb7c146107db5780638392fe31146107f45780638456cb591461082057806384b0196e14610834575f80fd5b806379ba5097146107805780637d57900a146107945780638009b7bd146107a8575f80fd5b80634f6404cc116102b457806361d027b3116102545780636fc3c817116102245780636fc3c81714610708578063715018a61461072e5780637330631a1461074257806375e8146914610761575f80fd5b806361d027b314610682578063626883ec146106a157806366a38fad146106d457806369e7c3d7146106f3575f80fd5b80635f36e7181161028f5780635f36e718146105f55780635f7b866c1461062057806360c1c9ff1461063f57806361b8ce8c1461066d575f80fd5b80634f6404cc146105a157806351b80e41146105b65780635c975abb146105cb575f80fd5b80632f640a091161031f5780633e413bee116102fa5780633e413bee146104f05780633f4ba83a1461053b5780634893f3641461054f5780634d9a75e51461056e575f80fd5b80632f640a091461047f5780633b2fb8c51461049e5780633c4f4ff4146104bd575f80fd5b8063158f3fe81161035a578063158f3fe81461040b57806319b05f49146104205780631fff7b6214610441578063278ecde114610460575f80fd5b806306ec73c8146103805780630a1cb90c146103bc5780630bf390b8146103f5575b5f80fd5b34801561038b575f80fd5b5061039f61039a366004612bc4565b610b45565b6040516001600160401b0390911681526020015b60405180910390f35b3480156103c7575f80fd5b506103e76103d6366004612bc4565b60066020525f908152604090205481565b6040519081526020016103b3565b348015610400575f80fd5b506103e76212750081565b348015610416575f80fd5b506103e7600c5481565b34801561042b575f80fd5b5061043f61043a366004612bc4565b610b88565b005b34801561044c575f80fd5b506103e761045b366004612c51565b610cf4565b34801561046b575f80fd5b5061043f61047a366004612bc4565b610da5565b34801561048a575f80fd5b5061043f610499366004612cce565b610dc4565b3480156104a9575f80fd5b5061043f6104b8366004612bc4565b610e24565b3480156104c8575f80fd5b5061039f7f000000000000000000000000000000000000000000000000000000000000000081565b3480156104fb575f80fd5b506105237f000000000000000000000000000000000000000000000000000000000000000081565b6040516001600160a01b0390911681526020016103b3565b348015610546575f80fd5b5061043f610e31565b34801561055a575f80fd5b5061043f610569366004612ce9565b610e43565b348015610579575f80fd5b506105237f000000000000000000000000000000000000000000000000000000000000000081565b3480156105ac575f80fd5b506103e760055481565b3480156105c1575f80fd5b506103e7600b5481565b3480156105d6575f80fd5b50600154600160a01b900460ff165b60405190151581526020016103b3565b348015610600575f80fd5b506103e761060f366004612cce565b60156020525f908152604090205481565b34801561062b575f80fd5b5061043f61063a366004612d09565b610ee4565b34801561064a575f80fd5b506105e5610659366004612bc4565b60076020525f908152604090205460ff1681565b348015610678575f80fd5b506103e7600f5481565b34801561068d575f80fd5b50600954610523906001600160a01b031681565b3480156106ac575f80fd5b5061039f7f000000000000000000000000000000000000000000000000000000000000000081565b3480156106df575f80fd5b5061043f6106ee366004612bc4565b610f04565b3480156106fe575f80fd5b506103e7600e5481565b348015610713575f80fd5b5060085461052390600160401b90046001600160a01b031681565b348015610739575f80fd5b5061043f610f11565b34801561074d575f80fd5b5060085461039f906001600160401b031681565b34801561076c575f80fd5b5061043f61077b366004612ce9565b610f32565b34801561078b575f80fd5b5061043f611251565b34801561079f575f80fd5b506103e7611292565b3480156107b3575f80fd5b506105237f000000000000000000000000000000000000000000000000000000000000000081565b3480156107e6575f80fd5b506103e7652d79883d200081565b3480156107ff575f80fd5b5061081361080e366004612bc4565b6112a5565b6040516103b39190612d6f565b34801561082b575f80fd5b5061043f6113bb565b34801561083f575f80fd5b506108486113cb565b6040516103b39796959493929190612e2a565b348015610866575f80fd5b50601254610523906001600160a01b031681565b348015610885575f80fd5b506103e7600a5481565b34801561089a575f80fd5b506105e56108a9366004612bc4565b60116020525f908152604090205460ff1681565b3480156108c8575f80fd5b505f546001600160a01b0316610523565b3480156108e4575f80fd5b5061043f6108f3366004612bc4565b61140d565b348015610903575f80fd5b506103e760135481565b348015610918575f80fd5b506103e77f3da0b50bb4d5d6bec02c8ac086b64467f3b994ab039cd101c8ae8e3651242edf81565b34801561094b575f80fd5b5061039f61095a366004612bc4565b61141a565b34801561096a575f80fd5b5061043f610979366004612d09565b61144f565b348015610989575f80fd5b5061043f610998366004612bc4565b611461565b3480156109a8575f80fd5b5061043f6109b7366004612cce565b611510565b3480156109c7575f80fd5b5061043f6109d6366004612bc4565b61153a565b3480156109e6575f80fd5b50600d5461039f906001600160401b031681565b348015610a05575f80fd5b506105237f000000000000000000000000000000000000000000000000000000000000000081565b6103e7610a3b366004612ec1565b6115f4565b348015610a4b575f80fd5b5061043f610a5a366004612bc4565b611673565b348015610a6a575f80fd5b5061043f610a79366004612ce9565b611685565b348015610a89575f80fd5b5061043f610a98366004612f1d565b611698565b348015610aa8575f80fd5b5061043f610ab7366004612bc4565b611711565b348015610ac7575f80fd5b506001546001600160a01b0316610523565b348015610ae4575f80fd5b5061043f610af3366004612cce565b6117ac565b348015610b03575f80fd5b5061043f610b12366004612cce565b6117fd565b348015610b22575f80fd5b506105e5610b31366004612bc4565b60146020525f908152604090205460ff1681565b5f80610b75837f0000000000000000000000000000000000000000000000000000000000000000620f424061186d565b509050610b81816118bf565b9392505050565b600854600160401b90046001600160a01b03163314610bba576040516323b0553560e21b815260040160405180910390fd5b5f81815260106020526040902060016003820154600160801b900460ff166004811115610be957610be9612d37565b14610c2057600381015460405163418f386d60e11b8152610c1791600160801b900460ff1690600401612f36565b60405180910390fd5b6003810154610c43906212750090600160401b90046001600160401b0316612f58565b421015610c635760405163085de62560e01b815260040160405180910390fd5b610c736212750062015180612f58565b6003820154610c929190600160401b90046001600160401b0316612f58565b4210610cb15760405163ecdd1c2960e01b815260040160405180910390fd5b60038101805460ff60801b1916600160811b17905560405182907f8803fc454569835e33f189a26b5ffa0e12e0bbe753c5ecde5d0fe8c8aafb7e0f905f90a25050565b5f610cfd611918565b610d05611943565b5f80610d35877f0000000000000000000000000000000000000000000000000000000000000000620f424061186d565b915091505f610d488984848a8a8a61196b565b9050610d588960018a8486611b77565b9350610d8f6001600160a01b037f00000000000000000000000000000000000000000000000000000000000000001633308b611d40565b505050610d9c6001600255565b95945050505050565b610dad611943565b610db78133611dad565b610dc16001600255565b50565b610dcc611ec1565b6001600160a01b038116610df35760405163d92e233d60e01b815260040160405180910390fd5b600880546001600160a01b03909216600160401b0268010000000000000000600160e01b0319909216919091179055565b610e2c611ec1565b600e55565b610e39611ec1565b610e41611eed565b565b610e4b611ec1565b811580610e56575080155b80610e6d57505f8281526006602052604090205415155b15610e8b576040516398325be360e01b815260040160405180910390fd5b610e9481611f42565b5f82815260066020526040908190208290555182907fad5a4b91fe1560dfc7117101e4f838645a57a37091c2fc09f2fab20e03ffa74b90610ed89084815260200190565b60405180910390a25050565b610eec611943565b610ef68282611dad565b610f006001600255565b5050565b610f0c611ec1565b601355565b610f19611ec1565b604051638905116560e01b815260040160405180910390fd5b600854600160401b90046001600160a01b03163314610f64576040516323b0553560e21b815260040160405180910390fd5b610f6c611943565b5f82815260106020526040902060026003820154600160801b900460ff166004811115610f9b57610f9b612d37565b14610fc957600381015460405163418f386d60e11b8152610c1791600160801b900460ff1690600401612f36565b610fd96212750062015180612f58565b6003820154610ff89190600160401b90046001600160401b0316612f58565b42106110175760405163ecdd1c2960e01b815260040160405180910390fd5b5f8281526011602052604090205460ff161561104957604051630b9a49fb60e41b815260048101839052602401610c17565b8115806111555750600181015460038201546001600160a01b037f00000000000000000000000000000000000000000000000000000000000000001691630a91fe8a9130918791879160601b906001600160401b03808216916110b8916212750091600160401b900416612f58565b6040516001600160e01b031960e089901b1681526001600160a01b039096166004870152602486019490945260448501929092526001600160601b03191660648401526001600160401b0390811660848401521660a482015260c401602060405180830381865afa15801561112f573d5f803e3d5ffd5b505050506040513d601f19601f820116820180604052508101906111539190612f6b565b155b1561117357604051633577d30b60e01b815260040160405180910390fd5b5f828152601160205260408120805460ff191660011790556003820154600880546001600160401b039283169391926111ae91859116612f8a565b82546001600160401b039182166101009390930a92830291909202199091161790555060038101805460ff60801b1916600360801b17905560405182815283907f36b745fb090022b881c48d215775312daa664aad4220dfc838059269e9735f179060200160405180910390a26001810154600954600283015461124692600160a01b900460ff16916001600160a01b03169061200d565b50610f006001600255565b60015433906001600160a01b031681146112895760405163118cdaa760e01b81526001600160a01b0382166004820152602401610c17565b610dc1816120c9565b6112a26212750062015180612f58565b81565b6040805160e0810182525f80825260208201819052918101829052606081018290526080810182905260a0810182905260c08101919091525f82815260106020908152604091829020825160e08101845281546001600160a01b03168152600180830154606081901b6001600160601b031916948301949094529093919291840191600160a01b900460ff169081111561134157611341612d37565b600181111561135257611352612d37565b81526002820154602082015260038201546001600160401b038082166040840152600160401b8204166060830152608090910190600160801b900460ff1660048111156113a1576113a1612d37565b60048111156113b2576113b2612d37565b90525092915050565b6113c3611ec1565b610e416120e2565b5f6060805f805f60606113dc612125565b6113e4612157565b604080515f80825260208201909252600f60f81b9b939a50919850469750309650945092509050565b611415611ec1565b600a55565b5f80610b75837f0000000000000000000000000000000000000000000000000000000000000000670de0b6b3a764000061186d565b611457611943565b610ef68282612184565b611469611ec1565b5f8181526006602052604090205480158061149157505f8281526007602052604090205460ff165b156114af576040516398325be360e01b815260040160405180910390fd5b5f828152600760205260408120805460ff19166001179055600580548392906114d9908490612fbe565b909155505060405181815282907f242142f1ce2976337f8e02733ea646f1a3c5b11b5d83c59193ae25ecb69eb9ca90602001610ed8565b611518611ec1565b601280546001600160a01b0319166001600160a01b0392909216919091179055565b600854600160401b90046001600160a01b0316331461156c576040516323b0553560e21b815260040160405180910390fd5b611574611943565b5f81815260106020526040902060016003820154600160801b900460ff1660048111156115a3576115a3612d37565b146115d157600381015460405163418f386d60e11b8152610c1791600160801b900460ff1690600401612f36565b80546115e990839083906001600160a01b031661224d565b50610dc16001600255565b5f6115fd611918565b611605611943565b5f8061163a347f0000000000000000000000000000000000000000000000000000000000000000670de0b6b3a764000061186d565b915091505f61164d8884848a8a8a61196b565b905061165c885f348486611b77565b935050505061166b6001600255565b949350505050565b61167b611943565b610db78133612184565b61168d611ec1565b600b91909155600c55565b6116a0611ec1565b600854677fffffffffffffff906116c4906001600160401b03908116908416612f58565b11156116ee5760405163de95a0f760e01b81526001600160401b0382166004820152602401610c17565b600d805467ffffffffffffffff19166001600160401b0392909216919091179055565b611719611ec1565b611721611943565b5f81815260106020526040902060016003820154600160801b900460ff16600481111561175057611750612d37565b1415801561177e575060026003820154600160801b900460ff16600481111561177b5761177b612d37565b14155b156115d157600381015460405163418f386d60e11b8152610c1791600160801b900460ff1690600401612f36565b6117b4611ec1565b6001600160a01b0381166117db5760405163d92e233d60e01b815260040160405180910390fd5b600980546001600160a01b0319166001600160a01b0392909216919091179055565b611805611ec1565b600180546001600160a01b0383166001600160a01b031990911681179091556118355f546001600160a01b031690565b6001600160a01b03167f38d16b8cac22d99fc7c124b9cd0de2d3fa1faef420bfe791d8c362d765e2270060405160405180910390a350565b5f805f611879856123cd565b905061188686828661249d565b9250838061189657611896612fd1565b818709156118a55760016118a7565b5f5b6118b49060ff1684612f58565b915050935093915050565b5f80600a54836305f5e1006118d49190612fe5565b6118de9190612ffc565b90508015806118f45750677fffffffffffffff81115b156119125760405163081cba6160e41b815260040160405180910390fd5b92915050565b600154600160a01b900460ff1615610e415760405163d93c066560e01b815260040160405180910390fd5b600280540361196557604051633ee5aeb560e01b815260040160405180910390fd5b60028055565b5f6001600160601b0319871661199457604051635ae99cad60e01b815260040160405180910390fd5b600c5415806119a45750600b5486105b806119b05750600c5485115b156119d15760405163f0754ee560e01b815260048101879052602401610c17565b6119da866118bf565b9050836001600160401b0316816001600160401b03161015611a2257604051636b6ce23f60e11b81526001600160401b03808316600483015285166024820152604401610c17565b600d546001600160401b039081169082161115611a6957600d546040516344dee32560e11b81526001600160401b0380841660048301529091166024820152604401610c17565b611a7587868585612553565b335f90815260156020526040812054611a8f908790612f58565b6013549091508015801590611aa357508082115b15611acb5760405163f480e28560e01b81526004810183905260248101829052604401610c17565b335f908152601560205260408120839055600d8054859290611af79084906001600160401b0316612f8a565b92506101000a8154816001600160401b0302191690836001600160401b031602179055508260085f8282829054906101000a90046001600160401b0316611b3e919061301b565b92506101000a8154816001600160401b0302191690836001600160401b03160217905550611b6b87611f42565b50509695505050505050565b600f80545f9182611b878361303b565b909155505f81815260166020908152604091829020859055815160e0810183523381526001600160601b03198a16918101919091529192508101866001811115611bd357611bd3612d37565b8152602081018690526001600160401b03808616604083015242166060820152608001600190525f82815260106020908152604091829020835181546001600160a01b039091166001600160a01b0319918216178255918401516001808301805460609390931c9483168517815594860151929492936001600160a81b031990921690911790600160a01b908490811115611c7057611c70612d37565b021790555060608201516002820155608082015160038201805460a08501516001600160401b03908116600160401b026fffffffffffffffffffffffffffffffff199092169316929092179190911780825560c0840151919060ff60801b1916600160801b836004811115611ce757611ce7612d37565b0217905550905050336001600160a01b0316817f97212f4e24bd29ce596f32752c9c4f8d99676fe91b2c3264989bea554bc503eb88888888604051611d2f9493929190613053565b60405180910390a395945050505050565b6040516001600160a01b038481166024830152838116604483015260648201839052611da79186918216906323b872dd906084015b604051602081830303815290604052915060e01b6020820180516001600160e01b038381831617835250505050612729565b50505050565b5f82815260106020526040902060016003820154600160801b900460ff166004811115611ddc57611ddc612d37565b14158015611e0a575060026003820154600160801b900460ff166004811115611e0757611e07612d37565b14155b15611e3857600381015460405163418f386d60e11b8152610c1791600160801b900460ff1690600401612f36565b80546001600160a01b03163314611e625760405163239700bf60e11b815260040160405180910390fd5b611e726212750062015180612f58565b6003820154611e919190600160401b90046001600160401b0316612f58565b421015611eb15760405163085de62560e01b815260040160405180910390fd5b611ebc83828461224d565b505050565b5f546001600160a01b03163314610e415760405163118cdaa760e01b8152336004820152602401610c17565b611ef5612795565b6001805460ff60a01b191690557f5db9ee0a495bf2e6ff9c91a7834c1ba4fdd244a5e8aa4e537bd38aeae4b073aa335b6040516001600160a01b03909116815260200160405180910390a1565b7f00000000000000000000000000000000000000000000000000000000000000006001600160401b0316421080611fa257507f00000000000000000000000000000000000000000000000000000000000000006001600160401b03164210155b15611fc057604051635a4d284d60e11b815260040160405180910390fd5b5f81600554611fcf9190612f58565b9050652d79883d20008111156120075760405163f480e28560e01b815260048101829052652d79883d20006024820152604401610c17565b60055550565b5f83600181111561202057612020612d37565b03612095575f826001600160a01b0316826040515f6040518083038185875af1925050503d805f811461206e576040519150601f19603f3d011682016040523d82523d5f602084013e612073565b606091505b5050905080611da7576040516312171d8360e31b815260040160405180910390fd5b611ebc6001600160a01b037f00000000000000000000000000000000000000000000000000000000000000001683836127bf565b600180546001600160a01b0319169055610dc1816127f0565b6120ea611918565b6001805460ff60a01b1916600160a01b1790557f62e78cea01bee320cd4e420270b5ea74000d11b0c9f74754ebdbfc544b05a258611f253390565b60606121527f0000000000000000000000000000000000000000000000000000000000000000600361283f565b905090565b60606121527f0000000000000000000000000000000000000000000000000000000000000000600461283f565b5f82815260106020526040902080546001600160a01b031633146121bb5760405163239700bf60e11b815260040160405180910390fd5b60016003820154600160801b900460ff1660048111156121dd576121dd612d37565b1461220b57600381015460405163418f386d60e11b8152610c1791600160801b900460ff1690600401612f36565b600381015461222e906212750090600160401b90046001600160401b0316612f58565b4210611eb15760405163ecdd1c2960e01b815260040160405180910390fd5b6001600160a01b038116158061226b57506001600160a01b03811630145b156122895760405163d92e233d60e01b815260040160405180910390fd5b600382018054600160821b60ff60801b19821617909155600880546001600160401b03928316925f916122be91859116612f8a565b82546101009290920a6001600160401b038181021990931691831602179091556003840154600d80549183169350915f916122fb9185911661301b565b92506101000a8154816001600160401b0302191690836001600160401b0316021790555060165f8481526020019081526020015f205460055f8282546123419190612fbe565b90915550505f8381526016602090815260408083205485546001600160a01b031684526015909252822080549192909161237c908490612fbe565b9091555050604051339084907f16e7a7a8fd7c51d6b4d059d6d7eea946bff398eee64dd1894af645edd23d502b905f90a3611ebc8260010160149054906101000a900460ff1682846002015461200d565b5f805f836001600160a01b031663feaf968c6040518163ffffffff1660e01b815260040160a060405180830381865afa15801561240c573d5f803e3d5ffd5b505050506040513d601f19601f8201168201806040525081019061243091906130a8565b509350509250505f821361245757604051630d00677960e31b815260040160405180910390fd5b80158061246357504281115b806124785750600e546124768242612fbe565b115b15612496576040516350669dd960e11b815260040160405180910390fd5b5092915050565b5f838302815f1985870982811083820303915050805f036124d1578382816124c7576124c7612fd1565b0492505050610b81565b8084116124e8576124e860038515026011186128e9565b5f848688095f868103871696879004966002600389028118808a02820302808a02820302808a02820302808a02820302808a02820302808a02909103029181900381900460010186841190950394909402919094039290920491909117919091029150509392505050565b6012546001600160a01b03168061256a5750611da7565b5f82900361258b5760405163866697f760e01b815260040160405180910390fd5b5f80808061259b868801886130f4565b9350935093509350826001600160401b03164211156125cd57604051630abfec3f60e11b815260040160405180910390fd5b604080517f3da0b50bb4d5d6bec02c8ac086b64467f3b994ab039cd101c8ae8e3651242edf602082015233918101919091526001600160601b03198a166060820152608081018590526001600160401b03841660a082015260c081018390525f906126509060e001604051602081830303815290604052805190602001206128fa565b90505f8061265e8385612926565b5090925090505f81600381111561267757612677612d37565b1415806126965750876001600160a01b0316826001600160a01b031614155b156126b457604051630de54e5d60e31b815260040160405180910390fd5b5f8581526014602052604090205460ff16156126e3576040516337fc013d60e11b815260040160405180910390fd5b868b111561270457604051636aed347760e11b815260040160405180910390fd5b5050505f91825250601460205260409020805460ff1916600117905550505050505050565b5f8060205f8451602086015f885af180612748576040513d5f823e3d81fd5b50505f513d9150811561275f57806001141561276c565b6001600160a01b0384163b155b15611da757604051635274afe760e01b81526001600160a01b0385166004820152602401610c17565b600154600160a01b900460ff16610e4157604051638dfc202b60e01b815260040160405180910390fd5b6040516001600160a01b03838116602483015260448201839052611ebc91859182169063a9059cbb90606401611d75565b5f80546001600160a01b038381166001600160a01b0319831681178455604051919092169283917f8be0079c531659141344cd1fd0a4f28419497f9722a3daafe3b4186f6b6457e09190a35050565b606060ff8314612859576128528361296f565b9050611912565b818054612865906131c1565b80601f0160208091040260200160405190810160405280929190818152602001828054612891906131c1565b80156128dc5780601f106128b3576101008083540402835291602001916128dc565b820191905f5260205f20905b8154815290600101906020018083116128bf57829003601f168201915b5050505050905092915050565b634e487b715f52806020526024601cfd5b5f6119126129066129ac565b8360405161190160f01b8152600281019290925260228201526042902090565b5f805f835160410361295d576020840151604085015160608601515f1a61294f88828585612ad5565b955095509550505050612968565b505081515f91506002905b9250925092565b60605f61297b83612b9d565b6040805160208082528183019092529192505f91906020820181803683375050509182525060208101929092525090565b5f306001600160a01b037f000000000000000000000000000000000000000000000000000000000000000016148015612a0457507f000000000000000000000000000000000000000000000000000000000000000046145b15612a2e57507f000000000000000000000000000000000000000000000000000000000000000090565b612152604080517f8b73c3c69bb8fe3d512ecc4cf759cc79239f7b179b0ffacaa9a75d522b39400f60208201527f0000000000000000000000000000000000000000000000000000000000000000918101919091527f000000000000000000000000000000000000000000000000000000000000000060608201524660808201523060a08201525f9060c00160405160208183030381529060405280519060200120905090565b5f80807f7fffffffffffffffffffffffffffffff5d576e7357a4501ddfe92f46681b20a0841115612b0e57505f91506003905082612b93565b604080515f808252602082018084528a905260ff891692820192909252606081018790526080810186905260019060a0016020604051602081039080840390855afa158015612b5f573d5f803e3d5ffd5b5050604051601f1901519150506001600160a01b038116612b8a57505f925060019150829050612b93565b92505f91508190505b9450945094915050565b5f60ff8216601f81111561191257604051632cd44ac360e21b815260040160405180910390fd5b5f60208284031215612bd4575f80fd5b5035919050565b80356001600160601b031981168114612bf2575f80fd5b919050565b80356001600160401b0381168114612bf2575f80fd5b5f8083601f840112612c1d575f80fd5b5081356001600160401b03811115612c33575f80fd5b602083019150836020828501011115612c4a575f80fd5b9250929050565b5f805f805f60808688031215612c65575f80fd5b612c6e86612bdb565b945060208601359350612c8360408701612bf7565b925060608601356001600160401b03811115612c9d575f80fd5b612ca988828901612c0d565b969995985093965092949392505050565b6001600160a01b0381168114610dc1575f80fd5b5f60208284031215612cde575f80fd5b8135610b8181612cba565b5f8060408385031215612cfa575f80fd5b50508035926020909101359150565b5f8060408385031215612d1a575f80fd5b823591506020830135612d2c81612cba565b809150509250929050565b634e487b7160e01b5f52602160045260245ffd5b60028110612d5b57612d5b612d37565b9052565b60058110612d5b57612d5b612d37565b81516001600160a01b031681526020808301516001600160601b0319169082015260408083015160e0830191612da790840182612d4b565b506060830151606083015260808301516001600160401b0380821660808501528060a08601511660a0850152505060c083015161249660c0840182612d5f565b5f81518084525f5b81811015612e0b57602081850181015186830182015201612def565b505f602082860101526020601f19601f83011685010191505092915050565b60ff60f81b881681525f602060e06020840152612e4a60e084018a612de7565b8381036040850152612e5c818a612de7565b606085018990526001600160a01b038816608086015260a0850187905284810360c0860152855180825260208088019350909101905f5b81811015612eaf57835183529284019291840191600101612e93565b50909c9b505050505050505050505050565b5f805f8060608587031215612ed4575f80fd5b612edd85612bdb565b9350612eeb60208601612bf7565b925060408501356001600160401b03811115612f05575f80fd5b612f1187828801612c0d565b95989497509550505050565b5f60208284031215612f2d575f80fd5b610b8182612bf7565b602081016119128284612d5f565b634e487b7160e01b5f52601160045260245ffd5b8082018082111561191257611912612f44565b5f60208284031215612f7b575f80fd5b81518015158114610b81575f80fd5b6001600160401b0382811682821603908082111561249657612496612f44565b634e487b7160e01b5f52604160045260245ffd5b8181038181111561191257611912612f44565b634e487b7160e01b5f52601260045260245ffd5b808202811582820484141761191257611912612f44565b5f8261301657634e487b7160e01b5f52601260045260245ffd5b500490565b6001600160401b0381811683821601908082111561249657612496612f44565b5f6001820161304c5761304c612f44565b5060010190565b6001600160601b031985168152608081016130716020830186612d4b565b8360408301526001600160401b038316606083015295945050505050565b805169ffffffffffffffffffff81168114612bf2575f80fd5b5f805f805f60a086880312156130bc575f80fd5b6130c58661308f565b94506020860151935060408601519250606086015191506130e86080870161308f565b90509295509295909350565b5f805f8060808587031215613107575f80fd5b8435935061311760208601612bf7565b92506040850135915060608501356001600160401b0380821115613139575f80fd5b818701915087601f83011261314c575f80fd5b81358181111561315e5761315e612faa565b604051601f8201601f19908116603f0116810190838211818310171561318657613186612faa565b816040528281528a602084870101111561319e575f80fd5b826020860160208301375f60208483010152809550505050505092959194509250565b600181811c908216806131d557607f821691505b6020821081036131f357634e487b7160e01b5f52602260045260245ffd5b5091905056fea2646970667358221220776c134c0cd3816c138467411c9f01a8d0b63e22cc908e45ad823f1f3415b36164736f6c63430008180033",
}

// QwidSaleABI is the input ABI used to generate the binding from.
// Deprecated: Use QwidSaleMetaData.ABI instead.
var QwidSaleABI = QwidSaleMetaData.ABI

// QwidSaleBin is the compiled bytecode used for deploying new contracts.
// Deprecated: Use QwidSaleMetaData.Bin instead.
var QwidSaleBin = QwidSaleMetaData.Bin

// DeployQwidSale deploys a new Ethereum contract, binding an instance of QwidSale to it.
func DeployQwidSale(auth *bind.TransactOpts, backend bind.ContractBackend, owner_ common.Address, confirmer_ common.Address, treasury_ common.Address, usdc_ common.Address, ethUsdFeed_ common.Address, usdcUsdFeed_ common.Address, priceUsd_ *big.Int, start_ uint64, end_ uint64, bridge_ common.Address) (common.Address, *types.Transaction, *QwidSale, error) {
	parsed, err := QwidSaleMetaData.GetAbi()
	if err != nil {
		return common.Address{}, nil, nil, err
	}
	if parsed == nil {
		return common.Address{}, nil, nil, errors.New("GetABI returned nil")
	}

	address, tx, contract, err := bind.DeployContract(auth, *parsed, common.FromHex(QwidSaleBin), backend, owner_, confirmer_, treasury_, usdc_, ethUsdFeed_, usdcUsdFeed_, priceUsd_, start_, end_, bridge_)
	if err != nil {
		return common.Address{}, nil, nil, err
	}
	return address, tx, &QwidSale{QwidSaleCaller: QwidSaleCaller{contract: contract}, QwidSaleTransactor: QwidSaleTransactor{contract: contract}, QwidSaleFilterer: QwidSaleFilterer{contract: contract}}, nil
}

// QwidSale is an auto generated Go binding around an Ethereum contract.
type QwidSale struct {
	QwidSaleCaller     // Read-only binding to the contract
	QwidSaleTransactor // Write-only binding to the contract
	QwidSaleFilterer   // Log filterer for contract events
}

// QwidSaleCaller is an auto generated read-only Go binding around an Ethereum contract.
type QwidSaleCaller struct {
	contract *bind.BoundContract // Generic contract wrapper for the low level calls
}

// QwidSaleTransactor is an auto generated write-only Go binding around an Ethereum contract.
type QwidSaleTransactor struct {
	contract *bind.BoundContract // Generic contract wrapper for the low level calls
}

// QwidSaleFilterer is an auto generated log filtering Go binding around an Ethereum contract events.
type QwidSaleFilterer struct {
	contract *bind.BoundContract // Generic contract wrapper for the low level calls
}

// QwidSaleSession is an auto generated Go binding around an Ethereum contract,
// with pre-set call and transact options.
type QwidSaleSession struct {
	Contract     *QwidSale         // Generic contract binding to set the session for
	CallOpts     bind.CallOpts     // Call options to use throughout this session
	TransactOpts bind.TransactOpts // Transaction auth options to use throughout this session
}

// QwidSaleCallerSession is an auto generated read-only Go binding around an Ethereum contract,
// with pre-set call options.
type QwidSaleCallerSession struct {
	Contract *QwidSaleCaller // Generic contract caller binding to set the session for
	CallOpts bind.CallOpts   // Call options to use throughout this session
}

// QwidSaleTransactorSession is an auto generated write-only Go binding around an Ethereum contract,
// with pre-set transact options.
type QwidSaleTransactorSession struct {
	Contract     *QwidSaleTransactor // Generic contract transactor binding to set the session for
	TransactOpts bind.TransactOpts   // Transaction auth options to use throughout this session
}

// QwidSaleRaw is an auto generated low-level Go binding around an Ethereum contract.
type QwidSaleRaw struct {
	Contract *QwidSale // Generic contract binding to access the raw methods on
}

// QwidSaleCallerRaw is an auto generated low-level read-only Go binding around an Ethereum contract.
type QwidSaleCallerRaw struct {
	Contract *QwidSaleCaller // Generic read-only contract binding to access the raw methods on
}

// QwidSaleTransactorRaw is an auto generated low-level write-only Go binding around an Ethereum contract.
type QwidSaleTransactorRaw struct {
	Contract *QwidSaleTransactor // Generic write-only contract binding to access the raw methods on
}

// NewQwidSale creates a new instance of QwidSale, bound to a specific deployed contract.
func NewQwidSale(address common.Address, backend bind.ContractBackend) (*QwidSale, error) {
	contract, err := bindQwidSale(address, backend, backend, backend)
	if err != nil {
		return nil, err
	}
	return &QwidSale{QwidSaleCaller: QwidSaleCaller{contract: contract}, QwidSaleTransactor: QwidSaleTransactor{contract: contract}, QwidSaleFilterer: QwidSaleFilterer{contract: contract}}, nil
}

// NewQwidSaleCaller creates a new read-only instance of QwidSale, bound to a specific deployed contract.
func NewQwidSaleCaller(address common.Address, caller bind.ContractCaller) (*QwidSaleCaller, error) {
	contract, err := bindQwidSale(address, caller, nil, nil)
	if err != nil {
		return nil, err
	}
	return &QwidSaleCaller{contract: contract}, nil
}

// NewQwidSaleTransactor creates a new write-only instance of QwidSale, bound to a specific deployed contract.
func NewQwidSaleTransactor(address common.Address, transactor bind.ContractTransactor) (*QwidSaleTransactor, error) {
	contract, err := bindQwidSale(address, nil, transactor, nil)
	if err != nil {
		return nil, err
	}
	return &QwidSaleTransactor{contract: contract}, nil
}

// NewQwidSaleFilterer creates a new log filterer instance of QwidSale, bound to a specific deployed contract.
func NewQwidSaleFilterer(address common.Address, filterer bind.ContractFilterer) (*QwidSaleFilterer, error) {
	contract, err := bindQwidSale(address, nil, nil, filterer)
	if err != nil {
		return nil, err
	}
	return &QwidSaleFilterer{contract: contract}, nil
}

// bindQwidSale binds a generic wrapper to an already deployed contract.
func bindQwidSale(address common.Address, caller bind.ContractCaller, transactor bind.ContractTransactor, filterer bind.ContractFilterer) (*bind.BoundContract, error) {
	parsed, err := QwidSaleMetaData.GetAbi()
	if err != nil {
		return nil, err
	}
	return bind.NewBoundContract(address, *parsed, caller, transactor, filterer), nil
}

// Call invokes the (constant) contract method with params as input values and
// sets the output to result. The result type might be a single field for simple
// returns, a slice of interfaces for anonymous returns and a struct for named
// returns.
func (_QwidSale *QwidSaleRaw) Call(opts *bind.CallOpts, result *[]interface{}, method string, params ...interface{}) error {
	return _QwidSale.Contract.QwidSaleCaller.contract.Call(opts, result, method, params...)
}

// Transfer initiates a plain transaction to move funds to the contract, calling
// its default method if one is available.
func (_QwidSale *QwidSaleRaw) Transfer(opts *bind.TransactOpts) (*types.Transaction, error) {
	return _QwidSale.Contract.QwidSaleTransactor.contract.Transfer(opts)
}

// Transact invokes the (paid) contract method with params as input values.
func (_QwidSale *QwidSaleRaw) Transact(opts *bind.TransactOpts, method string, params ...interface{}) (*types.Transaction, error) {
	return _QwidSale.Contract.QwidSaleTransactor.contract.Transact(opts, method, params...)
}

// Call invokes the (constant) contract method with params as input values and
// sets the output to result. The result type might be a single field for simple
// returns, a slice of interfaces for anonymous returns and a struct for named
// returns.
func (_QwidSale *QwidSaleCallerRaw) Call(opts *bind.CallOpts, result *[]interface{}, method string, params ...interface{}) error {
	return _QwidSale.Contract.contract.Call(opts, result, method, params...)
}

// Transfer initiates a plain transaction to move funds to the contract, calling
// its default method if one is available.
func (_QwidSale *QwidSaleTransactorRaw) Transfer(opts *bind.TransactOpts) (*types.Transaction, error) {
	return _QwidSale.Contract.contract.Transfer(opts)
}

// Transact invokes the (paid) contract method with params as input values.
func (_QwidSale *QwidSaleTransactorRaw) Transact(opts *bind.TransactOpts, method string, params ...interface{}) (*types.Transaction, error) {
	return _QwidSale.Contract.contract.Transact(opts, method, params...)
}

// REFUNDTIMEOUT is a free data retrieval call binding the contract method 0x7d57900a.
//
// Solidity: function REFUND_TIMEOUT() view returns(uint256)
func (_QwidSale *QwidSaleCaller) REFUNDTIMEOUT(opts *bind.CallOpts) (*big.Int, error) {
	var out []interface{}
	err := _QwidSale.contract.Call(opts, &out, "REFUND_TIMEOUT")

	if err != nil {
		return *new(*big.Int), err
	}

	out0 := *abi.ConvertType(out[0], new(*big.Int)).(**big.Int)

	return out0, err

}

// REFUNDTIMEOUT is a free data retrieval call binding the contract method 0x7d57900a.
//
// Solidity: function REFUND_TIMEOUT() view returns(uint256)
func (_QwidSale *QwidSaleSession) REFUNDTIMEOUT() (*big.Int, error) {
	return _QwidSale.Contract.REFUNDTIMEOUT(&_QwidSale.CallOpts)
}

// REFUNDTIMEOUT is a free data retrieval call binding the contract method 0x7d57900a.
//
// Solidity: function REFUND_TIMEOUT() view returns(uint256)
func (_QwidSale *QwidSaleCallerSession) REFUNDTIMEOUT() (*big.Int, error) {
	return _QwidSale.Contract.REFUNDTIMEOUT(&_QwidSale.CallOpts)
}

// VOUCHERTYPEHASH is a free data retrieval call binding the contract method 0x94739e87.
//
// Solidity: function VOUCHER_TYPEHASH() view returns(bytes32)
func (_QwidSale *QwidSaleCaller) VOUCHERTYPEHASH(opts *bind.CallOpts) ([32]byte, error) {
	var out []interface{}
	err := _QwidSale.contract.Call(opts, &out, "VOUCHER_TYPEHASH")

	if err != nil {
		return *new([32]byte), err
	}

	out0 := *abi.ConvertType(out[0], new([32]byte)).(*[32]byte)

	return out0, err

}

// VOUCHERTYPEHASH is a free data retrieval call binding the contract method 0x94739e87.
//
// Solidity: function VOUCHER_TYPEHASH() view returns(bytes32)
func (_QwidSale *QwidSaleSession) VOUCHERTYPEHASH() ([32]byte, error) {
	return _QwidSale.Contract.VOUCHERTYPEHASH(&_QwidSale.CallOpts)
}

// VOUCHERTYPEHASH is a free data retrieval call binding the contract method 0x94739e87.
//
// Solidity: function VOUCHER_TYPEHASH() view returns(bytes32)
func (_QwidSale *QwidSaleCallerSession) VOUCHERTYPEHASH() ([32]byte, error) {
	return _QwidSale.Contract.VOUCHERTYPEHASH(&_QwidSale.CallOpts)
}

// WITHDRAWALPERIOD is a free data retrieval call binding the contract method 0x0bf390b8.
//
// Solidity: function WITHDRAWAL_PERIOD() view returns(uint256)
func (_QwidSale *QwidSaleCaller) WITHDRAWALPERIOD(opts *bind.CallOpts) (*big.Int, error) {
	var out []interface{}
	err := _QwidSale.contract.Call(opts, &out, "WITHDRAWAL_PERIOD")

	if err != nil {
		return *new(*big.Int), err
	}

	out0 := *abi.ConvertType(out[0], new(*big.Int)).(**big.Int)

	return out0, err

}

// WITHDRAWALPERIOD is a free data retrieval call binding the contract method 0x0bf390b8.
//
// Solidity: function WITHDRAWAL_PERIOD() view returns(uint256)
func (_QwidSale *QwidSaleSession) WITHDRAWALPERIOD() (*big.Int, error) {
	return _QwidSale.Contract.WITHDRAWALPERIOD(&_QwidSale.CallOpts)
}

// WITHDRAWALPERIOD is a free data retrieval call binding the contract method 0x0bf390b8.
//
// Solidity: function WITHDRAWAL_PERIOD() view returns(uint256)
func (_QwidSale *QwidSaleCallerSession) WITHDRAWALPERIOD() (*big.Int, error) {
	return _QwidSale.Contract.WITHDRAWALPERIOD(&_QwidSale.CallOpts)
}

// BoughtUsd is a free data retrieval call binding the contract method 0x5f36e718.
//
// Solidity: function boughtUsd(address ) view returns(uint256)
func (_QwidSale *QwidSaleCaller) BoughtUsd(opts *bind.CallOpts, arg0 common.Address) (*big.Int, error) {
	var out []interface{}
	err := _QwidSale.contract.Call(opts, &out, "boughtUsd", arg0)

	if err != nil {
		return *new(*big.Int), err
	}

	out0 := *abi.ConvertType(out[0], new(*big.Int)).(**big.Int)

	return out0, err

}

// BoughtUsd is a free data retrieval call binding the contract method 0x5f36e718.
//
// Solidity: function boughtUsd(address ) view returns(uint256)
func (_QwidSale *QwidSaleSession) BoughtUsd(arg0 common.Address) (*big.Int, error) {
	return _QwidSale.Contract.BoughtUsd(&_QwidSale.CallOpts, arg0)
}

// BoughtUsd is a free data retrieval call binding the contract method 0x5f36e718.
//
// Solidity: function boughtUsd(address ) view returns(uint256)
func (_QwidSale *QwidSaleCallerSession) BoughtUsd(arg0 common.Address) (*big.Int, error) {
	return _QwidSale.Contract.BoughtUsd(&_QwidSale.CallOpts, arg0)
}

// CampaignEnd is a free data retrieval call binding the contract method 0x3c4f4ff4.
//
// Solidity: function campaignEnd() view returns(uint64)
func (_QwidSale *QwidSaleCaller) CampaignEnd(opts *bind.CallOpts) (uint64, error) {
	var out []interface{}
	err := _QwidSale.contract.Call(opts, &out, "campaignEnd")

	if err != nil {
		return *new(uint64), err
	}

	out0 := *abi.ConvertType(out[0], new(uint64)).(*uint64)

	return out0, err

}

// CampaignEnd is a free data retrieval call binding the contract method 0x3c4f4ff4.
//
// Solidity: function campaignEnd() view returns(uint64)
func (_QwidSale *QwidSaleSession) CampaignEnd() (uint64, error) {
	return _QwidSale.Contract.CampaignEnd(&_QwidSale.CallOpts)
}

// CampaignEnd is a free data retrieval call binding the contract method 0x3c4f4ff4.
//
// Solidity: function campaignEnd() view returns(uint64)
func (_QwidSale *QwidSaleCallerSession) CampaignEnd() (uint64, error) {
	return _QwidSale.Contract.CampaignEnd(&_QwidSale.CallOpts)
}

// CampaignStart is a free data retrieval call binding the contract method 0x626883ec.
//
// Solidity: function campaignStart() view returns(uint64)
func (_QwidSale *QwidSaleCaller) CampaignStart(opts *bind.CallOpts) (uint64, error) {
	var out []interface{}
	err := _QwidSale.contract.Call(opts, &out, "campaignStart")

	if err != nil {
		return *new(uint64), err
	}

	out0 := *abi.ConvertType(out[0], new(uint64)).(*uint64)

	return out0, err

}

// CampaignStart is a free data retrieval call binding the contract method 0x626883ec.
//
// Solidity: function campaignStart() view returns(uint64)
func (_QwidSale *QwidSaleSession) CampaignStart() (uint64, error) {
	return _QwidSale.Contract.CampaignStart(&_QwidSale.CallOpts)
}

// CampaignStart is a free data retrieval call binding the contract method 0x626883ec.
//
// Solidity: function campaignStart() view returns(uint64)
func (_QwidSale *QwidSaleCallerSession) CampaignStart() (uint64, error) {
	return _QwidSale.Contract.CampaignStart(&_QwidSale.CallOpts)
}

// Confirmer is a free data retrieval call binding the contract method 0x6fc3c817.
//
// Solidity: function confirmer() view returns(address)
func (_QwidSale *QwidSaleCaller) Confirmer(opts *bind.CallOpts) (common.Address, error) {
	var out []interface{}
	err := _QwidSale.contract.Call(opts, &out, "confirmer")

	if err != nil {
		return *new(common.Address), err
	}

	out0 := *abi.ConvertType(out[0], new(common.Address)).(*common.Address)

	return out0, err

}

// Confirmer is a free data retrieval call binding the contract method 0x6fc3c817.
//
// Solidity: function confirmer() view returns(address)
func (_QwidSale *QwidSaleSession) Confirmer() (common.Address, error) {
	return _QwidSale.Contract.Confirmer(&_QwidSale.CallOpts)
}

// Confirmer is a free data retrieval call binding the contract method 0x6fc3c817.
//
// Solidity: function confirmer() view returns(address)
func (_QwidSale *QwidSaleCallerSession) Confirmer() (common.Address, error) {
	return _QwidSale.Contract.Confirmer(&_QwidSale.CallOpts)
}

// DeliveryBridge is a free data retrieval call binding the contract method 0xc18ae997.
//
// Solidity: function deliveryBridge() view returns(address)
func (_QwidSale *QwidSaleCaller) DeliveryBridge(opts *bind.CallOpts) (common.Address, error) {
	var out []interface{}
	err := _QwidSale.contract.Call(opts, &out, "deliveryBridge")

	if err != nil {
		return *new(common.Address), err
	}

	out0 := *abi.ConvertType(out[0], new(common.Address)).(*common.Address)

	return out0, err

}

// DeliveryBridge is a free data retrieval call binding the contract method 0xc18ae997.
//
// Solidity: function deliveryBridge() view returns(address)
func (_QwidSale *QwidSaleSession) DeliveryBridge() (common.Address, error) {
	return _QwidSale.Contract.DeliveryBridge(&_QwidSale.CallOpts)
}

// DeliveryBridge is a free data retrieval call binding the contract method 0xc18ae997.
//
// Solidity: function deliveryBridge() view returns(address)
func (_QwidSale *QwidSaleCallerSession) DeliveryBridge() (common.Address, error) {
	return _QwidSale.Contract.DeliveryBridge(&_QwidSale.CallOpts)
}

// Eip712Domain is a free data retrieval call binding the contract method 0x84b0196e.
//
// Solidity: function eip712Domain() view returns(bytes1 fields, string name, string version, uint256 chainId, address verifyingContract, bytes32 salt, uint256[] extensions)
func (_QwidSale *QwidSaleCaller) Eip712Domain(opts *bind.CallOpts) (struct {
	Fields            [1]byte
	Name              string
	Version           string
	ChainId           *big.Int
	VerifyingContract common.Address
	Salt              [32]byte
	Extensions        []*big.Int
}, error) {
	var out []interface{}
	err := _QwidSale.contract.Call(opts, &out, "eip712Domain")

	outstruct := new(struct {
		Fields            [1]byte
		Name              string
		Version           string
		ChainId           *big.Int
		VerifyingContract common.Address
		Salt              [32]byte
		Extensions        []*big.Int
	})
	if err != nil {
		return *outstruct, err
	}

	outstruct.Fields = *abi.ConvertType(out[0], new([1]byte)).(*[1]byte)
	outstruct.Name = *abi.ConvertType(out[1], new(string)).(*string)
	outstruct.Version = *abi.ConvertType(out[2], new(string)).(*string)
	outstruct.ChainId = *abi.ConvertType(out[3], new(*big.Int)).(**big.Int)
	outstruct.VerifyingContract = *abi.ConvertType(out[4], new(common.Address)).(*common.Address)
	outstruct.Salt = *abi.ConvertType(out[5], new([32]byte)).(*[32]byte)
	outstruct.Extensions = *abi.ConvertType(out[6], new([]*big.Int)).(*[]*big.Int)

	return *outstruct, err

}

// Eip712Domain is a free data retrieval call binding the contract method 0x84b0196e.
//
// Solidity: function eip712Domain() view returns(bytes1 fields, string name, string version, uint256 chainId, address verifyingContract, bytes32 salt, uint256[] extensions)
func (_QwidSale *QwidSaleSession) Eip712Domain() (struct {
	Fields            [1]byte
	Name              string
	Version           string
	ChainId           *big.Int
	VerifyingContract common.Address
	Salt              [32]byte
	Extensions        []*big.Int
}, error) {
	return _QwidSale.Contract.Eip712Domain(&_QwidSale.CallOpts)
}

// Eip712Domain is a free data retrieval call binding the contract method 0x84b0196e.
//
// Solidity: function eip712Domain() view returns(bytes1 fields, string name, string version, uint256 chainId, address verifyingContract, bytes32 salt, uint256[] extensions)
func (_QwidSale *QwidSaleCallerSession) Eip712Domain() (struct {
	Fields            [1]byte
	Name              string
	Version           string
	ChainId           *big.Int
	VerifyingContract common.Address
	Salt              [32]byte
	Extensions        []*big.Int
}, error) {
	return _QwidSale.Contract.Eip712Domain(&_QwidSale.CallOpts)
}

// EthUsdFeed is a free data retrieval call binding the contract method 0x8009b7bd.
//
// Solidity: function ethUsdFeed() view returns(address)
func (_QwidSale *QwidSaleCaller) EthUsdFeed(opts *bind.CallOpts) (common.Address, error) {
	var out []interface{}
	err := _QwidSale.contract.Call(opts, &out, "ethUsdFeed")

	if err != nil {
		return *new(common.Address), err
	}

	out0 := *abi.ConvertType(out[0], new(common.Address)).(*common.Address)

	return out0, err

}

// EthUsdFeed is a free data retrieval call binding the contract method 0x8009b7bd.
//
// Solidity: function ethUsdFeed() view returns(address)
func (_QwidSale *QwidSaleSession) EthUsdFeed() (common.Address, error) {
	return _QwidSale.Contract.EthUsdFeed(&_QwidSale.CallOpts)
}

// EthUsdFeed is a free data retrieval call binding the contract method 0x8009b7bd.
//
// Solidity: function ethUsdFeed() view returns(address)
func (_QwidSale *QwidSaleCallerSession) EthUsdFeed() (common.Address, error) {
	return _QwidSale.Contract.EthUsdFeed(&_QwidSale.CallOpts)
}

// ExternalSaleRefunded is a free data retrieval call binding the contract method 0x60c1c9ff.
//
// Solidity: function externalSaleRefunded(bytes32 ) view returns(bool)
func (_QwidSale *QwidSaleCaller) ExternalSaleRefunded(opts *bind.CallOpts, arg0 [32]byte) (bool, error) {
	var out []interface{}
	err := _QwidSale.contract.Call(opts, &out, "externalSaleRefunded", arg0)

	if err != nil {
		return *new(bool), err
	}

	out0 := *abi.ConvertType(out[0], new(bool)).(*bool)

	return out0, err

}

// ExternalSaleRefunded is a free data retrieval call binding the contract method 0x60c1c9ff.
//
// Solidity: function externalSaleRefunded(bytes32 ) view returns(bool)
func (_QwidSale *QwidSaleSession) ExternalSaleRefunded(arg0 [32]byte) (bool, error) {
	return _QwidSale.Contract.ExternalSaleRefunded(&_QwidSale.CallOpts, arg0)
}

// ExternalSaleRefunded is a free data retrieval call binding the contract method 0x60c1c9ff.
//
// Solidity: function externalSaleRefunded(bytes32 ) view returns(bool)
func (_QwidSale *QwidSaleCallerSession) ExternalSaleRefunded(arg0 [32]byte) (bool, error) {
	return _QwidSale.Contract.ExternalSaleRefunded(&_QwidSale.CallOpts, arg0)
}

// ExternalSaleUsd is a free data retrieval call binding the contract method 0x0a1cb90c.
//
// Solidity: function externalSaleUsd(bytes32 ) view returns(uint256)
func (_QwidSale *QwidSaleCaller) ExternalSaleUsd(opts *bind.CallOpts, arg0 [32]byte) (*big.Int, error) {
	var out []interface{}
	err := _QwidSale.contract.Call(opts, &out, "externalSaleUsd", arg0)

	if err != nil {
		return *new(*big.Int), err
	}

	out0 := *abi.ConvertType(out[0], new(*big.Int)).(**big.Int)

	return out0, err

}

// ExternalSaleUsd is a free data retrieval call binding the contract method 0x0a1cb90c.
//
// Solidity: function externalSaleUsd(bytes32 ) view returns(uint256)
func (_QwidSale *QwidSaleSession) ExternalSaleUsd(arg0 [32]byte) (*big.Int, error) {
	return _QwidSale.Contract.ExternalSaleUsd(&_QwidSale.CallOpts, arg0)
}

// ExternalSaleUsd is a free data retrieval call binding the contract method 0x0a1cb90c.
//
// Solidity: function externalSaleUsd(bytes32 ) view returns(uint256)
func (_QwidSale *QwidSaleCallerSession) ExternalSaleUsd(arg0 [32]byte) (*big.Int, error) {
	return _QwidSale.Contract.ExternalSaleUsd(&_QwidSale.CallOpts, arg0)
}

// HardCapUsd is a free data retrieval call binding the contract method 0x81e7cb7c.
//
// Solidity: function hardCapUsd() view returns(uint256)
func (_QwidSale *QwidSaleCaller) HardCapUsd(opts *bind.CallOpts) (*big.Int, error) {
	var out []interface{}
	err := _QwidSale.contract.Call(opts, &out, "hardCapUsd")

	if err != nil {
		return *new(*big.Int), err
	}

	out0 := *abi.ConvertType(out[0], new(*big.Int)).(**big.Int)

	return out0, err

}

// HardCapUsd is a free data retrieval call binding the contract method 0x81e7cb7c.
//
// Solidity: function hardCapUsd() view returns(uint256)
func (_QwidSale *QwidSaleSession) HardCapUsd() (*big.Int, error) {
	return _QwidSale.Contract.HardCapUsd(&_QwidSale.CallOpts)
}

// HardCapUsd is a free data retrieval call binding the contract method 0x81e7cb7c.
//
// Solidity: function hardCapUsd() view returns(uint256)
func (_QwidSale *QwidSaleCallerSession) HardCapUsd() (*big.Int, error) {
	return _QwidSale.Contract.HardCapUsd(&_QwidSale.CallOpts)
}

// MaxFeedAge is a free data retrieval call binding the contract method 0x69e7c3d7.
//
// Solidity: function maxFeedAge() view returns(uint256)
func (_QwidSale *QwidSaleCaller) MaxFeedAge(opts *bind.CallOpts) (*big.Int, error) {
	var out []interface{}
	err := _QwidSale.contract.Call(opts, &out, "maxFeedAge")

	if err != nil {
		return *new(*big.Int), err
	}

	out0 := *abi.ConvertType(out[0], new(*big.Int)).(**big.Int)

	return out0, err

}

// MaxFeedAge is a free data retrieval call binding the contract method 0x69e7c3d7.
//
// Solidity: function maxFeedAge() view returns(uint256)
func (_QwidSale *QwidSaleSession) MaxFeedAge() (*big.Int, error) {
	return _QwidSale.Contract.MaxFeedAge(&_QwidSale.CallOpts)
}

// MaxFeedAge is a free data retrieval call binding the contract method 0x69e7c3d7.
//
// Solidity: function maxFeedAge() view returns(uint256)
func (_QwidSale *QwidSaleCallerSession) MaxFeedAge() (*big.Int, error) {
	return _QwidSale.Contract.MaxFeedAge(&_QwidSale.CallOpts)
}

// MaxUsd is a free data retrieval call binding the contract method 0x158f3fe8.
//
// Solidity: function maxUsd() view returns(uint256)
func (_QwidSale *QwidSaleCaller) MaxUsd(opts *bind.CallOpts) (*big.Int, error) {
	var out []interface{}
	err := _QwidSale.contract.Call(opts, &out, "maxUsd")

	if err != nil {
		return *new(*big.Int), err
	}

	out0 := *abi.ConvertType(out[0], new(*big.Int)).(**big.Int)

	return out0, err

}

// MaxUsd is a free data retrieval call binding the contract method 0x158f3fe8.
//
// Solidity: function maxUsd() view returns(uint256)
func (_QwidSale *QwidSaleSession) MaxUsd() (*big.Int, error) {
	return _QwidSale.Contract.MaxUsd(&_QwidSale.CallOpts)
}

// MaxUsd is a free data retrieval call binding the contract method 0x158f3fe8.
//
// Solidity: function maxUsd() view returns(uint256)
func (_QwidSale *QwidSaleCallerSession) MaxUsd() (*big.Int, error) {
	return _QwidSale.Contract.MaxUsd(&_QwidSale.CallOpts)
}

// MinUsd is a free data retrieval call binding the contract method 0x51b80e41.
//
// Solidity: function minUsd() view returns(uint256)
func (_QwidSale *QwidSaleCaller) MinUsd(opts *bind.CallOpts) (*big.Int, error) {
	var out []interface{}
	err := _QwidSale.contract.Call(opts, &out, "minUsd")

	if err != nil {
		return *new(*big.Int), err
	}

	out0 := *abi.ConvertType(out[0], new(*big.Int)).(**big.Int)

	return out0, err

}

// MinUsd is a free data retrieval call binding the contract method 0x51b80e41.
//
// Solidity: function minUsd() view returns(uint256)
func (_QwidSale *QwidSaleSession) MinUsd() (*big.Int, error) {
	return _QwidSale.Contract.MinUsd(&_QwidSale.CallOpts)
}

// MinUsd is a free data retrieval call binding the contract method 0x51b80e41.
//
// Solidity: function minUsd() view returns(uint256)
func (_QwidSale *QwidSaleCallerSession) MinUsd() (*big.Int, error) {
	return _QwidSale.Contract.MinUsd(&_QwidSale.CallOpts)
}

// NextId is a free data retrieval call binding the contract method 0x61b8ce8c.
//
// Solidity: function nextId() view returns(uint256)
func (_QwidSale *QwidSaleCaller) NextId(opts *bind.CallOpts) (*big.Int, error) {
	var out []interface{}
	err := _QwidSale.contract.Call(opts, &out, "nextId")

	if err != nil {
		return *new(*big.Int), err
	}

	out0 := *abi.ConvertType(out[0], new(*big.Int)).(**big.Int)

	return out0, err

}

// NextId is a free data retrieval call binding the contract method 0x61b8ce8c.
//
// Solidity: function nextId() view returns(uint256)
func (_QwidSale *QwidSaleSession) NextId() (*big.Int, error) {
	return _QwidSale.Contract.NextId(&_QwidSale.CallOpts)
}

// NextId is a free data retrieval call binding the contract method 0x61b8ce8c.
//
// Solidity: function nextId() view returns(uint256)
func (_QwidSale *QwidSaleCallerSession) NextId() (*big.Int, error) {
	return _QwidSale.Contract.NextId(&_QwidSale.CallOpts)
}

// Owner is a free data retrieval call binding the contract method 0x8da5cb5b.
//
// Solidity: function owner() view returns(address)
func (_QwidSale *QwidSaleCaller) Owner(opts *bind.CallOpts) (common.Address, error) {
	var out []interface{}
	err := _QwidSale.contract.Call(opts, &out, "owner")

	if err != nil {
		return *new(common.Address), err
	}

	out0 := *abi.ConvertType(out[0], new(common.Address)).(*common.Address)

	return out0, err

}

// Owner is a free data retrieval call binding the contract method 0x8da5cb5b.
//
// Solidity: function owner() view returns(address)
func (_QwidSale *QwidSaleSession) Owner() (common.Address, error) {
	return _QwidSale.Contract.Owner(&_QwidSale.CallOpts)
}

// Owner is a free data retrieval call binding the contract method 0x8da5cb5b.
//
// Solidity: function owner() view returns(address)
func (_QwidSale *QwidSaleCallerSession) Owner() (common.Address, error) {
	return _QwidSale.Contract.Owner(&_QwidSale.CallOpts)
}

// Paused is a free data retrieval call binding the contract method 0x5c975abb.
//
// Solidity: function paused() view returns(bool)
func (_QwidSale *QwidSaleCaller) Paused(opts *bind.CallOpts) (bool, error) {
	var out []interface{}
	err := _QwidSale.contract.Call(opts, &out, "paused")

	if err != nil {
		return *new(bool), err
	}

	out0 := *abi.ConvertType(out[0], new(bool)).(*bool)

	return out0, err

}

// Paused is a free data retrieval call binding the contract method 0x5c975abb.
//
// Solidity: function paused() view returns(bool)
func (_QwidSale *QwidSaleSession) Paused() (bool, error) {
	return _QwidSale.Contract.Paused(&_QwidSale.CallOpts)
}

// Paused is a free data retrieval call binding the contract method 0x5c975abb.
//
// Solidity: function paused() view returns(bool)
func (_QwidSale *QwidSaleCallerSession) Paused() (bool, error) {
	return _QwidSale.Contract.Paused(&_QwidSale.CallOpts)
}

// PendingOwner is a free data retrieval call binding the contract method 0xe30c3978.
//
// Solidity: function pendingOwner() view returns(address)
func (_QwidSale *QwidSaleCaller) PendingOwner(opts *bind.CallOpts) (common.Address, error) {
	var out []interface{}
	err := _QwidSale.contract.Call(opts, &out, "pendingOwner")

	if err != nil {
		return *new(common.Address), err
	}

	out0 := *abi.ConvertType(out[0], new(common.Address)).(*common.Address)

	return out0, err

}

// PendingOwner is a free data retrieval call binding the contract method 0xe30c3978.
//
// Solidity: function pendingOwner() view returns(address)
func (_QwidSale *QwidSaleSession) PendingOwner() (common.Address, error) {
	return _QwidSale.Contract.PendingOwner(&_QwidSale.CallOpts)
}

// PendingOwner is a free data retrieval call binding the contract method 0xe30c3978.
//
// Solidity: function pendingOwner() view returns(address)
func (_QwidSale *QwidSaleCallerSession) PendingOwner() (common.Address, error) {
	return _QwidSale.Contract.PendingOwner(&_QwidSale.CallOpts)
}

// PerAddressCapUsd is a free data retrieval call binding the contract method 0x91e56d64.
//
// Solidity: function perAddressCapUsd() view returns(uint256)
func (_QwidSale *QwidSaleCaller) PerAddressCapUsd(opts *bind.CallOpts) (*big.Int, error) {
	var out []interface{}
	err := _QwidSale.contract.Call(opts, &out, "perAddressCapUsd")

	if err != nil {
		return *new(*big.Int), err
	}

	out0 := *abi.ConvertType(out[0], new(*big.Int)).(**big.Int)

	return out0, err

}

// PerAddressCapUsd is a free data retrieval call binding the contract method 0x91e56d64.
//
// Solidity: function perAddressCapUsd() view returns(uint256)
func (_QwidSale *QwidSaleSession) PerAddressCapUsd() (*big.Int, error) {
	return _QwidSale.Contract.PerAddressCapUsd(&_QwidSale.CallOpts)
}

// PerAddressCapUsd is a free data retrieval call binding the contract method 0x91e56d64.
//
// Solidity: function perAddressCapUsd() view returns(uint256)
func (_QwidSale *QwidSaleCallerSession) PerAddressCapUsd() (*big.Int, error) {
	return _QwidSale.Contract.PerAddressCapUsd(&_QwidSale.CallOpts)
}

// PriceUsd is a free data retrieval call binding the contract method 0x8b3948bd.
//
// Solidity: function priceUsd() view returns(uint256)
func (_QwidSale *QwidSaleCaller) PriceUsd(opts *bind.CallOpts) (*big.Int, error) {
	var out []interface{}
	err := _QwidSale.contract.Call(opts, &out, "priceUsd")

	if err != nil {
		return *new(*big.Int), err
	}

	out0 := *abi.ConvertType(out[0], new(*big.Int)).(**big.Int)

	return out0, err

}

// PriceUsd is a free data retrieval call binding the contract method 0x8b3948bd.
//
// Solidity: function priceUsd() view returns(uint256)
func (_QwidSale *QwidSaleSession) PriceUsd() (*big.Int, error) {
	return _QwidSale.Contract.PriceUsd(&_QwidSale.CallOpts)
}

// PriceUsd is a free data retrieval call binding the contract method 0x8b3948bd.
//
// Solidity: function priceUsd() view returns(uint256)
func (_QwidSale *QwidSaleCallerSession) PriceUsd() (*big.Int, error) {
	return _QwidSale.Contract.PriceUsd(&_QwidSale.CallOpts)
}

// Purchases is a free data retrieval call binding the contract method 0x8392fe31.
//
// Solidity: function purchases(uint256 id) view returns((address,bytes20,uint8,uint256,uint64,uint64,uint8))
func (_QwidSale *QwidSaleCaller) Purchases(opts *bind.CallOpts, id *big.Int) (QwidSalePurchase, error) {
	var out []interface{}
	err := _QwidSale.contract.Call(opts, &out, "purchases", id)

	if err != nil {
		return *new(QwidSalePurchase), err
	}

	out0 := *abi.ConvertType(out[0], new(QwidSalePurchase)).(*QwidSalePurchase)

	return out0, err

}

// Purchases is a free data retrieval call binding the contract method 0x8392fe31.
//
// Solidity: function purchases(uint256 id) view returns((address,bytes20,uint8,uint256,uint64,uint64,uint8))
func (_QwidSale *QwidSaleSession) Purchases(id *big.Int) (QwidSalePurchase, error) {
	return _QwidSale.Contract.Purchases(&_QwidSale.CallOpts, id)
}

// Purchases is a free data retrieval call binding the contract method 0x8392fe31.
//
// Solidity: function purchases(uint256 id) view returns((address,bytes20,uint8,uint256,uint64,uint64,uint8))
func (_QwidSale *QwidSaleCallerSession) Purchases(id *big.Int) (QwidSalePurchase, error) {
	return _QwidSale.Contract.Purchases(&_QwidSale.CallOpts, id)
}

// QuoteETH is a free data retrieval call binding the contract method 0xa44c4e65.
//
// Solidity: function quoteETH(uint256 weiAmount) view returns(uint64)
func (_QwidSale *QwidSaleCaller) QuoteETH(opts *bind.CallOpts, weiAmount *big.Int) (uint64, error) {
	var out []interface{}
	err := _QwidSale.contract.Call(opts, &out, "quoteETH", weiAmount)

	if err != nil {
		return *new(uint64), err
	}

	out0 := *abi.ConvertType(out[0], new(uint64)).(*uint64)

	return out0, err

}

// QuoteETH is a free data retrieval call binding the contract method 0xa44c4e65.
//
// Solidity: function quoteETH(uint256 weiAmount) view returns(uint64)
func (_QwidSale *QwidSaleSession) QuoteETH(weiAmount *big.Int) (uint64, error) {
	return _QwidSale.Contract.QuoteETH(&_QwidSale.CallOpts, weiAmount)
}

// QuoteETH is a free data retrieval call binding the contract method 0xa44c4e65.
//
// Solidity: function quoteETH(uint256 weiAmount) view returns(uint64)
func (_QwidSale *QwidSaleCallerSession) QuoteETH(weiAmount *big.Int) (uint64, error) {
	return _QwidSale.Contract.QuoteETH(&_QwidSale.CallOpts, weiAmount)
}

// QuoteUSDC is a free data retrieval call binding the contract method 0x06ec73c8.
//
// Solidity: function quoteUSDC(uint256 usdcAmount) view returns(uint64)
func (_QwidSale *QwidSaleCaller) QuoteUSDC(opts *bind.CallOpts, usdcAmount *big.Int) (uint64, error) {
	var out []interface{}
	err := _QwidSale.contract.Call(opts, &out, "quoteUSDC", usdcAmount)

	if err != nil {
		return *new(uint64), err
	}

	out0 := *abi.ConvertType(out[0], new(uint64)).(*uint64)

	return out0, err

}

// QuoteUSDC is a free data retrieval call binding the contract method 0x06ec73c8.
//
// Solidity: function quoteUSDC(uint256 usdcAmount) view returns(uint64)
func (_QwidSale *QwidSaleSession) QuoteUSDC(usdcAmount *big.Int) (uint64, error) {
	return _QwidSale.Contract.QuoteUSDC(&_QwidSale.CallOpts, usdcAmount)
}

// QuoteUSDC is a free data retrieval call binding the contract method 0x06ec73c8.
//
// Solidity: function quoteUSDC(uint256 usdcAmount) view returns(uint64)
func (_QwidSale *QwidSaleCallerSession) QuoteUSDC(usdcAmount *big.Int) (uint64, error) {
	return _QwidSale.Contract.QuoteUSDC(&_QwidSale.CallOpts, usdcAmount)
}

// RemainingQwd is a free data retrieval call binding the contract method 0xbbe3fbfe.
//
// Solidity: function remainingQwd() view returns(uint64)
func (_QwidSale *QwidSaleCaller) RemainingQwd(opts *bind.CallOpts) (uint64, error) {
	var out []interface{}
	err := _QwidSale.contract.Call(opts, &out, "remainingQwd")

	if err != nil {
		return *new(uint64), err
	}

	out0 := *abi.ConvertType(out[0], new(uint64)).(*uint64)

	return out0, err

}

// RemainingQwd is a free data retrieval call binding the contract method 0xbbe3fbfe.
//
// Solidity: function remainingQwd() view returns(uint64)
func (_QwidSale *QwidSaleSession) RemainingQwd() (uint64, error) {
	return _QwidSale.Contract.RemainingQwd(&_QwidSale.CallOpts)
}

// RemainingQwd is a free data retrieval call binding the contract method 0xbbe3fbfe.
//
// Solidity: function remainingQwd() view returns(uint64)
func (_QwidSale *QwidSaleCallerSession) RemainingQwd() (uint64, error) {
	return _QwidSale.Contract.RemainingQwd(&_QwidSale.CallOpts)
}

// RenounceOwnership is a free data retrieval call binding the contract method 0x715018a6.
//
// Solidity: function renounceOwnership() view returns()
func (_QwidSale *QwidSaleCaller) RenounceOwnership(opts *bind.CallOpts) error {
	var out []interface{}
	err := _QwidSale.contract.Call(opts, &out, "renounceOwnership")

	if err != nil {
		return err
	}

	return err

}

// RenounceOwnership is a free data retrieval call binding the contract method 0x715018a6.
//
// Solidity: function renounceOwnership() view returns()
func (_QwidSale *QwidSaleSession) RenounceOwnership() error {
	return _QwidSale.Contract.RenounceOwnership(&_QwidSale.CallOpts)
}

// RenounceOwnership is a free data retrieval call binding the contract method 0x715018a6.
//
// Solidity: function renounceOwnership() view returns()
func (_QwidSale *QwidSaleCallerSession) RenounceOwnership() error {
	return _QwidSale.Contract.RenounceOwnership(&_QwidSale.CallOpts)
}

// ReservedQwd is a free data retrieval call binding the contract method 0x7330631a.
//
// Solidity: function reservedQwd() view returns(uint64)
func (_QwidSale *QwidSaleCaller) ReservedQwd(opts *bind.CallOpts) (uint64, error) {
	var out []interface{}
	err := _QwidSale.contract.Call(opts, &out, "reservedQwd")

	if err != nil {
		return *new(uint64), err
	}

	out0 := *abi.ConvertType(out[0], new(uint64)).(*uint64)

	return out0, err

}

// ReservedQwd is a free data retrieval call binding the contract method 0x7330631a.
//
// Solidity: function reservedQwd() view returns(uint64)
func (_QwidSale *QwidSaleSession) ReservedQwd() (uint64, error) {
	return _QwidSale.Contract.ReservedQwd(&_QwidSale.CallOpts)
}

// ReservedQwd is a free data retrieval call binding the contract method 0x7330631a.
//
// Solidity: function reservedQwd() view returns(uint64)
func (_QwidSale *QwidSaleCallerSession) ReservedQwd() (uint64, error) {
	return _QwidSale.Contract.ReservedQwd(&_QwidSale.CallOpts)
}

// TotalRaisedUsd is a free data retrieval call binding the contract method 0x4f6404cc.
//
// Solidity: function totalRaisedUsd() view returns(uint256)
func (_QwidSale *QwidSaleCaller) TotalRaisedUsd(opts *bind.CallOpts) (*big.Int, error) {
	var out []interface{}
	err := _QwidSale.contract.Call(opts, &out, "totalRaisedUsd")

	if err != nil {
		return *new(*big.Int), err
	}

	out0 := *abi.ConvertType(out[0], new(*big.Int)).(**big.Int)

	return out0, err

}

// TotalRaisedUsd is a free data retrieval call binding the contract method 0x4f6404cc.
//
// Solidity: function totalRaisedUsd() view returns(uint256)
func (_QwidSale *QwidSaleSession) TotalRaisedUsd() (*big.Int, error) {
	return _QwidSale.Contract.TotalRaisedUsd(&_QwidSale.CallOpts)
}

// TotalRaisedUsd is a free data retrieval call binding the contract method 0x4f6404cc.
//
// Solidity: function totalRaisedUsd() view returns(uint256)
func (_QwidSale *QwidSaleCallerSession) TotalRaisedUsd() (*big.Int, error) {
	return _QwidSale.Contract.TotalRaisedUsd(&_QwidSale.CallOpts)
}

// Treasury is a free data retrieval call binding the contract method 0x61d027b3.
//
// Solidity: function treasury() view returns(address)
func (_QwidSale *QwidSaleCaller) Treasury(opts *bind.CallOpts) (common.Address, error) {
	var out []interface{}
	err := _QwidSale.contract.Call(opts, &out, "treasury")

	if err != nil {
		return *new(common.Address), err
	}

	out0 := *abi.ConvertType(out[0], new(common.Address)).(*common.Address)

	return out0, err

}

// Treasury is a free data retrieval call binding the contract method 0x61d027b3.
//
// Solidity: function treasury() view returns(address)
func (_QwidSale *QwidSaleSession) Treasury() (common.Address, error) {
	return _QwidSale.Contract.Treasury(&_QwidSale.CallOpts)
}

// Treasury is a free data retrieval call binding the contract method 0x61d027b3.
//
// Solidity: function treasury() view returns(address)
func (_QwidSale *QwidSaleCallerSession) Treasury() (common.Address, error) {
	return _QwidSale.Contract.Treasury(&_QwidSale.CallOpts)
}

// Usdc is a free data retrieval call binding the contract method 0x3e413bee.
//
// Solidity: function usdc() view returns(address)
func (_QwidSale *QwidSaleCaller) Usdc(opts *bind.CallOpts) (common.Address, error) {
	var out []interface{}
	err := _QwidSale.contract.Call(opts, &out, "usdc")

	if err != nil {
		return *new(common.Address), err
	}

	out0 := *abi.ConvertType(out[0], new(common.Address)).(*common.Address)

	return out0, err

}

// Usdc is a free data retrieval call binding the contract method 0x3e413bee.
//
// Solidity: function usdc() view returns(address)
func (_QwidSale *QwidSaleSession) Usdc() (common.Address, error) {
	return _QwidSale.Contract.Usdc(&_QwidSale.CallOpts)
}

// Usdc is a free data retrieval call binding the contract method 0x3e413bee.
//
// Solidity: function usdc() view returns(address)
func (_QwidSale *QwidSaleCallerSession) Usdc() (common.Address, error) {
	return _QwidSale.Contract.Usdc(&_QwidSale.CallOpts)
}

// UsdcUsdFeed is a free data retrieval call binding the contract method 0x4d9a75e5.
//
// Solidity: function usdcUsdFeed() view returns(address)
func (_QwidSale *QwidSaleCaller) UsdcUsdFeed(opts *bind.CallOpts) (common.Address, error) {
	var out []interface{}
	err := _QwidSale.contract.Call(opts, &out, "usdcUsdFeed")

	if err != nil {
		return *new(common.Address), err
	}

	out0 := *abi.ConvertType(out[0], new(common.Address)).(*common.Address)

	return out0, err

}

// UsdcUsdFeed is a free data retrieval call binding the contract method 0x4d9a75e5.
//
// Solidity: function usdcUsdFeed() view returns(address)
func (_QwidSale *QwidSaleSession) UsdcUsdFeed() (common.Address, error) {
	return _QwidSale.Contract.UsdcUsdFeed(&_QwidSale.CallOpts)
}

// UsdcUsdFeed is a free data retrieval call binding the contract method 0x4d9a75e5.
//
// Solidity: function usdcUsdFeed() view returns(address)
func (_QwidSale *QwidSaleCallerSession) UsdcUsdFeed() (common.Address, error) {
	return _QwidSale.Contract.UsdcUsdFeed(&_QwidSale.CallOpts)
}

// UsedQwidTx is a free data retrieval call binding the contract method 0x8cf66887.
//
// Solidity: function usedQwidTx(bytes32 ) view returns(bool)
func (_QwidSale *QwidSaleCaller) UsedQwidTx(opts *bind.CallOpts, arg0 [32]byte) (bool, error) {
	var out []interface{}
	err := _QwidSale.contract.Call(opts, &out, "usedQwidTx", arg0)

	if err != nil {
		return *new(bool), err
	}

	out0 := *abi.ConvertType(out[0], new(bool)).(*bool)

	return out0, err

}

// UsedQwidTx is a free data retrieval call binding the contract method 0x8cf66887.
//
// Solidity: function usedQwidTx(bytes32 ) view returns(bool)
func (_QwidSale *QwidSaleSession) UsedQwidTx(arg0 [32]byte) (bool, error) {
	return _QwidSale.Contract.UsedQwidTx(&_QwidSale.CallOpts, arg0)
}

// UsedQwidTx is a free data retrieval call binding the contract method 0x8cf66887.
//
// Solidity: function usedQwidTx(bytes32 ) view returns(bool)
func (_QwidSale *QwidSaleCallerSession) UsedQwidTx(arg0 [32]byte) (bool, error) {
	return _QwidSale.Contract.UsedQwidTx(&_QwidSale.CallOpts, arg0)
}

// UsedVoucherNonce is a free data retrieval call binding the contract method 0xf9fd7caf.
//
// Solidity: function usedVoucherNonce(uint256 ) view returns(bool)
func (_QwidSale *QwidSaleCaller) UsedVoucherNonce(opts *bind.CallOpts, arg0 *big.Int) (bool, error) {
	var out []interface{}
	err := _QwidSale.contract.Call(opts, &out, "usedVoucherNonce", arg0)

	if err != nil {
		return *new(bool), err
	}

	out0 := *abi.ConvertType(out[0], new(bool)).(*bool)

	return out0, err

}

// UsedVoucherNonce is a free data retrieval call binding the contract method 0xf9fd7caf.
//
// Solidity: function usedVoucherNonce(uint256 ) view returns(bool)
func (_QwidSale *QwidSaleSession) UsedVoucherNonce(arg0 *big.Int) (bool, error) {
	return _QwidSale.Contract.UsedVoucherNonce(&_QwidSale.CallOpts, arg0)
}

// UsedVoucherNonce is a free data retrieval call binding the contract method 0xf9fd7caf.
//
// Solidity: function usedVoucherNonce(uint256 ) view returns(bool)
func (_QwidSale *QwidSaleCallerSession) UsedVoucherNonce(arg0 *big.Int) (bool, error) {
	return _QwidSale.Contract.UsedVoucherNonce(&_QwidSale.CallOpts, arg0)
}

// VoucherSigner is a free data retrieval call binding the contract method 0x88f4c137.
//
// Solidity: function voucherSigner() view returns(address)
func (_QwidSale *QwidSaleCaller) VoucherSigner(opts *bind.CallOpts) (common.Address, error) {
	var out []interface{}
	err := _QwidSale.contract.Call(opts, &out, "voucherSigner")

	if err != nil {
		return *new(common.Address), err
	}

	out0 := *abi.ConvertType(out[0], new(common.Address)).(*common.Address)

	return out0, err

}

// VoucherSigner is a free data retrieval call binding the contract method 0x88f4c137.
//
// Solidity: function voucherSigner() view returns(address)
func (_QwidSale *QwidSaleSession) VoucherSigner() (common.Address, error) {
	return _QwidSale.Contract.VoucherSigner(&_QwidSale.CallOpts)
}

// VoucherSigner is a free data retrieval call binding the contract method 0x88f4c137.
//
// Solidity: function voucherSigner() view returns(address)
func (_QwidSale *QwidSaleCallerSession) VoucherSigner() (common.Address, error) {
	return _QwidSale.Contract.VoucherSigner(&_QwidSale.CallOpts)
}

// Accept is a paid mutator transaction binding the contract method 0x19b05f49.
//
// Solidity: function accept(uint256 id) returns()
func (_QwidSale *QwidSaleTransactor) Accept(opts *bind.TransactOpts, id *big.Int) (*types.Transaction, error) {
	return _QwidSale.contract.Transact(opts, "accept", id)
}

// Accept is a paid mutator transaction binding the contract method 0x19b05f49.
//
// Solidity: function accept(uint256 id) returns()
func (_QwidSale *QwidSaleSession) Accept(id *big.Int) (*types.Transaction, error) {
	return _QwidSale.Contract.Accept(&_QwidSale.TransactOpts, id)
}

// Accept is a paid mutator transaction binding the contract method 0x19b05f49.
//
// Solidity: function accept(uint256 id) returns()
func (_QwidSale *QwidSaleTransactorSession) Accept(id *big.Int) (*types.Transaction, error) {
	return _QwidSale.Contract.Accept(&_QwidSale.TransactOpts, id)
}

// AcceptOwnership is a paid mutator transaction binding the contract method 0x79ba5097.
//
// Solidity: function acceptOwnership() returns()
func (_QwidSale *QwidSaleTransactor) AcceptOwnership(opts *bind.TransactOpts) (*types.Transaction, error) {
	return _QwidSale.contract.Transact(opts, "acceptOwnership")
}

// AcceptOwnership is a paid mutator transaction binding the contract method 0x79ba5097.
//
// Solidity: function acceptOwnership() returns()
func (_QwidSale *QwidSaleSession) AcceptOwnership() (*types.Transaction, error) {
	return _QwidSale.Contract.AcceptOwnership(&_QwidSale.TransactOpts)
}

// AcceptOwnership is a paid mutator transaction binding the contract method 0x79ba5097.
//
// Solidity: function acceptOwnership() returns()
func (_QwidSale *QwidSaleTransactorSession) AcceptOwnership() (*types.Transaction, error) {
	return _QwidSale.Contract.AcceptOwnership(&_QwidSale.TransactOpts)
}

// BuyWithETH is a paid mutator transaction binding the contract method 0xc3285a78.
//
// Solidity: function buyWithETH(bytes20 qwid, uint64 minQwd, bytes voucher) payable returns(uint256 id)
func (_QwidSale *QwidSaleTransactor) BuyWithETH(opts *bind.TransactOpts, qwid [20]byte, minQwd uint64, voucher []byte) (*types.Transaction, error) {
	return _QwidSale.contract.Transact(opts, "buyWithETH", qwid, minQwd, voucher)
}

// BuyWithETH is a paid mutator transaction binding the contract method 0xc3285a78.
//
// Solidity: function buyWithETH(bytes20 qwid, uint64 minQwd, bytes voucher) payable returns(uint256 id)
func (_QwidSale *QwidSaleSession) BuyWithETH(qwid [20]byte, minQwd uint64, voucher []byte) (*types.Transaction, error) {
	return _QwidSale.Contract.BuyWithETH(&_QwidSale.TransactOpts, qwid, minQwd, voucher)
}

// BuyWithETH is a paid mutator transaction binding the contract method 0xc3285a78.
//
// Solidity: function buyWithETH(bytes20 qwid, uint64 minQwd, bytes voucher) payable returns(uint256 id)
func (_QwidSale *QwidSaleTransactorSession) BuyWithETH(qwid [20]byte, minQwd uint64, voucher []byte) (*types.Transaction, error) {
	return _QwidSale.Contract.BuyWithETH(&_QwidSale.TransactOpts, qwid, minQwd, voucher)
}

// BuyWithUSDC is a paid mutator transaction binding the contract method 0x1fff7b62.
//
// Solidity: function buyWithUSDC(bytes20 qwid, uint256 usdcAmount, uint64 minQwd, bytes voucher) returns(uint256 id)
func (_QwidSale *QwidSaleTransactor) BuyWithUSDC(opts *bind.TransactOpts, qwid [20]byte, usdcAmount *big.Int, minQwd uint64, voucher []byte) (*types.Transaction, error) {
	return _QwidSale.contract.Transact(opts, "buyWithUSDC", qwid, usdcAmount, minQwd, voucher)
}

// BuyWithUSDC is a paid mutator transaction binding the contract method 0x1fff7b62.
//
// Solidity: function buyWithUSDC(bytes20 qwid, uint256 usdcAmount, uint64 minQwd, bytes voucher) returns(uint256 id)
func (_QwidSale *QwidSaleSession) BuyWithUSDC(qwid [20]byte, usdcAmount *big.Int, minQwd uint64, voucher []byte) (*types.Transaction, error) {
	return _QwidSale.Contract.BuyWithUSDC(&_QwidSale.TransactOpts, qwid, usdcAmount, minQwd, voucher)
}

// BuyWithUSDC is a paid mutator transaction binding the contract method 0x1fff7b62.
//
// Solidity: function buyWithUSDC(bytes20 qwid, uint256 usdcAmount, uint64 minQwd, bytes voucher) returns(uint256 id)
func (_QwidSale *QwidSaleTransactorSession) BuyWithUSDC(qwid [20]byte, usdcAmount *big.Int, minQwd uint64, voucher []byte) (*types.Transaction, error) {
	return _QwidSale.Contract.BuyWithUSDC(&_QwidSale.TransactOpts, qwid, usdcAmount, minQwd, voucher)
}

// CancelPurchase is a paid mutator transaction binding the contract method 0xc3634ddc.
//
// Solidity: function cancelPurchase(uint256 id) returns()
func (_QwidSale *QwidSaleTransactor) CancelPurchase(opts *bind.TransactOpts, id *big.Int) (*types.Transaction, error) {
	return _QwidSale.contract.Transact(opts, "cancelPurchase", id)
}

// CancelPurchase is a paid mutator transaction binding the contract method 0xc3634ddc.
//
// Solidity: function cancelPurchase(uint256 id) returns()
func (_QwidSale *QwidSaleSession) CancelPurchase(id *big.Int) (*types.Transaction, error) {
	return _QwidSale.Contract.CancelPurchase(&_QwidSale.TransactOpts, id)
}

// CancelPurchase is a paid mutator transaction binding the contract method 0xc3634ddc.
//
// Solidity: function cancelPurchase(uint256 id) returns()
func (_QwidSale *QwidSaleTransactorSession) CancelPurchase(id *big.Int) (*types.Transaction, error) {
	return _QwidSale.Contract.CancelPurchase(&_QwidSale.TransactOpts, id)
}

// CancelPurchaseTo is a paid mutator transaction binding the contract method 0xab53f3a8.
//
// Solidity: function cancelPurchaseTo(uint256 id, address recipient) returns()
func (_QwidSale *QwidSaleTransactor) CancelPurchaseTo(opts *bind.TransactOpts, id *big.Int, recipient common.Address) (*types.Transaction, error) {
	return _QwidSale.contract.Transact(opts, "cancelPurchaseTo", id, recipient)
}

// CancelPurchaseTo is a paid mutator transaction binding the contract method 0xab53f3a8.
//
// Solidity: function cancelPurchaseTo(uint256 id, address recipient) returns()
func (_QwidSale *QwidSaleSession) CancelPurchaseTo(id *big.Int, recipient common.Address) (*types.Transaction, error) {
	return _QwidSale.Contract.CancelPurchaseTo(&_QwidSale.TransactOpts, id, recipient)
}

// CancelPurchaseTo is a paid mutator transaction binding the contract method 0xab53f3a8.
//
// Solidity: function cancelPurchaseTo(uint256 id, address recipient) returns()
func (_QwidSale *QwidSaleTransactorSession) CancelPurchaseTo(id *big.Int, recipient common.Address) (*types.Transaction, error) {
	return _QwidSale.Contract.CancelPurchaseTo(&_QwidSale.TransactOpts, id, recipient)
}

// Confirm is a paid mutator transaction binding the contract method 0x75e81469.
//
// Solidity: function confirm(uint256 id, bytes32 qwidTxHash) returns()
func (_QwidSale *QwidSaleTransactor) Confirm(opts *bind.TransactOpts, id *big.Int, qwidTxHash [32]byte) (*types.Transaction, error) {
	return _QwidSale.contract.Transact(opts, "confirm", id, qwidTxHash)
}

// Confirm is a paid mutator transaction binding the contract method 0x75e81469.
//
// Solidity: function confirm(uint256 id, bytes32 qwidTxHash) returns()
func (_QwidSale *QwidSaleSession) Confirm(id *big.Int, qwidTxHash [32]byte) (*types.Transaction, error) {
	return _QwidSale.Contract.Confirm(&_QwidSale.TransactOpts, id, qwidTxHash)
}

// Confirm is a paid mutator transaction binding the contract method 0x75e81469.
//
// Solidity: function confirm(uint256 id, bytes32 qwidTxHash) returns()
func (_QwidSale *QwidSaleTransactorSession) Confirm(id *big.Int, qwidTxHash [32]byte) (*types.Transaction, error) {
	return _QwidSale.Contract.Confirm(&_QwidSale.TransactOpts, id, qwidTxHash)
}

// OwnerRefund is a paid mutator transaction binding the contract method 0xe1bf905a.
//
// Solidity: function ownerRefund(uint256 id) returns()
func (_QwidSale *QwidSaleTransactor) OwnerRefund(opts *bind.TransactOpts, id *big.Int) (*types.Transaction, error) {
	return _QwidSale.contract.Transact(opts, "ownerRefund", id)
}

// OwnerRefund is a paid mutator transaction binding the contract method 0xe1bf905a.
//
// Solidity: function ownerRefund(uint256 id) returns()
func (_QwidSale *QwidSaleSession) OwnerRefund(id *big.Int) (*types.Transaction, error) {
	return _QwidSale.Contract.OwnerRefund(&_QwidSale.TransactOpts, id)
}

// OwnerRefund is a paid mutator transaction binding the contract method 0xe1bf905a.
//
// Solidity: function ownerRefund(uint256 id) returns()
func (_QwidSale *QwidSaleTransactorSession) OwnerRefund(id *big.Int) (*types.Transaction, error) {
	return _QwidSale.Contract.OwnerRefund(&_QwidSale.TransactOpts, id)
}

// Pause is a paid mutator transaction binding the contract method 0x8456cb59.
//
// Solidity: function pause() returns()
func (_QwidSale *QwidSaleTransactor) Pause(opts *bind.TransactOpts) (*types.Transaction, error) {
	return _QwidSale.contract.Transact(opts, "pause")
}

// Pause is a paid mutator transaction binding the contract method 0x8456cb59.
//
// Solidity: function pause() returns()
func (_QwidSale *QwidSaleSession) Pause() (*types.Transaction, error) {
	return _QwidSale.Contract.Pause(&_QwidSale.TransactOpts)
}

// Pause is a paid mutator transaction binding the contract method 0x8456cb59.
//
// Solidity: function pause() returns()
func (_QwidSale *QwidSaleTransactorSession) Pause() (*types.Transaction, error) {
	return _QwidSale.Contract.Pause(&_QwidSale.TransactOpts)
}

// RecordExternalRefund is a paid mutator transaction binding the contract method 0xad30dfb0.
//
// Solidity: function recordExternalRefund(bytes32 referenceId) returns()
func (_QwidSale *QwidSaleTransactor) RecordExternalRefund(opts *bind.TransactOpts, referenceId [32]byte) (*types.Transaction, error) {
	return _QwidSale.contract.Transact(opts, "recordExternalRefund", referenceId)
}

// RecordExternalRefund is a paid mutator transaction binding the contract method 0xad30dfb0.
//
// Solidity: function recordExternalRefund(bytes32 referenceId) returns()
func (_QwidSale *QwidSaleSession) RecordExternalRefund(referenceId [32]byte) (*types.Transaction, error) {
	return _QwidSale.Contract.RecordExternalRefund(&_QwidSale.TransactOpts, referenceId)
}

// RecordExternalRefund is a paid mutator transaction binding the contract method 0xad30dfb0.
//
// Solidity: function recordExternalRefund(bytes32 referenceId) returns()
func (_QwidSale *QwidSaleTransactorSession) RecordExternalRefund(referenceId [32]byte) (*types.Transaction, error) {
	return _QwidSale.Contract.RecordExternalRefund(&_QwidSale.TransactOpts, referenceId)
}

// RecordExternalSale is a paid mutator transaction binding the contract method 0x4893f364.
//
// Solidity: function recordExternalSale(bytes32 referenceId, uint256 usd) returns()
func (_QwidSale *QwidSaleTransactor) RecordExternalSale(opts *bind.TransactOpts, referenceId [32]byte, usd *big.Int) (*types.Transaction, error) {
	return _QwidSale.contract.Transact(opts, "recordExternalSale", referenceId, usd)
}

// RecordExternalSale is a paid mutator transaction binding the contract method 0x4893f364.
//
// Solidity: function recordExternalSale(bytes32 referenceId, uint256 usd) returns()
func (_QwidSale *QwidSaleSession) RecordExternalSale(referenceId [32]byte, usd *big.Int) (*types.Transaction, error) {
	return _QwidSale.Contract.RecordExternalSale(&_QwidSale.TransactOpts, referenceId, usd)
}

// RecordExternalSale is a paid mutator transaction binding the contract method 0x4893f364.
//
// Solidity: function recordExternalSale(bytes32 referenceId, uint256 usd) returns()
func (_QwidSale *QwidSaleTransactorSession) RecordExternalSale(referenceId [32]byte, usd *big.Int) (*types.Transaction, error) {
	return _QwidSale.Contract.RecordExternalSale(&_QwidSale.TransactOpts, referenceId, usd)
}

// Refund is a paid mutator transaction binding the contract method 0x278ecde1.
//
// Solidity: function refund(uint256 id) returns()
func (_QwidSale *QwidSaleTransactor) Refund(opts *bind.TransactOpts, id *big.Int) (*types.Transaction, error) {
	return _QwidSale.contract.Transact(opts, "refund", id)
}

// Refund is a paid mutator transaction binding the contract method 0x278ecde1.
//
// Solidity: function refund(uint256 id) returns()
func (_QwidSale *QwidSaleSession) Refund(id *big.Int) (*types.Transaction, error) {
	return _QwidSale.Contract.Refund(&_QwidSale.TransactOpts, id)
}

// Refund is a paid mutator transaction binding the contract method 0x278ecde1.
//
// Solidity: function refund(uint256 id) returns()
func (_QwidSale *QwidSaleTransactorSession) Refund(id *big.Int) (*types.Transaction, error) {
	return _QwidSale.Contract.Refund(&_QwidSale.TransactOpts, id)
}

// RefundTo is a paid mutator transaction binding the contract method 0x5f7b866c.
//
// Solidity: function refundTo(uint256 id, address recipient) returns()
func (_QwidSale *QwidSaleTransactor) RefundTo(opts *bind.TransactOpts, id *big.Int, recipient common.Address) (*types.Transaction, error) {
	return _QwidSale.contract.Transact(opts, "refundTo", id, recipient)
}

// RefundTo is a paid mutator transaction binding the contract method 0x5f7b866c.
//
// Solidity: function refundTo(uint256 id, address recipient) returns()
func (_QwidSale *QwidSaleSession) RefundTo(id *big.Int, recipient common.Address) (*types.Transaction, error) {
	return _QwidSale.Contract.RefundTo(&_QwidSale.TransactOpts, id, recipient)
}

// RefundTo is a paid mutator transaction binding the contract method 0x5f7b866c.
//
// Solidity: function refundTo(uint256 id, address recipient) returns()
func (_QwidSale *QwidSaleTransactorSession) RefundTo(id *big.Int, recipient common.Address) (*types.Transaction, error) {
	return _QwidSale.Contract.RefundTo(&_QwidSale.TransactOpts, id, recipient)
}

// Reject is a paid mutator transaction binding the contract method 0xb8adaa11.
//
// Solidity: function reject(uint256 id) returns()
func (_QwidSale *QwidSaleTransactor) Reject(opts *bind.TransactOpts, id *big.Int) (*types.Transaction, error) {
	return _QwidSale.contract.Transact(opts, "reject", id)
}

// Reject is a paid mutator transaction binding the contract method 0xb8adaa11.
//
// Solidity: function reject(uint256 id) returns()
func (_QwidSale *QwidSaleSession) Reject(id *big.Int) (*types.Transaction, error) {
	return _QwidSale.Contract.Reject(&_QwidSale.TransactOpts, id)
}

// Reject is a paid mutator transaction binding the contract method 0xb8adaa11.
//
// Solidity: function reject(uint256 id) returns()
func (_QwidSale *QwidSaleTransactorSession) Reject(id *big.Int) (*types.Transaction, error) {
	return _QwidSale.Contract.Reject(&_QwidSale.TransactOpts, id)
}

// SetConfirmer is a paid mutator transaction binding the contract method 0x2f640a09.
//
// Solidity: function setConfirmer(address confirmer_) returns()
func (_QwidSale *QwidSaleTransactor) SetConfirmer(opts *bind.TransactOpts, confirmer_ common.Address) (*types.Transaction, error) {
	return _QwidSale.contract.Transact(opts, "setConfirmer", confirmer_)
}

// SetConfirmer is a paid mutator transaction binding the contract method 0x2f640a09.
//
// Solidity: function setConfirmer(address confirmer_) returns()
func (_QwidSale *QwidSaleSession) SetConfirmer(confirmer_ common.Address) (*types.Transaction, error) {
	return _QwidSale.Contract.SetConfirmer(&_QwidSale.TransactOpts, confirmer_)
}

// SetConfirmer is a paid mutator transaction binding the contract method 0x2f640a09.
//
// Solidity: function setConfirmer(address confirmer_) returns()
func (_QwidSale *QwidSaleTransactorSession) SetConfirmer(confirmer_ common.Address) (*types.Transaction, error) {
	return _QwidSale.Contract.SetConfirmer(&_QwidSale.TransactOpts, confirmer_)
}

// SetLimits is a paid mutator transaction binding the contract method 0xc4590d3f.
//
// Solidity: function setLimits(uint256 minUsd_, uint256 maxUsd_) returns()
func (_QwidSale *QwidSaleTransactor) SetLimits(opts *bind.TransactOpts, minUsd_ *big.Int, maxUsd_ *big.Int) (*types.Transaction, error) {
	return _QwidSale.contract.Transact(opts, "setLimits", minUsd_, maxUsd_)
}

// SetLimits is a paid mutator transaction binding the contract method 0xc4590d3f.
//
// Solidity: function setLimits(uint256 minUsd_, uint256 maxUsd_) returns()
func (_QwidSale *QwidSaleSession) SetLimits(minUsd_ *big.Int, maxUsd_ *big.Int) (*types.Transaction, error) {
	return _QwidSale.Contract.SetLimits(&_QwidSale.TransactOpts, minUsd_, maxUsd_)
}

// SetLimits is a paid mutator transaction binding the contract method 0xc4590d3f.
//
// Solidity: function setLimits(uint256 minUsd_, uint256 maxUsd_) returns()
func (_QwidSale *QwidSaleTransactorSession) SetLimits(minUsd_ *big.Int, maxUsd_ *big.Int) (*types.Transaction, error) {
	return _QwidSale.Contract.SetLimits(&_QwidSale.TransactOpts, minUsd_, maxUsd_)
}

// SetMaxFeedAge is a paid mutator transaction binding the contract method 0x3b2fb8c5.
//
// Solidity: function setMaxFeedAge(uint256 age) returns()
func (_QwidSale *QwidSaleTransactor) SetMaxFeedAge(opts *bind.TransactOpts, age *big.Int) (*types.Transaction, error) {
	return _QwidSale.contract.Transact(opts, "setMaxFeedAge", age)
}

// SetMaxFeedAge is a paid mutator transaction binding the contract method 0x3b2fb8c5.
//
// Solidity: function setMaxFeedAge(uint256 age) returns()
func (_QwidSale *QwidSaleSession) SetMaxFeedAge(age *big.Int) (*types.Transaction, error) {
	return _QwidSale.Contract.SetMaxFeedAge(&_QwidSale.TransactOpts, age)
}

// SetMaxFeedAge is a paid mutator transaction binding the contract method 0x3b2fb8c5.
//
// Solidity: function setMaxFeedAge(uint256 age) returns()
func (_QwidSale *QwidSaleTransactorSession) SetMaxFeedAge(age *big.Int) (*types.Transaction, error) {
	return _QwidSale.Contract.SetMaxFeedAge(&_QwidSale.TransactOpts, age)
}

// SetPerAddressCapUsd is a paid mutator transaction binding the contract method 0x66a38fad.
//
// Solidity: function setPerAddressCapUsd(uint256 cap) returns()
func (_QwidSale *QwidSaleTransactor) SetPerAddressCapUsd(opts *bind.TransactOpts, cap *big.Int) (*types.Transaction, error) {
	return _QwidSale.contract.Transact(opts, "setPerAddressCapUsd", cap)
}

// SetPerAddressCapUsd is a paid mutator transaction binding the contract method 0x66a38fad.
//
// Solidity: function setPerAddressCapUsd(uint256 cap) returns()
func (_QwidSale *QwidSaleSession) SetPerAddressCapUsd(cap *big.Int) (*types.Transaction, error) {
	return _QwidSale.Contract.SetPerAddressCapUsd(&_QwidSale.TransactOpts, cap)
}

// SetPerAddressCapUsd is a paid mutator transaction binding the contract method 0x66a38fad.
//
// Solidity: function setPerAddressCapUsd(uint256 cap) returns()
func (_QwidSale *QwidSaleTransactorSession) SetPerAddressCapUsd(cap *big.Int) (*types.Transaction, error) {
	return _QwidSale.Contract.SetPerAddressCapUsd(&_QwidSale.TransactOpts, cap)
}

// SetPrice is a paid mutator transaction binding the contract method 0x91b7f5ed.
//
// Solidity: function setPrice(uint256 priceUsd_) returns()
func (_QwidSale *QwidSaleTransactor) SetPrice(opts *bind.TransactOpts, priceUsd_ *big.Int) (*types.Transaction, error) {
	return _QwidSale.contract.Transact(opts, "setPrice", priceUsd_)
}

// SetPrice is a paid mutator transaction binding the contract method 0x91b7f5ed.
//
// Solidity: function setPrice(uint256 priceUsd_) returns()
func (_QwidSale *QwidSaleSession) SetPrice(priceUsd_ *big.Int) (*types.Transaction, error) {
	return _QwidSale.Contract.SetPrice(&_QwidSale.TransactOpts, priceUsd_)
}

// SetPrice is a paid mutator transaction binding the contract method 0x91b7f5ed.
//
// Solidity: function setPrice(uint256 priceUsd_) returns()
func (_QwidSale *QwidSaleTransactorSession) SetPrice(priceUsd_ *big.Int) (*types.Transaction, error) {
	return _QwidSale.Contract.SetPrice(&_QwidSale.TransactOpts, priceUsd_)
}

// SetRemainingQwd is a paid mutator transaction binding the contract method 0xc8406909.
//
// Solidity: function setRemainingQwd(uint64 remaining) returns()
func (_QwidSale *QwidSaleTransactor) SetRemainingQwd(opts *bind.TransactOpts, remaining uint64) (*types.Transaction, error) {
	return _QwidSale.contract.Transact(opts, "setRemainingQwd", remaining)
}

// SetRemainingQwd is a paid mutator transaction binding the contract method 0xc8406909.
//
// Solidity: function setRemainingQwd(uint64 remaining) returns()
func (_QwidSale *QwidSaleSession) SetRemainingQwd(remaining uint64) (*types.Transaction, error) {
	return _QwidSale.Contract.SetRemainingQwd(&_QwidSale.TransactOpts, remaining)
}

// SetRemainingQwd is a paid mutator transaction binding the contract method 0xc8406909.
//
// Solidity: function setRemainingQwd(uint64 remaining) returns()
func (_QwidSale *QwidSaleTransactorSession) SetRemainingQwd(remaining uint64) (*types.Transaction, error) {
	return _QwidSale.Contract.SetRemainingQwd(&_QwidSale.TransactOpts, remaining)
}

// SetTreasury is a paid mutator transaction binding the contract method 0xf0f44260.
//
// Solidity: function setTreasury(address treasury_) returns()
func (_QwidSale *QwidSaleTransactor) SetTreasury(opts *bind.TransactOpts, treasury_ common.Address) (*types.Transaction, error) {
	return _QwidSale.contract.Transact(opts, "setTreasury", treasury_)
}

// SetTreasury is a paid mutator transaction binding the contract method 0xf0f44260.
//
// Solidity: function setTreasury(address treasury_) returns()
func (_QwidSale *QwidSaleSession) SetTreasury(treasury_ common.Address) (*types.Transaction, error) {
	return _QwidSale.Contract.SetTreasury(&_QwidSale.TransactOpts, treasury_)
}

// SetTreasury is a paid mutator transaction binding the contract method 0xf0f44260.
//
// Solidity: function setTreasury(address treasury_) returns()
func (_QwidSale *QwidSaleTransactorSession) SetTreasury(treasury_ common.Address) (*types.Transaction, error) {
	return _QwidSale.Contract.SetTreasury(&_QwidSale.TransactOpts, treasury_)
}

// SetVoucherSigner is a paid mutator transaction binding the contract method 0xaf6e40d0.
//
// Solidity: function setVoucherSigner(address signer) returns()
func (_QwidSale *QwidSaleTransactor) SetVoucherSigner(opts *bind.TransactOpts, signer common.Address) (*types.Transaction, error) {
	return _QwidSale.contract.Transact(opts, "setVoucherSigner", signer)
}

// SetVoucherSigner is a paid mutator transaction binding the contract method 0xaf6e40d0.
//
// Solidity: function setVoucherSigner(address signer) returns()
func (_QwidSale *QwidSaleSession) SetVoucherSigner(signer common.Address) (*types.Transaction, error) {
	return _QwidSale.Contract.SetVoucherSigner(&_QwidSale.TransactOpts, signer)
}

// SetVoucherSigner is a paid mutator transaction binding the contract method 0xaf6e40d0.
//
// Solidity: function setVoucherSigner(address signer) returns()
func (_QwidSale *QwidSaleTransactorSession) SetVoucherSigner(signer common.Address) (*types.Transaction, error) {
	return _QwidSale.Contract.SetVoucherSigner(&_QwidSale.TransactOpts, signer)
}

// TransferOwnership is a paid mutator transaction binding the contract method 0xf2fde38b.
//
// Solidity: function transferOwnership(address newOwner) returns()
func (_QwidSale *QwidSaleTransactor) TransferOwnership(opts *bind.TransactOpts, newOwner common.Address) (*types.Transaction, error) {
	return _QwidSale.contract.Transact(opts, "transferOwnership", newOwner)
}

// TransferOwnership is a paid mutator transaction binding the contract method 0xf2fde38b.
//
// Solidity: function transferOwnership(address newOwner) returns()
func (_QwidSale *QwidSaleSession) TransferOwnership(newOwner common.Address) (*types.Transaction, error) {
	return _QwidSale.Contract.TransferOwnership(&_QwidSale.TransactOpts, newOwner)
}

// TransferOwnership is a paid mutator transaction binding the contract method 0xf2fde38b.
//
// Solidity: function transferOwnership(address newOwner) returns()
func (_QwidSale *QwidSaleTransactorSession) TransferOwnership(newOwner common.Address) (*types.Transaction, error) {
	return _QwidSale.Contract.TransferOwnership(&_QwidSale.TransactOpts, newOwner)
}

// Unpause is a paid mutator transaction binding the contract method 0x3f4ba83a.
//
// Solidity: function unpause() returns()
func (_QwidSale *QwidSaleTransactor) Unpause(opts *bind.TransactOpts) (*types.Transaction, error) {
	return _QwidSale.contract.Transact(opts, "unpause")
}

// Unpause is a paid mutator transaction binding the contract method 0x3f4ba83a.
//
// Solidity: function unpause() returns()
func (_QwidSale *QwidSaleSession) Unpause() (*types.Transaction, error) {
	return _QwidSale.Contract.Unpause(&_QwidSale.TransactOpts)
}

// Unpause is a paid mutator transaction binding the contract method 0x3f4ba83a.
//
// Solidity: function unpause() returns()
func (_QwidSale *QwidSaleTransactorSession) Unpause() (*types.Transaction, error) {
	return _QwidSale.Contract.Unpause(&_QwidSale.TransactOpts)
}

// QwidSaleAcceptedIterator is returned from FilterAccepted and is used to iterate over the raw logs and unpacked data for Accepted events raised by the QwidSale contract.
type QwidSaleAcceptedIterator struct {
	Event *QwidSaleAccepted // Event containing the contract specifics and raw log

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
func (it *QwidSaleAcceptedIterator) Next() bool {
	// If the iterator failed, stop iterating
	if it.fail != nil {
		return false
	}
	// If the iterator completed, deliver directly whatever's available
	if it.done {
		select {
		case log := <-it.logs:
			it.Event = new(QwidSaleAccepted)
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
		it.Event = new(QwidSaleAccepted)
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
func (it *QwidSaleAcceptedIterator) Error() error {
	return it.fail
}

// Close terminates the iteration process, releasing any pending underlying
// resources.
func (it *QwidSaleAcceptedIterator) Close() error {
	it.sub.Unsubscribe()
	return nil
}

// QwidSaleAccepted represents a Accepted event raised by the QwidSale contract.
type QwidSaleAccepted struct {
	Id  *big.Int
	Raw types.Log // Blockchain specific contextual infos
}

// FilterAccepted is a free log retrieval operation binding the contract event 0x8803fc454569835e33f189a26b5ffa0e12e0bbe753c5ecde5d0fe8c8aafb7e0f.
//
// Solidity: event Accepted(uint256 indexed id)
func (_QwidSale *QwidSaleFilterer) FilterAccepted(opts *bind.FilterOpts, id []*big.Int) (*QwidSaleAcceptedIterator, error) {

	var idRule []interface{}
	for _, idItem := range id {
		idRule = append(idRule, idItem)
	}

	logs, sub, err := _QwidSale.contract.FilterLogs(opts, "Accepted", idRule)
	if err != nil {
		return nil, err
	}
	return &QwidSaleAcceptedIterator{contract: _QwidSale.contract, event: "Accepted", logs: logs, sub: sub}, nil
}

// WatchAccepted is a free log subscription operation binding the contract event 0x8803fc454569835e33f189a26b5ffa0e12e0bbe753c5ecde5d0fe8c8aafb7e0f.
//
// Solidity: event Accepted(uint256 indexed id)
func (_QwidSale *QwidSaleFilterer) WatchAccepted(opts *bind.WatchOpts, sink chan<- *QwidSaleAccepted, id []*big.Int) (event.Subscription, error) {

	var idRule []interface{}
	for _, idItem := range id {
		idRule = append(idRule, idItem)
	}

	logs, sub, err := _QwidSale.contract.WatchLogs(opts, "Accepted", idRule)
	if err != nil {
		return nil, err
	}
	return event.NewSubscription(func(quit <-chan struct{}) error {
		defer sub.Unsubscribe()
		for {
			select {
			case log := <-logs:
				// New log arrived, parse the event and forward to the user
				event := new(QwidSaleAccepted)
				if err := _QwidSale.contract.UnpackLog(event, "Accepted", log); err != nil {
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

// ParseAccepted is a log parse operation binding the contract event 0x8803fc454569835e33f189a26b5ffa0e12e0bbe753c5ecde5d0fe8c8aafb7e0f.
//
// Solidity: event Accepted(uint256 indexed id)
func (_QwidSale *QwidSaleFilterer) ParseAccepted(log types.Log) (*QwidSaleAccepted, error) {
	event := new(QwidSaleAccepted)
	if err := _QwidSale.contract.UnpackLog(event, "Accepted", log); err != nil {
		return nil, err
	}
	event.Raw = log
	return event, nil
}

// QwidSaleConfirmedIterator is returned from FilterConfirmed and is used to iterate over the raw logs and unpacked data for Confirmed events raised by the QwidSale contract.
type QwidSaleConfirmedIterator struct {
	Event *QwidSaleConfirmed // Event containing the contract specifics and raw log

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
func (it *QwidSaleConfirmedIterator) Next() bool {
	// If the iterator failed, stop iterating
	if it.fail != nil {
		return false
	}
	// If the iterator completed, deliver directly whatever's available
	if it.done {
		select {
		case log := <-it.logs:
			it.Event = new(QwidSaleConfirmed)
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
		it.Event = new(QwidSaleConfirmed)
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
func (it *QwidSaleConfirmedIterator) Error() error {
	return it.fail
}

// Close terminates the iteration process, releasing any pending underlying
// resources.
func (it *QwidSaleConfirmedIterator) Close() error {
	it.sub.Unsubscribe()
	return nil
}

// QwidSaleConfirmed represents a Confirmed event raised by the QwidSale contract.
type QwidSaleConfirmed struct {
	Id         *big.Int
	QwidTxHash [32]byte
	Raw        types.Log // Blockchain specific contextual infos
}

// FilterConfirmed is a free log retrieval operation binding the contract event 0x36b745fb090022b881c48d215775312daa664aad4220dfc838059269e9735f17.
//
// Solidity: event Confirmed(uint256 indexed id, bytes32 qwidTxHash)
func (_QwidSale *QwidSaleFilterer) FilterConfirmed(opts *bind.FilterOpts, id []*big.Int) (*QwidSaleConfirmedIterator, error) {

	var idRule []interface{}
	for _, idItem := range id {
		idRule = append(idRule, idItem)
	}

	logs, sub, err := _QwidSale.contract.FilterLogs(opts, "Confirmed", idRule)
	if err != nil {
		return nil, err
	}
	return &QwidSaleConfirmedIterator{contract: _QwidSale.contract, event: "Confirmed", logs: logs, sub: sub}, nil
}

// WatchConfirmed is a free log subscription operation binding the contract event 0x36b745fb090022b881c48d215775312daa664aad4220dfc838059269e9735f17.
//
// Solidity: event Confirmed(uint256 indexed id, bytes32 qwidTxHash)
func (_QwidSale *QwidSaleFilterer) WatchConfirmed(opts *bind.WatchOpts, sink chan<- *QwidSaleConfirmed, id []*big.Int) (event.Subscription, error) {

	var idRule []interface{}
	for _, idItem := range id {
		idRule = append(idRule, idItem)
	}

	logs, sub, err := _QwidSale.contract.WatchLogs(opts, "Confirmed", idRule)
	if err != nil {
		return nil, err
	}
	return event.NewSubscription(func(quit <-chan struct{}) error {
		defer sub.Unsubscribe()
		for {
			select {
			case log := <-logs:
				// New log arrived, parse the event and forward to the user
				event := new(QwidSaleConfirmed)
				if err := _QwidSale.contract.UnpackLog(event, "Confirmed", log); err != nil {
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

// ParseConfirmed is a log parse operation binding the contract event 0x36b745fb090022b881c48d215775312daa664aad4220dfc838059269e9735f17.
//
// Solidity: event Confirmed(uint256 indexed id, bytes32 qwidTxHash)
func (_QwidSale *QwidSaleFilterer) ParseConfirmed(log types.Log) (*QwidSaleConfirmed, error) {
	event := new(QwidSaleConfirmed)
	if err := _QwidSale.contract.UnpackLog(event, "Confirmed", log); err != nil {
		return nil, err
	}
	event.Raw = log
	return event, nil
}

// QwidSaleEIP712DomainChangedIterator is returned from FilterEIP712DomainChanged and is used to iterate over the raw logs and unpacked data for EIP712DomainChanged events raised by the QwidSale contract.
type QwidSaleEIP712DomainChangedIterator struct {
	Event *QwidSaleEIP712DomainChanged // Event containing the contract specifics and raw log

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
func (it *QwidSaleEIP712DomainChangedIterator) Next() bool {
	// If the iterator failed, stop iterating
	if it.fail != nil {
		return false
	}
	// If the iterator completed, deliver directly whatever's available
	if it.done {
		select {
		case log := <-it.logs:
			it.Event = new(QwidSaleEIP712DomainChanged)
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
		it.Event = new(QwidSaleEIP712DomainChanged)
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
func (it *QwidSaleEIP712DomainChangedIterator) Error() error {
	return it.fail
}

// Close terminates the iteration process, releasing any pending underlying
// resources.
func (it *QwidSaleEIP712DomainChangedIterator) Close() error {
	it.sub.Unsubscribe()
	return nil
}

// QwidSaleEIP712DomainChanged represents a EIP712DomainChanged event raised by the QwidSale contract.
type QwidSaleEIP712DomainChanged struct {
	Raw types.Log // Blockchain specific contextual infos
}

// FilterEIP712DomainChanged is a free log retrieval operation binding the contract event 0x0a6387c9ea3628b88a633bb4f3b151770f70085117a15f9bf3787cda53f13d31.
//
// Solidity: event EIP712DomainChanged()
func (_QwidSale *QwidSaleFilterer) FilterEIP712DomainChanged(opts *bind.FilterOpts) (*QwidSaleEIP712DomainChangedIterator, error) {

	logs, sub, err := _QwidSale.contract.FilterLogs(opts, "EIP712DomainChanged")
	if err != nil {
		return nil, err
	}
	return &QwidSaleEIP712DomainChangedIterator{contract: _QwidSale.contract, event: "EIP712DomainChanged", logs: logs, sub: sub}, nil
}

// WatchEIP712DomainChanged is a free log subscription operation binding the contract event 0x0a6387c9ea3628b88a633bb4f3b151770f70085117a15f9bf3787cda53f13d31.
//
// Solidity: event EIP712DomainChanged()
func (_QwidSale *QwidSaleFilterer) WatchEIP712DomainChanged(opts *bind.WatchOpts, sink chan<- *QwidSaleEIP712DomainChanged) (event.Subscription, error) {

	logs, sub, err := _QwidSale.contract.WatchLogs(opts, "EIP712DomainChanged")
	if err != nil {
		return nil, err
	}
	return event.NewSubscription(func(quit <-chan struct{}) error {
		defer sub.Unsubscribe()
		for {
			select {
			case log := <-logs:
				// New log arrived, parse the event and forward to the user
				event := new(QwidSaleEIP712DomainChanged)
				if err := _QwidSale.contract.UnpackLog(event, "EIP712DomainChanged", log); err != nil {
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

// ParseEIP712DomainChanged is a log parse operation binding the contract event 0x0a6387c9ea3628b88a633bb4f3b151770f70085117a15f9bf3787cda53f13d31.
//
// Solidity: event EIP712DomainChanged()
func (_QwidSale *QwidSaleFilterer) ParseEIP712DomainChanged(log types.Log) (*QwidSaleEIP712DomainChanged, error) {
	event := new(QwidSaleEIP712DomainChanged)
	if err := _QwidSale.contract.UnpackLog(event, "EIP712DomainChanged", log); err != nil {
		return nil, err
	}
	event.Raw = log
	return event, nil
}

// QwidSaleExternalSaleRecordedIterator is returned from FilterExternalSaleRecorded and is used to iterate over the raw logs and unpacked data for ExternalSaleRecorded events raised by the QwidSale contract.
type QwidSaleExternalSaleRecordedIterator struct {
	Event *QwidSaleExternalSaleRecorded // Event containing the contract specifics and raw log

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
func (it *QwidSaleExternalSaleRecordedIterator) Next() bool {
	// If the iterator failed, stop iterating
	if it.fail != nil {
		return false
	}
	// If the iterator completed, deliver directly whatever's available
	if it.done {
		select {
		case log := <-it.logs:
			it.Event = new(QwidSaleExternalSaleRecorded)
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
		it.Event = new(QwidSaleExternalSaleRecorded)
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
func (it *QwidSaleExternalSaleRecordedIterator) Error() error {
	return it.fail
}

// Close terminates the iteration process, releasing any pending underlying
// resources.
func (it *QwidSaleExternalSaleRecordedIterator) Close() error {
	it.sub.Unsubscribe()
	return nil
}

// QwidSaleExternalSaleRecorded represents a ExternalSaleRecorded event raised by the QwidSale contract.
type QwidSaleExternalSaleRecorded struct {
	ReferenceId [32]byte
	Usd         *big.Int
	Raw         types.Log // Blockchain specific contextual infos
}

// FilterExternalSaleRecorded is a free log retrieval operation binding the contract event 0xad5a4b91fe1560dfc7117101e4f838645a57a37091c2fc09f2fab20e03ffa74b.
//
// Solidity: event ExternalSaleRecorded(bytes32 indexed referenceId, uint256 usd)
func (_QwidSale *QwidSaleFilterer) FilterExternalSaleRecorded(opts *bind.FilterOpts, referenceId [][32]byte) (*QwidSaleExternalSaleRecordedIterator, error) {

	var referenceIdRule []interface{}
	for _, referenceIdItem := range referenceId {
		referenceIdRule = append(referenceIdRule, referenceIdItem)
	}

	logs, sub, err := _QwidSale.contract.FilterLogs(opts, "ExternalSaleRecorded", referenceIdRule)
	if err != nil {
		return nil, err
	}
	return &QwidSaleExternalSaleRecordedIterator{contract: _QwidSale.contract, event: "ExternalSaleRecorded", logs: logs, sub: sub}, nil
}

// WatchExternalSaleRecorded is a free log subscription operation binding the contract event 0xad5a4b91fe1560dfc7117101e4f838645a57a37091c2fc09f2fab20e03ffa74b.
//
// Solidity: event ExternalSaleRecorded(bytes32 indexed referenceId, uint256 usd)
func (_QwidSale *QwidSaleFilterer) WatchExternalSaleRecorded(opts *bind.WatchOpts, sink chan<- *QwidSaleExternalSaleRecorded, referenceId [][32]byte) (event.Subscription, error) {

	var referenceIdRule []interface{}
	for _, referenceIdItem := range referenceId {
		referenceIdRule = append(referenceIdRule, referenceIdItem)
	}

	logs, sub, err := _QwidSale.contract.WatchLogs(opts, "ExternalSaleRecorded", referenceIdRule)
	if err != nil {
		return nil, err
	}
	return event.NewSubscription(func(quit <-chan struct{}) error {
		defer sub.Unsubscribe()
		for {
			select {
			case log := <-logs:
				// New log arrived, parse the event and forward to the user
				event := new(QwidSaleExternalSaleRecorded)
				if err := _QwidSale.contract.UnpackLog(event, "ExternalSaleRecorded", log); err != nil {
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

// ParseExternalSaleRecorded is a log parse operation binding the contract event 0xad5a4b91fe1560dfc7117101e4f838645a57a37091c2fc09f2fab20e03ffa74b.
//
// Solidity: event ExternalSaleRecorded(bytes32 indexed referenceId, uint256 usd)
func (_QwidSale *QwidSaleFilterer) ParseExternalSaleRecorded(log types.Log) (*QwidSaleExternalSaleRecorded, error) {
	event := new(QwidSaleExternalSaleRecorded)
	if err := _QwidSale.contract.UnpackLog(event, "ExternalSaleRecorded", log); err != nil {
		return nil, err
	}
	event.Raw = log
	return event, nil
}

// QwidSaleExternalSaleRefundedIterator is returned from FilterExternalSaleRefunded and is used to iterate over the raw logs and unpacked data for ExternalSaleRefunded events raised by the QwidSale contract.
type QwidSaleExternalSaleRefundedIterator struct {
	Event *QwidSaleExternalSaleRefunded // Event containing the contract specifics and raw log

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
func (it *QwidSaleExternalSaleRefundedIterator) Next() bool {
	// If the iterator failed, stop iterating
	if it.fail != nil {
		return false
	}
	// If the iterator completed, deliver directly whatever's available
	if it.done {
		select {
		case log := <-it.logs:
			it.Event = new(QwidSaleExternalSaleRefunded)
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
		it.Event = new(QwidSaleExternalSaleRefunded)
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
func (it *QwidSaleExternalSaleRefundedIterator) Error() error {
	return it.fail
}

// Close terminates the iteration process, releasing any pending underlying
// resources.
func (it *QwidSaleExternalSaleRefundedIterator) Close() error {
	it.sub.Unsubscribe()
	return nil
}

// QwidSaleExternalSaleRefunded represents a ExternalSaleRefunded event raised by the QwidSale contract.
type QwidSaleExternalSaleRefunded struct {
	ReferenceId [32]byte
	Usd         *big.Int
	Raw         types.Log // Blockchain specific contextual infos
}

// FilterExternalSaleRefunded is a free log retrieval operation binding the contract event 0x242142f1ce2976337f8e02733ea646f1a3c5b11b5d83c59193ae25ecb69eb9ca.
//
// Solidity: event ExternalSaleRefunded(bytes32 indexed referenceId, uint256 usd)
func (_QwidSale *QwidSaleFilterer) FilterExternalSaleRefunded(opts *bind.FilterOpts, referenceId [][32]byte) (*QwidSaleExternalSaleRefundedIterator, error) {

	var referenceIdRule []interface{}
	for _, referenceIdItem := range referenceId {
		referenceIdRule = append(referenceIdRule, referenceIdItem)
	}

	logs, sub, err := _QwidSale.contract.FilterLogs(opts, "ExternalSaleRefunded", referenceIdRule)
	if err != nil {
		return nil, err
	}
	return &QwidSaleExternalSaleRefundedIterator{contract: _QwidSale.contract, event: "ExternalSaleRefunded", logs: logs, sub: sub}, nil
}

// WatchExternalSaleRefunded is a free log subscription operation binding the contract event 0x242142f1ce2976337f8e02733ea646f1a3c5b11b5d83c59193ae25ecb69eb9ca.
//
// Solidity: event ExternalSaleRefunded(bytes32 indexed referenceId, uint256 usd)
func (_QwidSale *QwidSaleFilterer) WatchExternalSaleRefunded(opts *bind.WatchOpts, sink chan<- *QwidSaleExternalSaleRefunded, referenceId [][32]byte) (event.Subscription, error) {

	var referenceIdRule []interface{}
	for _, referenceIdItem := range referenceId {
		referenceIdRule = append(referenceIdRule, referenceIdItem)
	}

	logs, sub, err := _QwidSale.contract.WatchLogs(opts, "ExternalSaleRefunded", referenceIdRule)
	if err != nil {
		return nil, err
	}
	return event.NewSubscription(func(quit <-chan struct{}) error {
		defer sub.Unsubscribe()
		for {
			select {
			case log := <-logs:
				// New log arrived, parse the event and forward to the user
				event := new(QwidSaleExternalSaleRefunded)
				if err := _QwidSale.contract.UnpackLog(event, "ExternalSaleRefunded", log); err != nil {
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

// ParseExternalSaleRefunded is a log parse operation binding the contract event 0x242142f1ce2976337f8e02733ea646f1a3c5b11b5d83c59193ae25ecb69eb9ca.
//
// Solidity: event ExternalSaleRefunded(bytes32 indexed referenceId, uint256 usd)
func (_QwidSale *QwidSaleFilterer) ParseExternalSaleRefunded(log types.Log) (*QwidSaleExternalSaleRefunded, error) {
	event := new(QwidSaleExternalSaleRefunded)
	if err := _QwidSale.contract.UnpackLog(event, "ExternalSaleRefunded", log); err != nil {
		return nil, err
	}
	event.Raw = log
	return event, nil
}

// QwidSaleOwnershipTransferStartedIterator is returned from FilterOwnershipTransferStarted and is used to iterate over the raw logs and unpacked data for OwnershipTransferStarted events raised by the QwidSale contract.
type QwidSaleOwnershipTransferStartedIterator struct {
	Event *QwidSaleOwnershipTransferStarted // Event containing the contract specifics and raw log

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
func (it *QwidSaleOwnershipTransferStartedIterator) Next() bool {
	// If the iterator failed, stop iterating
	if it.fail != nil {
		return false
	}
	// If the iterator completed, deliver directly whatever's available
	if it.done {
		select {
		case log := <-it.logs:
			it.Event = new(QwidSaleOwnershipTransferStarted)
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
		it.Event = new(QwidSaleOwnershipTransferStarted)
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
func (it *QwidSaleOwnershipTransferStartedIterator) Error() error {
	return it.fail
}

// Close terminates the iteration process, releasing any pending underlying
// resources.
func (it *QwidSaleOwnershipTransferStartedIterator) Close() error {
	it.sub.Unsubscribe()
	return nil
}

// QwidSaleOwnershipTransferStarted represents a OwnershipTransferStarted event raised by the QwidSale contract.
type QwidSaleOwnershipTransferStarted struct {
	PreviousOwner common.Address
	NewOwner      common.Address
	Raw           types.Log // Blockchain specific contextual infos
}

// FilterOwnershipTransferStarted is a free log retrieval operation binding the contract event 0x38d16b8cac22d99fc7c124b9cd0de2d3fa1faef420bfe791d8c362d765e22700.
//
// Solidity: event OwnershipTransferStarted(address indexed previousOwner, address indexed newOwner)
func (_QwidSale *QwidSaleFilterer) FilterOwnershipTransferStarted(opts *bind.FilterOpts, previousOwner []common.Address, newOwner []common.Address) (*QwidSaleOwnershipTransferStartedIterator, error) {

	var previousOwnerRule []interface{}
	for _, previousOwnerItem := range previousOwner {
		previousOwnerRule = append(previousOwnerRule, previousOwnerItem)
	}
	var newOwnerRule []interface{}
	for _, newOwnerItem := range newOwner {
		newOwnerRule = append(newOwnerRule, newOwnerItem)
	}

	logs, sub, err := _QwidSale.contract.FilterLogs(opts, "OwnershipTransferStarted", previousOwnerRule, newOwnerRule)
	if err != nil {
		return nil, err
	}
	return &QwidSaleOwnershipTransferStartedIterator{contract: _QwidSale.contract, event: "OwnershipTransferStarted", logs: logs, sub: sub}, nil
}

// WatchOwnershipTransferStarted is a free log subscription operation binding the contract event 0x38d16b8cac22d99fc7c124b9cd0de2d3fa1faef420bfe791d8c362d765e22700.
//
// Solidity: event OwnershipTransferStarted(address indexed previousOwner, address indexed newOwner)
func (_QwidSale *QwidSaleFilterer) WatchOwnershipTransferStarted(opts *bind.WatchOpts, sink chan<- *QwidSaleOwnershipTransferStarted, previousOwner []common.Address, newOwner []common.Address) (event.Subscription, error) {

	var previousOwnerRule []interface{}
	for _, previousOwnerItem := range previousOwner {
		previousOwnerRule = append(previousOwnerRule, previousOwnerItem)
	}
	var newOwnerRule []interface{}
	for _, newOwnerItem := range newOwner {
		newOwnerRule = append(newOwnerRule, newOwnerItem)
	}

	logs, sub, err := _QwidSale.contract.WatchLogs(opts, "OwnershipTransferStarted", previousOwnerRule, newOwnerRule)
	if err != nil {
		return nil, err
	}
	return event.NewSubscription(func(quit <-chan struct{}) error {
		defer sub.Unsubscribe()
		for {
			select {
			case log := <-logs:
				// New log arrived, parse the event and forward to the user
				event := new(QwidSaleOwnershipTransferStarted)
				if err := _QwidSale.contract.UnpackLog(event, "OwnershipTransferStarted", log); err != nil {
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

// ParseOwnershipTransferStarted is a log parse operation binding the contract event 0x38d16b8cac22d99fc7c124b9cd0de2d3fa1faef420bfe791d8c362d765e22700.
//
// Solidity: event OwnershipTransferStarted(address indexed previousOwner, address indexed newOwner)
func (_QwidSale *QwidSaleFilterer) ParseOwnershipTransferStarted(log types.Log) (*QwidSaleOwnershipTransferStarted, error) {
	event := new(QwidSaleOwnershipTransferStarted)
	if err := _QwidSale.contract.UnpackLog(event, "OwnershipTransferStarted", log); err != nil {
		return nil, err
	}
	event.Raw = log
	return event, nil
}

// QwidSaleOwnershipTransferredIterator is returned from FilterOwnershipTransferred and is used to iterate over the raw logs and unpacked data for OwnershipTransferred events raised by the QwidSale contract.
type QwidSaleOwnershipTransferredIterator struct {
	Event *QwidSaleOwnershipTransferred // Event containing the contract specifics and raw log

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
func (it *QwidSaleOwnershipTransferredIterator) Next() bool {
	// If the iterator failed, stop iterating
	if it.fail != nil {
		return false
	}
	// If the iterator completed, deliver directly whatever's available
	if it.done {
		select {
		case log := <-it.logs:
			it.Event = new(QwidSaleOwnershipTransferred)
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
		it.Event = new(QwidSaleOwnershipTransferred)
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
func (it *QwidSaleOwnershipTransferredIterator) Error() error {
	return it.fail
}

// Close terminates the iteration process, releasing any pending underlying
// resources.
func (it *QwidSaleOwnershipTransferredIterator) Close() error {
	it.sub.Unsubscribe()
	return nil
}

// QwidSaleOwnershipTransferred represents a OwnershipTransferred event raised by the QwidSale contract.
type QwidSaleOwnershipTransferred struct {
	PreviousOwner common.Address
	NewOwner      common.Address
	Raw           types.Log // Blockchain specific contextual infos
}

// FilterOwnershipTransferred is a free log retrieval operation binding the contract event 0x8be0079c531659141344cd1fd0a4f28419497f9722a3daafe3b4186f6b6457e0.
//
// Solidity: event OwnershipTransferred(address indexed previousOwner, address indexed newOwner)
func (_QwidSale *QwidSaleFilterer) FilterOwnershipTransferred(opts *bind.FilterOpts, previousOwner []common.Address, newOwner []common.Address) (*QwidSaleOwnershipTransferredIterator, error) {

	var previousOwnerRule []interface{}
	for _, previousOwnerItem := range previousOwner {
		previousOwnerRule = append(previousOwnerRule, previousOwnerItem)
	}
	var newOwnerRule []interface{}
	for _, newOwnerItem := range newOwner {
		newOwnerRule = append(newOwnerRule, newOwnerItem)
	}

	logs, sub, err := _QwidSale.contract.FilterLogs(opts, "OwnershipTransferred", previousOwnerRule, newOwnerRule)
	if err != nil {
		return nil, err
	}
	return &QwidSaleOwnershipTransferredIterator{contract: _QwidSale.contract, event: "OwnershipTransferred", logs: logs, sub: sub}, nil
}

// WatchOwnershipTransferred is a free log subscription operation binding the contract event 0x8be0079c531659141344cd1fd0a4f28419497f9722a3daafe3b4186f6b6457e0.
//
// Solidity: event OwnershipTransferred(address indexed previousOwner, address indexed newOwner)
func (_QwidSale *QwidSaleFilterer) WatchOwnershipTransferred(opts *bind.WatchOpts, sink chan<- *QwidSaleOwnershipTransferred, previousOwner []common.Address, newOwner []common.Address) (event.Subscription, error) {

	var previousOwnerRule []interface{}
	for _, previousOwnerItem := range previousOwner {
		previousOwnerRule = append(previousOwnerRule, previousOwnerItem)
	}
	var newOwnerRule []interface{}
	for _, newOwnerItem := range newOwner {
		newOwnerRule = append(newOwnerRule, newOwnerItem)
	}

	logs, sub, err := _QwidSale.contract.WatchLogs(opts, "OwnershipTransferred", previousOwnerRule, newOwnerRule)
	if err != nil {
		return nil, err
	}
	return event.NewSubscription(func(quit <-chan struct{}) error {
		defer sub.Unsubscribe()
		for {
			select {
			case log := <-logs:
				// New log arrived, parse the event and forward to the user
				event := new(QwidSaleOwnershipTransferred)
				if err := _QwidSale.contract.UnpackLog(event, "OwnershipTransferred", log); err != nil {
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

// ParseOwnershipTransferred is a log parse operation binding the contract event 0x8be0079c531659141344cd1fd0a4f28419497f9722a3daafe3b4186f6b6457e0.
//
// Solidity: event OwnershipTransferred(address indexed previousOwner, address indexed newOwner)
func (_QwidSale *QwidSaleFilterer) ParseOwnershipTransferred(log types.Log) (*QwidSaleOwnershipTransferred, error) {
	event := new(QwidSaleOwnershipTransferred)
	if err := _QwidSale.contract.UnpackLog(event, "OwnershipTransferred", log); err != nil {
		return nil, err
	}
	event.Raw = log
	return event, nil
}

// QwidSalePausedIterator is returned from FilterPaused and is used to iterate over the raw logs and unpacked data for Paused events raised by the QwidSale contract.
type QwidSalePausedIterator struct {
	Event *QwidSalePaused // Event containing the contract specifics and raw log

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
func (it *QwidSalePausedIterator) Next() bool {
	// If the iterator failed, stop iterating
	if it.fail != nil {
		return false
	}
	// If the iterator completed, deliver directly whatever's available
	if it.done {
		select {
		case log := <-it.logs:
			it.Event = new(QwidSalePaused)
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
		it.Event = new(QwidSalePaused)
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
func (it *QwidSalePausedIterator) Error() error {
	return it.fail
}

// Close terminates the iteration process, releasing any pending underlying
// resources.
func (it *QwidSalePausedIterator) Close() error {
	it.sub.Unsubscribe()
	return nil
}

// QwidSalePaused represents a Paused event raised by the QwidSale contract.
type QwidSalePaused struct {
	Account common.Address
	Raw     types.Log // Blockchain specific contextual infos
}

// FilterPaused is a free log retrieval operation binding the contract event 0x62e78cea01bee320cd4e420270b5ea74000d11b0c9f74754ebdbfc544b05a258.
//
// Solidity: event Paused(address account)
func (_QwidSale *QwidSaleFilterer) FilterPaused(opts *bind.FilterOpts) (*QwidSalePausedIterator, error) {

	logs, sub, err := _QwidSale.contract.FilterLogs(opts, "Paused")
	if err != nil {
		return nil, err
	}
	return &QwidSalePausedIterator{contract: _QwidSale.contract, event: "Paused", logs: logs, sub: sub}, nil
}

// WatchPaused is a free log subscription operation binding the contract event 0x62e78cea01bee320cd4e420270b5ea74000d11b0c9f74754ebdbfc544b05a258.
//
// Solidity: event Paused(address account)
func (_QwidSale *QwidSaleFilterer) WatchPaused(opts *bind.WatchOpts, sink chan<- *QwidSalePaused) (event.Subscription, error) {

	logs, sub, err := _QwidSale.contract.WatchLogs(opts, "Paused")
	if err != nil {
		return nil, err
	}
	return event.NewSubscription(func(quit <-chan struct{}) error {
		defer sub.Unsubscribe()
		for {
			select {
			case log := <-logs:
				// New log arrived, parse the event and forward to the user
				event := new(QwidSalePaused)
				if err := _QwidSale.contract.UnpackLog(event, "Paused", log); err != nil {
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

// ParsePaused is a log parse operation binding the contract event 0x62e78cea01bee320cd4e420270b5ea74000d11b0c9f74754ebdbfc544b05a258.
//
// Solidity: event Paused(address account)
func (_QwidSale *QwidSaleFilterer) ParsePaused(log types.Log) (*QwidSalePaused, error) {
	event := new(QwidSalePaused)
	if err := _QwidSale.contract.UnpackLog(event, "Paused", log); err != nil {
		return nil, err
	}
	event.Raw = log
	return event, nil
}

// QwidSalePurchasedIterator is returned from FilterPurchased and is used to iterate over the raw logs and unpacked data for Purchased events raised by the QwidSale contract.
type QwidSalePurchasedIterator struct {
	Event *QwidSalePurchased // Event containing the contract specifics and raw log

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
func (it *QwidSalePurchasedIterator) Next() bool {
	// If the iterator failed, stop iterating
	if it.fail != nil {
		return false
	}
	// If the iterator completed, deliver directly whatever's available
	if it.done {
		select {
		case log := <-it.logs:
			it.Event = new(QwidSalePurchased)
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
		it.Event = new(QwidSalePurchased)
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
func (it *QwidSalePurchasedIterator) Error() error {
	return it.fail
}

// Close terminates the iteration process, releasing any pending underlying
// resources.
func (it *QwidSalePurchasedIterator) Close() error {
	it.sub.Unsubscribe()
	return nil
}

// QwidSalePurchased represents a Purchased event raised by the QwidSale contract.
type QwidSalePurchased struct {
	Id         *big.Int
	Buyer      common.Address
	Qwid       [20]byte
	Asset      uint8
	AmountPaid *big.Int
	QwdAmount  uint64
	Raw        types.Log // Blockchain specific contextual infos
}

// FilterPurchased is a free log retrieval operation binding the contract event 0x97212f4e24bd29ce596f32752c9c4f8d99676fe91b2c3264989bea554bc503eb.
//
// Solidity: event Purchased(uint256 indexed id, address indexed buyer, bytes20 qwid, uint8 asset, uint256 amountPaid, uint64 qwdAmount)
func (_QwidSale *QwidSaleFilterer) FilterPurchased(opts *bind.FilterOpts, id []*big.Int, buyer []common.Address) (*QwidSalePurchasedIterator, error) {

	var idRule []interface{}
	for _, idItem := range id {
		idRule = append(idRule, idItem)
	}
	var buyerRule []interface{}
	for _, buyerItem := range buyer {
		buyerRule = append(buyerRule, buyerItem)
	}

	logs, sub, err := _QwidSale.contract.FilterLogs(opts, "Purchased", idRule, buyerRule)
	if err != nil {
		return nil, err
	}
	return &QwidSalePurchasedIterator{contract: _QwidSale.contract, event: "Purchased", logs: logs, sub: sub}, nil
}

// WatchPurchased is a free log subscription operation binding the contract event 0x97212f4e24bd29ce596f32752c9c4f8d99676fe91b2c3264989bea554bc503eb.
//
// Solidity: event Purchased(uint256 indexed id, address indexed buyer, bytes20 qwid, uint8 asset, uint256 amountPaid, uint64 qwdAmount)
func (_QwidSale *QwidSaleFilterer) WatchPurchased(opts *bind.WatchOpts, sink chan<- *QwidSalePurchased, id []*big.Int, buyer []common.Address) (event.Subscription, error) {

	var idRule []interface{}
	for _, idItem := range id {
		idRule = append(idRule, idItem)
	}
	var buyerRule []interface{}
	for _, buyerItem := range buyer {
		buyerRule = append(buyerRule, buyerItem)
	}

	logs, sub, err := _QwidSale.contract.WatchLogs(opts, "Purchased", idRule, buyerRule)
	if err != nil {
		return nil, err
	}
	return event.NewSubscription(func(quit <-chan struct{}) error {
		defer sub.Unsubscribe()
		for {
			select {
			case log := <-logs:
				// New log arrived, parse the event and forward to the user
				event := new(QwidSalePurchased)
				if err := _QwidSale.contract.UnpackLog(event, "Purchased", log); err != nil {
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

// ParsePurchased is a log parse operation binding the contract event 0x97212f4e24bd29ce596f32752c9c4f8d99676fe91b2c3264989bea554bc503eb.
//
// Solidity: event Purchased(uint256 indexed id, address indexed buyer, bytes20 qwid, uint8 asset, uint256 amountPaid, uint64 qwdAmount)
func (_QwidSale *QwidSaleFilterer) ParsePurchased(log types.Log) (*QwidSalePurchased, error) {
	event := new(QwidSalePurchased)
	if err := _QwidSale.contract.UnpackLog(event, "Purchased", log); err != nil {
		return nil, err
	}
	event.Raw = log
	return event, nil
}

// QwidSaleRefundedIterator is returned from FilterRefunded and is used to iterate over the raw logs and unpacked data for Refunded events raised by the QwidSale contract.
type QwidSaleRefundedIterator struct {
	Event *QwidSaleRefunded // Event containing the contract specifics and raw log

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
func (it *QwidSaleRefundedIterator) Next() bool {
	// If the iterator failed, stop iterating
	if it.fail != nil {
		return false
	}
	// If the iterator completed, deliver directly whatever's available
	if it.done {
		select {
		case log := <-it.logs:
			it.Event = new(QwidSaleRefunded)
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
		it.Event = new(QwidSaleRefunded)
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
func (it *QwidSaleRefundedIterator) Error() error {
	return it.fail
}

// Close terminates the iteration process, releasing any pending underlying
// resources.
func (it *QwidSaleRefundedIterator) Close() error {
	it.sub.Unsubscribe()
	return nil
}

// QwidSaleRefunded represents a Refunded event raised by the QwidSale contract.
type QwidSaleRefunded struct {
	Id  *big.Int
	By  common.Address
	Raw types.Log // Blockchain specific contextual infos
}

// FilterRefunded is a free log retrieval operation binding the contract event 0x16e7a7a8fd7c51d6b4d059d6d7eea946bff398eee64dd1894af645edd23d502b.
//
// Solidity: event Refunded(uint256 indexed id, address indexed by)
func (_QwidSale *QwidSaleFilterer) FilterRefunded(opts *bind.FilterOpts, id []*big.Int, by []common.Address) (*QwidSaleRefundedIterator, error) {

	var idRule []interface{}
	for _, idItem := range id {
		idRule = append(idRule, idItem)
	}
	var byRule []interface{}
	for _, byItem := range by {
		byRule = append(byRule, byItem)
	}

	logs, sub, err := _QwidSale.contract.FilterLogs(opts, "Refunded", idRule, byRule)
	if err != nil {
		return nil, err
	}
	return &QwidSaleRefundedIterator{contract: _QwidSale.contract, event: "Refunded", logs: logs, sub: sub}, nil
}

// WatchRefunded is a free log subscription operation binding the contract event 0x16e7a7a8fd7c51d6b4d059d6d7eea946bff398eee64dd1894af645edd23d502b.
//
// Solidity: event Refunded(uint256 indexed id, address indexed by)
func (_QwidSale *QwidSaleFilterer) WatchRefunded(opts *bind.WatchOpts, sink chan<- *QwidSaleRefunded, id []*big.Int, by []common.Address) (event.Subscription, error) {

	var idRule []interface{}
	for _, idItem := range id {
		idRule = append(idRule, idItem)
	}
	var byRule []interface{}
	for _, byItem := range by {
		byRule = append(byRule, byItem)
	}

	logs, sub, err := _QwidSale.contract.WatchLogs(opts, "Refunded", idRule, byRule)
	if err != nil {
		return nil, err
	}
	return event.NewSubscription(func(quit <-chan struct{}) error {
		defer sub.Unsubscribe()
		for {
			select {
			case log := <-logs:
				// New log arrived, parse the event and forward to the user
				event := new(QwidSaleRefunded)
				if err := _QwidSale.contract.UnpackLog(event, "Refunded", log); err != nil {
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

// ParseRefunded is a log parse operation binding the contract event 0x16e7a7a8fd7c51d6b4d059d6d7eea946bff398eee64dd1894af645edd23d502b.
//
// Solidity: event Refunded(uint256 indexed id, address indexed by)
func (_QwidSale *QwidSaleFilterer) ParseRefunded(log types.Log) (*QwidSaleRefunded, error) {
	event := new(QwidSaleRefunded)
	if err := _QwidSale.contract.UnpackLog(event, "Refunded", log); err != nil {
		return nil, err
	}
	event.Raw = log
	return event, nil
}

// QwidSaleUnpausedIterator is returned from FilterUnpaused and is used to iterate over the raw logs and unpacked data for Unpaused events raised by the QwidSale contract.
type QwidSaleUnpausedIterator struct {
	Event *QwidSaleUnpaused // Event containing the contract specifics and raw log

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
func (it *QwidSaleUnpausedIterator) Next() bool {
	// If the iterator failed, stop iterating
	if it.fail != nil {
		return false
	}
	// If the iterator completed, deliver directly whatever's available
	if it.done {
		select {
		case log := <-it.logs:
			it.Event = new(QwidSaleUnpaused)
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
		it.Event = new(QwidSaleUnpaused)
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
func (it *QwidSaleUnpausedIterator) Error() error {
	return it.fail
}

// Close terminates the iteration process, releasing any pending underlying
// resources.
func (it *QwidSaleUnpausedIterator) Close() error {
	it.sub.Unsubscribe()
	return nil
}

// QwidSaleUnpaused represents a Unpaused event raised by the QwidSale contract.
type QwidSaleUnpaused struct {
	Account common.Address
	Raw     types.Log // Blockchain specific contextual infos
}

// FilterUnpaused is a free log retrieval operation binding the contract event 0x5db9ee0a495bf2e6ff9c91a7834c1ba4fdd244a5e8aa4e537bd38aeae4b073aa.
//
// Solidity: event Unpaused(address account)
func (_QwidSale *QwidSaleFilterer) FilterUnpaused(opts *bind.FilterOpts) (*QwidSaleUnpausedIterator, error) {

	logs, sub, err := _QwidSale.contract.FilterLogs(opts, "Unpaused")
	if err != nil {
		return nil, err
	}
	return &QwidSaleUnpausedIterator{contract: _QwidSale.contract, event: "Unpaused", logs: logs, sub: sub}, nil
}

// WatchUnpaused is a free log subscription operation binding the contract event 0x5db9ee0a495bf2e6ff9c91a7834c1ba4fdd244a5e8aa4e537bd38aeae4b073aa.
//
// Solidity: event Unpaused(address account)
func (_QwidSale *QwidSaleFilterer) WatchUnpaused(opts *bind.WatchOpts, sink chan<- *QwidSaleUnpaused) (event.Subscription, error) {

	logs, sub, err := _QwidSale.contract.WatchLogs(opts, "Unpaused")
	if err != nil {
		return nil, err
	}
	return event.NewSubscription(func(quit <-chan struct{}) error {
		defer sub.Unsubscribe()
		for {
			select {
			case log := <-logs:
				// New log arrived, parse the event and forward to the user
				event := new(QwidSaleUnpaused)
				if err := _QwidSale.contract.UnpackLog(event, "Unpaused", log); err != nil {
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

// ParseUnpaused is a log parse operation binding the contract event 0x5db9ee0a495bf2e6ff9c91a7834c1ba4fdd244a5e8aa4e537bd38aeae4b073aa.
//
// Solidity: event Unpaused(address account)
func (_QwidSale *QwidSaleFilterer) ParseUnpaused(log types.Log) (*QwidSaleUnpaused, error) {
	event := new(QwidSaleUnpaused)
	if err := _QwidSale.contract.UnpackLog(event, "Unpaused", log); err != nil {
		return nil, err
	}
	event.Raw = log
	return event, nil
}
