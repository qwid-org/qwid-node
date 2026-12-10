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
	ABI: "[{\"type\":\"constructor\",\"inputs\":[{\"name\":\"owner_\",\"type\":\"address\",\"internalType\":\"address\"},{\"name\":\"confirmer_\",\"type\":\"address\",\"internalType\":\"address\"},{\"name\":\"treasury_\",\"type\":\"address\",\"internalType\":\"address\"},{\"name\":\"usdc_\",\"type\":\"address\",\"internalType\":\"contractIERC20\"},{\"name\":\"ethUsdFeed_\",\"type\":\"address\",\"internalType\":\"contractAggregatorV3Interface\"},{\"name\":\"usdcUsdFeed_\",\"type\":\"address\",\"internalType\":\"contractAggregatorV3Interface\"},{\"name\":\"priceUsd_\",\"type\":\"uint256\",\"internalType\":\"uint256\"},{\"name\":\"start_\",\"type\":\"uint64\",\"internalType\":\"uint64\"},{\"name\":\"end_\",\"type\":\"uint64\",\"internalType\":\"uint64\"},{\"name\":\"bridge_\",\"type\":\"address\",\"internalType\":\"contractIQwidDeliveryBridge\"},{\"name\":\"campaignSigner\",\"type\":\"address\",\"internalType\":\"address\"},{\"name\":\"buyerCapUsd\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"stateMutability\":\"nonpayable\"},{\"type\":\"function\",\"name\":\"REFUND_TIMEOUT\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"VOUCHER_TYPEHASH\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"bytes32\",\"internalType\":\"bytes32\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"WITHDRAWAL_PERIOD\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"accept\",\"inputs\":[{\"name\":\"id\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"outputs\":[],\"stateMutability\":\"nonpayable\"},{\"type\":\"function\",\"name\":\"acceptIntent\",\"inputs\":[{\"name\":\"\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"outputs\":[{\"name\":\"\",\"type\":\"bytes32\",\"internalType\":\"bytes32\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"acceptOwnership\",\"inputs\":[],\"outputs\":[],\"stateMutability\":\"nonpayable\"},{\"type\":\"function\",\"name\":\"acceptWithIntent\",\"inputs\":[{\"name\":\"id\",\"type\":\"uint256\",\"internalType\":\"uint256\"},{\"name\":\"intent\",\"type\":\"bytes32\",\"internalType\":\"bytes32\"}],\"outputs\":[],\"stateMutability\":\"nonpayable\"},{\"type\":\"function\",\"name\":\"boughtUsd\",\"inputs\":[{\"name\":\"\",\"type\":\"address\",\"internalType\":\"address\"}],\"outputs\":[{\"name\":\"\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"buyWithETH\",\"inputs\":[{\"name\":\"qwid\",\"type\":\"bytes20\",\"internalType\":\"bytes20\"},{\"name\":\"minQwd\",\"type\":\"uint64\",\"internalType\":\"uint64\"},{\"name\":\"voucher\",\"type\":\"bytes\",\"internalType\":\"bytes\"}],\"outputs\":[{\"name\":\"id\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"stateMutability\":\"payable\"},{\"type\":\"function\",\"name\":\"buyWithUSDC\",\"inputs\":[{\"name\":\"qwid\",\"type\":\"bytes20\",\"internalType\":\"bytes20\"},{\"name\":\"usdcAmount\",\"type\":\"uint256\",\"internalType\":\"uint256\"},{\"name\":\"minQwd\",\"type\":\"uint64\",\"internalType\":\"uint64\"},{\"name\":\"voucher\",\"type\":\"bytes\",\"internalType\":\"bytes\"}],\"outputs\":[{\"name\":\"id\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"stateMutability\":\"nonpayable\"},{\"type\":\"function\",\"name\":\"campaignEnd\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"uint64\",\"internalType\":\"uint64\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"campaignStart\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"uint64\",\"internalType\":\"uint64\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"cancelPurchase\",\"inputs\":[{\"name\":\"id\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"outputs\":[],\"stateMutability\":\"nonpayable\"},{\"type\":\"function\",\"name\":\"cancelPurchaseTo\",\"inputs\":[{\"name\":\"id\",\"type\":\"uint256\",\"internalType\":\"uint256\"},{\"name\":\"recipient\",\"type\":\"address\",\"internalType\":\"addresspayable\"}],\"outputs\":[],\"stateMutability\":\"nonpayable\"},{\"type\":\"function\",\"name\":\"claimRefund\",\"inputs\":[{\"name\":\"id\",\"type\":\"uint256\",\"internalType\":\"uint256\"},{\"name\":\"recipient\",\"type\":\"address\",\"internalType\":\"address\"}],\"outputs\":[],\"stateMutability\":\"nonpayable\"},{\"type\":\"function\",\"name\":\"confirm\",\"inputs\":[{\"name\":\"id\",\"type\":\"uint256\",\"internalType\":\"uint256\"},{\"name\":\"qwidTxHash\",\"type\":\"bytes32\",\"internalType\":\"bytes32\"}],\"outputs\":[],\"stateMutability\":\"nonpayable\"},{\"type\":\"function\",\"name\":\"confirmer\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"address\",\"internalType\":\"address\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"deliveryBridge\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"address\",\"internalType\":\"contractIQwidDeliveryBridge\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"eip712Domain\",\"inputs\":[],\"outputs\":[{\"name\":\"fields\",\"type\":\"bytes1\",\"internalType\":\"bytes1\"},{\"name\":\"name\",\"type\":\"string\",\"internalType\":\"string\"},{\"name\":\"version\",\"type\":\"string\",\"internalType\":\"string\"},{\"name\":\"chainId\",\"type\":\"uint256\",\"internalType\":\"uint256\"},{\"name\":\"verifyingContract\",\"type\":\"address\",\"internalType\":\"address\"},{\"name\":\"salt\",\"type\":\"bytes32\",\"internalType\":\"bytes32\"},{\"name\":\"extensions\",\"type\":\"uint256[]\",\"internalType\":\"uint256[]\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"ethUsdFeed\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"address\",\"internalType\":\"contractAggregatorV3Interface\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"externalSaleRefunded\",\"inputs\":[{\"name\":\"\",\"type\":\"bytes32\",\"internalType\":\"bytes32\"}],\"outputs\":[{\"name\":\"\",\"type\":\"bool\",\"internalType\":\"bool\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"externalSaleUsd\",\"inputs\":[{\"name\":\"\",\"type\":\"bytes32\",\"internalType\":\"bytes32\"}],\"outputs\":[{\"name\":\"\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"hardCapUsd\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"maxFeedAge\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"maxUsd\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"minUsd\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"nextId\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"owner\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"address\",\"internalType\":\"address\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"ownerRefund\",\"inputs\":[{\"name\":\"id\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"outputs\":[],\"stateMutability\":\"nonpayable\"},{\"type\":\"function\",\"name\":\"pause\",\"inputs\":[],\"outputs\":[],\"stateMutability\":\"nonpayable\"},{\"type\":\"function\",\"name\":\"paused\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"bool\",\"internalType\":\"bool\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"payBookedRefund\",\"inputs\":[{\"name\":\"id\",\"type\":\"uint256\",\"internalType\":\"uint256\"},{\"name\":\"recipient\",\"type\":\"address\",\"internalType\":\"address\"}],\"outputs\":[],\"stateMutability\":\"nonpayable\"},{\"type\":\"function\",\"name\":\"pendingOwner\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"address\",\"internalType\":\"address\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"perAddressCapUsd\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"priceUsd\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"purchases\",\"inputs\":[{\"name\":\"id\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"outputs\":[{\"name\":\"\",\"type\":\"tuple\",\"internalType\":\"structQwidSale.Purchase\",\"components\":[{\"name\":\"buyer\",\"type\":\"address\",\"internalType\":\"address\"},{\"name\":\"qwid\",\"type\":\"bytes20\",\"internalType\":\"bytes20\"},{\"name\":\"asset\",\"type\":\"uint8\",\"internalType\":\"enumQwidSale.Asset\"},{\"name\":\"amountPaid\",\"type\":\"uint256\",\"internalType\":\"uint256\"},{\"name\":\"qwdAmount\",\"type\":\"uint64\",\"internalType\":\"uint64\"},{\"name\":\"createdAt\",\"type\":\"uint64\",\"internalType\":\"uint64\"},{\"name\":\"status\",\"type\":\"uint8\",\"internalType\":\"enumQwidSale.Status\"}]}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"quoteETH\",\"inputs\":[{\"name\":\"weiAmount\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"outputs\":[{\"name\":\"\",\"type\":\"uint64\",\"internalType\":\"uint64\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"quoteUSDC\",\"inputs\":[{\"name\":\"usdcAmount\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"outputs\":[{\"name\":\"\",\"type\":\"uint64\",\"internalType\":\"uint64\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"recordExternalRefund\",\"inputs\":[{\"name\":\"referenceId\",\"type\":\"bytes32\",\"internalType\":\"bytes32\"}],\"outputs\":[],\"stateMutability\":\"nonpayable\"},{\"type\":\"function\",\"name\":\"recordExternalSale\",\"inputs\":[{\"name\":\"referenceId\",\"type\":\"bytes32\",\"internalType\":\"bytes32\"},{\"name\":\"usd\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"outputs\":[],\"stateMutability\":\"nonpayable\"},{\"type\":\"function\",\"name\":\"refund\",\"inputs\":[{\"name\":\"id\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"outputs\":[],\"stateMutability\":\"nonpayable\"},{\"type\":\"function\",\"name\":\"refundDue\",\"inputs\":[{\"name\":\"\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"outputs\":[{\"name\":\"\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"refundTo\",\"inputs\":[{\"name\":\"id\",\"type\":\"uint256\",\"internalType\":\"uint256\"},{\"name\":\"recipient\",\"type\":\"address\",\"internalType\":\"addresspayable\"}],\"outputs\":[],\"stateMutability\":\"nonpayable\"},{\"type\":\"function\",\"name\":\"reject\",\"inputs\":[{\"name\":\"id\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"outputs\":[],\"stateMutability\":\"nonpayable\"},{\"type\":\"function\",\"name\":\"remainingQwd\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"uint64\",\"internalType\":\"uint64\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"renounceOwnership\",\"inputs\":[],\"outputs\":[],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"reservedQwd\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"uint64\",\"internalType\":\"uint64\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"setConfirmer\",\"inputs\":[{\"name\":\"confirmer_\",\"type\":\"address\",\"internalType\":\"address\"}],\"outputs\":[],\"stateMutability\":\"nonpayable\"},{\"type\":\"function\",\"name\":\"setLimits\",\"inputs\":[{\"name\":\"minUsd_\",\"type\":\"uint256\",\"internalType\":\"uint256\"},{\"name\":\"maxUsd_\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"outputs\":[],\"stateMutability\":\"nonpayable\"},{\"type\":\"function\",\"name\":\"setMaxFeedAge\",\"inputs\":[{\"name\":\"age\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"outputs\":[],\"stateMutability\":\"nonpayable\"},{\"type\":\"function\",\"name\":\"setPerAddressCapUsd\",\"inputs\":[{\"name\":\"cap\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"outputs\":[],\"stateMutability\":\"nonpayable\"},{\"type\":\"function\",\"name\":\"setPrice\",\"inputs\":[{\"name\":\"priceUsd_\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"outputs\":[],\"stateMutability\":\"nonpayable\"},{\"type\":\"function\",\"name\":\"setRemainingQwd\",\"inputs\":[{\"name\":\"remaining\",\"type\":\"uint64\",\"internalType\":\"uint64\"}],\"outputs\":[],\"stateMutability\":\"nonpayable\"},{\"type\":\"function\",\"name\":\"setTreasury\",\"inputs\":[{\"name\":\"treasury_\",\"type\":\"address\",\"internalType\":\"address\"}],\"outputs\":[],\"stateMutability\":\"nonpayable\"},{\"type\":\"function\",\"name\":\"setVoucherSigner\",\"inputs\":[{\"name\":\"signer\",\"type\":\"address\",\"internalType\":\"address\"}],\"outputs\":[],\"stateMutability\":\"nonpayable\"},{\"type\":\"function\",\"name\":\"totalRaisedUsd\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"transferOwnership\",\"inputs\":[{\"name\":\"newOwner\",\"type\":\"address\",\"internalType\":\"address\"}],\"outputs\":[],\"stateMutability\":\"nonpayable\"},{\"type\":\"function\",\"name\":\"treasury\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"address\",\"internalType\":\"address\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"unpause\",\"inputs\":[],\"outputs\":[],\"stateMutability\":\"nonpayable\"},{\"type\":\"function\",\"name\":\"usdc\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"address\",\"internalType\":\"contractIERC20\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"usdcUsdFeed\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"address\",\"internalType\":\"contractAggregatorV3Interface\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"usedQwidTx\",\"inputs\":[{\"name\":\"\",\"type\":\"bytes32\",\"internalType\":\"bytes32\"}],\"outputs\":[{\"name\":\"\",\"type\":\"bool\",\"internalType\":\"bool\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"usedVoucherNonce\",\"inputs\":[{\"name\":\"\",\"type\":\"uint256\",\"internalType\":\"uint256\"}],\"outputs\":[{\"name\":\"\",\"type\":\"bool\",\"internalType\":\"bool\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"voucherRequired\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"bool\",\"internalType\":\"bool\"}],\"stateMutability\":\"view\"},{\"type\":\"function\",\"name\":\"voucherSigner\",\"inputs\":[],\"outputs\":[{\"name\":\"\",\"type\":\"address\",\"internalType\":\"address\"}],\"stateMutability\":\"view\"},{\"type\":\"event\",\"name\":\"Accepted\",\"inputs\":[{\"name\":\"id\",\"type\":\"uint256\",\"indexed\":true,\"internalType\":\"uint256\"}],\"anonymous\":false},{\"type\":\"event\",\"name\":\"Confirmed\",\"inputs\":[{\"name\":\"id\",\"type\":\"uint256\",\"indexed\":true,\"internalType\":\"uint256\"},{\"name\":\"qwidTxHash\",\"type\":\"bytes32\",\"indexed\":false,\"internalType\":\"bytes32\"}],\"anonymous\":false},{\"type\":\"event\",\"name\":\"EIP712DomainChanged\",\"inputs\":[],\"anonymous\":false},{\"type\":\"event\",\"name\":\"ExternalSaleRecorded\",\"inputs\":[{\"name\":\"referenceId\",\"type\":\"bytes32\",\"indexed\":true,\"internalType\":\"bytes32\"},{\"name\":\"usd\",\"type\":\"uint256\",\"indexed\":false,\"internalType\":\"uint256\"}],\"anonymous\":false},{\"type\":\"event\",\"name\":\"ExternalSaleRefunded\",\"inputs\":[{\"name\":\"referenceId\",\"type\":\"bytes32\",\"indexed\":true,\"internalType\":\"bytes32\"},{\"name\":\"usd\",\"type\":\"uint256\",\"indexed\":false,\"internalType\":\"uint256\"}],\"anonymous\":false},{\"type\":\"event\",\"name\":\"OwnershipTransferStarted\",\"inputs\":[{\"name\":\"previousOwner\",\"type\":\"address\",\"indexed\":true,\"internalType\":\"address\"},{\"name\":\"newOwner\",\"type\":\"address\",\"indexed\":true,\"internalType\":\"address\"}],\"anonymous\":false},{\"type\":\"event\",\"name\":\"OwnershipTransferred\",\"inputs\":[{\"name\":\"previousOwner\",\"type\":\"address\",\"indexed\":true,\"internalType\":\"address\"},{\"name\":\"newOwner\",\"type\":\"address\",\"indexed\":true,\"internalType\":\"address\"}],\"anonymous\":false},{\"type\":\"event\",\"name\":\"Paused\",\"inputs\":[{\"name\":\"account\",\"type\":\"address\",\"indexed\":false,\"internalType\":\"address\"}],\"anonymous\":false},{\"type\":\"event\",\"name\":\"Purchased\",\"inputs\":[{\"name\":\"id\",\"type\":\"uint256\",\"indexed\":true,\"internalType\":\"uint256\"},{\"name\":\"buyer\",\"type\":\"address\",\"indexed\":true,\"internalType\":\"address\"},{\"name\":\"qwid\",\"type\":\"bytes20\",\"indexed\":false,\"internalType\":\"bytes20\"},{\"name\":\"asset\",\"type\":\"uint8\",\"indexed\":false,\"internalType\":\"enumQwidSale.Asset\"},{\"name\":\"amountPaid\",\"type\":\"uint256\",\"indexed\":false,\"internalType\":\"uint256\"},{\"name\":\"qwdAmount\",\"type\":\"uint64\",\"indexed\":false,\"internalType\":\"uint64\"}],\"anonymous\":false},{\"type\":\"event\",\"name\":\"RefundClaimed\",\"inputs\":[{\"name\":\"id\",\"type\":\"uint256\",\"indexed\":true,\"internalType\":\"uint256\"},{\"name\":\"recipient\",\"type\":\"address\",\"indexed\":true,\"internalType\":\"address\"},{\"name\":\"amount\",\"type\":\"uint256\",\"indexed\":false,\"internalType\":\"uint256\"}],\"anonymous\":false},{\"type\":\"event\",\"name\":\"Refunded\",\"inputs\":[{\"name\":\"id\",\"type\":\"uint256\",\"indexed\":true,\"internalType\":\"uint256\"},{\"name\":\"by\",\"type\":\"address\",\"indexed\":true,\"internalType\":\"address\"}],\"anonymous\":false},{\"type\":\"event\",\"name\":\"Unpaused\",\"inputs\":[{\"name\":\"account\",\"type\":\"address\",\"indexed\":false,\"internalType\":\"address\"}],\"anonymous\":false},{\"type\":\"error\",\"name\":\"BadFeedAnswer\",\"inputs\":[]},{\"type\":\"error\",\"name\":\"BadFeedDecimals\",\"inputs\":[{\"name\":\"decimals\",\"type\":\"uint8\",\"internalType\":\"uint8\"}]},{\"type\":\"error\",\"name\":\"BadStatus\",\"inputs\":[{\"name\":\"status\",\"type\":\"uint8\",\"internalType\":\"enumQwidSale.Status\"}]},{\"type\":\"error\",\"name\":\"BadVoucher\",\"inputs\":[]},{\"type\":\"error\",\"name\":\"CampaignClosed\",\"inputs\":[]},{\"type\":\"error\",\"name\":\"CapExceeded\",\"inputs\":[{\"name\":\"bought\",\"type\":\"uint256\",\"internalType\":\"uint256\"},{\"name\":\"cap\",\"type\":\"uint256\",\"internalType\":\"uint256\"}]},{\"type\":\"error\",\"name\":\"DeliveryUnproven\",\"inputs\":[]},{\"type\":\"error\",\"name\":\"EnforcedPause\",\"inputs\":[]},{\"type\":\"error\",\"name\":\"ExpectedPause\",\"inputs\":[]},{\"type\":\"error\",\"name\":\"InvalidBuyerCap\",\"inputs\":[]},{\"type\":\"error\",\"name\":\"InvalidExternalSale\",\"inputs\":[]},{\"type\":\"error\",\"name\":\"InvalidIntent\",\"inputs\":[]},{\"type\":\"error\",\"name\":\"InvalidShortString\",\"inputs\":[]},{\"type\":\"error\",\"name\":\"NoRefundDue\",\"inputs\":[]},{\"type\":\"error\",\"name\":\"NotBuyer\",\"inputs\":[]},{\"type\":\"error\",\"name\":\"NotConfirmer\",\"inputs\":[]},{\"type\":\"error\",\"name\":\"OnlySelf\",\"inputs\":[]},{\"type\":\"error\",\"name\":\"OutsideLimits\",\"inputs\":[{\"name\":\"usd\",\"type\":\"uint256\",\"internalType\":\"uint256\"}]},{\"type\":\"error\",\"name\":\"OwnableInvalidOwner\",\"inputs\":[{\"name\":\"owner\",\"type\":\"address\",\"internalType\":\"address\"}]},{\"type\":\"error\",\"name\":\"OwnableUnauthorizedAccount\",\"inputs\":[{\"name\":\"account\",\"type\":\"address\",\"internalType\":\"address\"}]},{\"type\":\"error\",\"name\":\"QwidTxReused\",\"inputs\":[{\"name\":\"qwidTxHash\",\"type\":\"bytes32\",\"internalType\":\"bytes32\"}]},{\"type\":\"error\",\"name\":\"ReentrancyGuardReentrantCall\",\"inputs\":[]},{\"type\":\"error\",\"name\":\"RemainingTooLarge\",\"inputs\":[{\"name\":\"remaining\",\"type\":\"uint64\",\"internalType\":\"uint64\"}]},{\"type\":\"error\",\"name\":\"RenounceDisabled\",\"inputs\":[]},{\"type\":\"error\",\"name\":\"SafeERC20FailedOperation\",\"inputs\":[{\"name\":\"token\",\"type\":\"address\",\"internalType\":\"address\"}]},{\"type\":\"error\",\"name\":\"Slippage\",\"inputs\":[{\"name\":\"qwd\",\"type\":\"uint64\",\"internalType\":\"uint64\"},{\"name\":\"minQwd\",\"type\":\"uint64\",\"internalType\":\"uint64\"}]},{\"type\":\"error\",\"name\":\"SoldOut\",\"inputs\":[{\"name\":\"qwd\",\"type\":\"uint64\",\"internalType\":\"uint64\"},{\"name\":\"remaining\",\"type\":\"uint64\",\"internalType\":\"uint64\"}]},{\"type\":\"error\",\"name\":\"StaleFeed\",\"inputs\":[]},{\"type\":\"error\",\"name\":\"StringTooLong\",\"inputs\":[{\"name\":\"str\",\"type\":\"string\",\"internalType\":\"string\"}]},{\"type\":\"error\",\"name\":\"TooEarly\",\"inputs\":[]},{\"type\":\"error\",\"name\":\"TooLate\",\"inputs\":[]},{\"type\":\"error\",\"name\":\"TransferFailed\",\"inputs\":[]},{\"type\":\"error\",\"name\":\"UnsupportedUSDC\",\"inputs\":[]},{\"type\":\"error\",\"name\":\"VoucherAmount\",\"inputs\":[]},{\"type\":\"error\",\"name\":\"VoucherExpired\",\"inputs\":[]},{\"type\":\"error\",\"name\":\"VoucherRequired\",\"inputs\":[]},{\"type\":\"error\",\"name\":\"VoucherUsed\",\"inputs\":[]},{\"type\":\"error\",\"name\":\"ZeroAddress\",\"inputs\":[]},{\"type\":\"error\",\"name\":\"ZeroQwd\",\"inputs\":[]},{\"type\":\"error\",\"name\":\"ZeroQwidAddress\",\"inputs\":[]}]",
	Bin: "0x610240604052610e1060105560016011553480156200001c575f80fd5b5060405162004243380380620042438339810160408190526200003f91620006b8565b60408051808201825260088152675177696453616c6560c01b602080830191909152825180840190935260018352603160f81b90830152908d6001600160a01b038116620000a757604051631e4fbdf760e01b81525f60048201526024015b60405180910390fd5b620000b2816200054f565b506001805460ff60a01b19168155600255620000d08260036200056d565b61012052620000e18160046200056d565b61014052815160208084019190912060e052815190820120610100524660a0526200016e60e05161010051604080517f8b73c3c69bb8fe3d512ecc4cf759cc79239f7b179b0ffacaa9a75d522b39400f60208201529081019290925260608201524660808201523060a08201525f9060c00160405160208183030381529060405280519060200120905090565b60805250503060c0526001600160a01b038b1615806200019557506001600160a01b038a16155b15620001b45760405163d92e233d60e01b815260040160405180910390fd5b826001600160a01b03163b5f03620001df57604051633577d30b60e01b815260040160405180910390fd5b6001600160a01b038216158015906200026c5750306001600160a01b0316836001600160a01b031663daf6ca306040518163ffffffff1660e01b8152600401602060405180830381865afa1580156200023a573d5f803e3d5ffd5b505050506040513d601f19601f82011682018060405250810190620002609190620007a6565b6001600160a01b031614155b156200028b57604051633577d30b60e01b815260040160405180910390fd5b6001600160a01b0380841661020052821680151561022052601480546001600160a01b0319169091179055620002c181620005a5565b836001600160401b0316856001600160401b0316101580620002ec575042846001600160401b031611155b156200030b57604051635a4d284d60e11b815260040160405180910390fd5b6001600160401b038086166101c05284166101e0526040805163313ce56760e01b815290515f916001600160a01b038b169163313ce567916004808201926020929091908290030181865afa15801562000367573d5f803e3d5ffd5b505050506040513d601f19601f820116820180604052508101906200038d9190620007cb565b905060ff8116600814620003ba57604051632794014b60e01b815260ff821660048201526024016200009e565b6001600160a01b0388166101a08190526040805163313ce56760e01b8152905163313ce567916004808201926020929091908290030181865afa15801562000404573d5f803e3d5ffd5b505050506040513d601f19601f820116820180604052508101906200042a9190620007cb565b905060ff81166008146200045757604051632794014b60e01b815260ff821660048201526024016200009e565b600a8054600160401b600160e01b031916680100000000000000006001600160a01b038f81169190910291909117909155600b80546001600160a01b0319168d83161790556040805163313ce56760e01b81529051918c169163313ce567916004808201926020929091908290030181865afa158015620004da573d5f803e3d5ffd5b505050506040513d601f19601f82011682018060405250810190620005009190620007cb565b60ff1660061462000524576040516317f61d0960e31b815260040160405180910390fd5b5050506001600160a01b03968716610160525050509190921661018052600c5550620009c992505050565b600180546001600160a01b03191690556200056a81620005e9565b50565b5f6020835110156200058c57620005848362000638565b90506200059f565b816200059984826200088b565b5060ff90505b92915050565b610220518015620005c55750801580620005c55750652d79883d20008110155b15620005e457604051637e236e0960e01b815260040160405180910390fd5b601555565b5f80546001600160a01b038381166001600160a01b0319831681178455604051919092169283917f8be0079c531659141344cd1fd0a4f28419497f9722a3daafe3b4186f6b6457e09190a35050565b5f80829050601f8151111562000665578260405163305a27a960e01b81526004016200009e919062000957565b80516200067282620009a5565b179392505050565b6001600160a01b03811681146200056a575f80fd5b80516200069c816200067a565b919050565b80516001600160401b03811681146200069c575f80fd5b5f805f805f805f805f805f806101808d8f031215620006d5575f80fd5b8c51620006e2816200067a565b60208e0151909c50620006f5816200067a565b60408e0151909b5062000708816200067a565b60608e0151909a506200071b816200067a565b60808e01519099506200072e816200067a565b60a08e015190985062000741816200067a565b60c08e015190975095506200075960e08e01620006a1565b94506200076a6101008e01620006a1565b93506200077b6101208e016200068f565b92506200078c6101408e016200068f565b91506101608d015190509295989b509295989b509295989b565b5f60208284031215620007b7575f80fd5b8151620007c4816200067a565b9392505050565b5f60208284031215620007dc575f80fd5b815160ff81168114620007c4575f80fd5b634e487b7160e01b5f52604160045260245ffd5b600181811c908216806200081657607f821691505b6020821081036200083557634e487b7160e01b5f52602260045260245ffd5b50919050565b601f8211156200088657805f5260205f20601f840160051c81016020851015620008625750805b601f840160051c820191505b8181101562000883575f81556001016200086e565b50505b505050565b81516001600160401b03811115620008a757620008a7620007ed565b620008bf81620008b8845462000801565b846200083b565b602080601f831160018114620008f5575f8415620008dd5750858301515b5f19600386901b1c1916600185901b1785556200094f565b5f85815260208120601f198616915b82811015620009255788860151825594840194600190910190840162000904565b50858210156200094357878501515f19600388901b60f8161c191681555b505060018460011b0185555b505050505050565b5f602080835283518060208501525f5b81811015620009855785810183015185820160400152820162000967565b505f604082860101526040601f19601f8301168501019250505092915050565b8051602080830151919081101562000835575f1960209190910360031b1b16919050565b60805160a05160c05160e05161010051610120516101405161016051610180516101a0516101c0516101e051610200516102205161378762000abc5f395f8181610bdf015281816116c501526123eb01525f8181610ab6015261121001525f8181610510015261235201525f8181610713015261232001525f81816105c101528181610c750152610d0701525f818161081a015281816115cd015261183401525f818161054301528181610d7401528181610dec01528181610e3301526124dc01525f61259801525f61256601525f612fc601525f612f9e01525f612ef901525f612f2301525f612f4d01526137875ff3fe6080604052600436106103be575f3560e01c80638009b7bd116101f4578063af6e40d011610113578063c8406909116100a8578063e921a40411610078578063e921a40414610ba3578063ef59059c14610bce578063f0f4426014610c01578063f2fde38b14610c20578063f9fd7caf14610c3f575f80fd5b8063c840690914610b29578063cec03ce314610b48578063e1bf905a14610b67578063e30c397814610b86575f80fd5b8063c18ae997116100e3578063c18ae99714610aa5578063c3285a7814610ad8578063c3634ddc14610aeb578063c4590d3f14610b0a575f80fd5b8063af6e40d014610a29578063b8adaa1114610a48578063b8c3769714610a67578063bbe3fbfe14610a86575f80fd5b80638da5cb5b11610189578063a44c4e6511610159578063a44c4e65146109a1578063a4cafc60146109c0578063ab53f3a8146109eb578063ad30dfb014610a0a575f80fd5b80638da5cb5b1461091e57806391b7f5ed1461093a57806391e56d641461095957806394739e871461096e575f80fd5b806384b0196e116101c457806384b0196e1461089557806388f4c137146108bc5780638b3948bd146108db5780638cf66887146108f0575f80fd5b80638009b7bd1461080957806381e7cb7c1461083c5780638392fe31146108555780638456cb5914610881575f80fd5b80635c975abb116102e057806366a38fad116102755780637330631a116102455780637330631a146107a357806375e81469146107c257806379ba5097146107e15780637d57900a146107f5575f80fd5b806366a38fad1461073557806369e7c3d7146107545780636fc3c81714610769578063715018a61461078f575f80fd5b806361a3a710116102b057806361a3a710146106af57806361b8ce8c146106ce57806361d027b3146106e3578063626883ec14610702575f80fd5b80635c975abb1461060d5780635f36e718146106375780635f7b866c1461066257806360c1c9ff14610681575f80fd5b80633b2fb8c5116103565780634893f364116103265780634893f364146105915780634d9a75e5146105b05780634f6404cc146105e357806351b80e41146105f8575f80fd5b80633b2fb8c5146104e05780633c4f4ff4146104ff5780633e413bee146105325780633f4ba83a1461057d575f80fd5b806319b05f491161039157806319b05f49146104625780631fff7b6214610483578063278ecde1146104a25780632f640a09146104c1575f80fd5b806306ec73c8146103c25780630a1cb90c146103fe5780630bf390b814610437578063158f3fe81461044d575b5f80fd5b3480156103cd575f80fd5b506103e16103dc366004613105565b610c6d565b6040516001600160401b0390911681526020015b60405180910390f35b348015610409575f80fd5b50610429610418366004613105565b60086020525f908152604090205481565b6040519081526020016103f5565b348015610442575f80fd5b506104296212750081565b348015610458575f80fd5b50610429600e5481565b34801561046d575f80fd5b5061048161047c366004613105565b610cb0565b005b34801561048e575f80fd5b5061042961049d366004613192565b610cee565b3480156104ad575f80fd5b506104816104bc366004613105565b610ed9565b3480156104cc575f80fd5b506104816104db36600461320f565b610ef5565b3480156104eb575f80fd5b506104816104fa366004613105565b610f55565b34801561050a575f80fd5b506103e17f000000000000000000000000000000000000000000000000000000000000000081565b34801561053d575f80fd5b506105657f000000000000000000000000000000000000000000000000000000000000000081565b6040516001600160a01b0390911681526020016103f5565b348015610588575f80fd5b50610481610f62565b34801561059c575f80fd5b506104816105ab36600461322a565b610f74565b3480156105bb575f80fd5b506105657f000000000000000000000000000000000000000000000000000000000000000081565b3480156105ee575f80fd5b5061042960075481565b348015610603575f80fd5b50610429600d5481565b348015610618575f80fd5b50600154600160a01b900460ff165b60405190151581526020016103f5565b348015610642575f80fd5b5061042961065136600461320f565b60176020525f908152604090205481565b34801561066d575f80fd5b5061048161067c36600461324a565b611015565b34801561068c575f80fd5b5061062761069b366004613105565b60096020525f908152604090205460ff1681565b3480156106ba575f80fd5b506104816106c936600461322a565b611035565b3480156106d9575f80fd5b5061042960115481565b3480156106ee575f80fd5b50600b54610565906001600160a01b031681565b34801561070d575f80fd5b506103e17f000000000000000000000000000000000000000000000000000000000000000081565b348015610740575f80fd5b5061048161074f366004613105565b6110a2565b34801561075f575f80fd5b5061042960105481565b348015610774575f80fd5b50600a5461056590600160401b90046001600160a01b031681565b34801561079a575f80fd5b506104816110b3565b3480156107ae575f80fd5b50600a546103e1906001600160401b031681565b3480156107cd575f80fd5b506104816107dc36600461322a565b6110d4565b3480156107ec575f80fd5b506104816113fc565b348015610800575f80fd5b5061042961143d565b348015610814575f80fd5b506105657f000000000000000000000000000000000000000000000000000000000000000081565b348015610847575f80fd5b50610429652d79883d200081565b348015610860575f80fd5b5061087461086f366004613105565b611450565b6040516103f591906132b0565b34801561088c575f80fd5b50610481611566565b3480156108a0575f80fd5b506108a9611576565b6040516103f5979695949392919061336b565b3480156108c7575f80fd5b50601454610565906001600160a01b031681565b3480156108e6575f80fd5b50610429600c5481565b3480156108fb575f80fd5b5061062761090a366004613105565b60136020525f908152604090205460ff1681565b348015610929575f80fd5b505f546001600160a01b0316610565565b348015610945575f80fd5b50610481610954366004613105565b6115b8565b348015610964575f80fd5b5061042960155481565b348015610979575f80fd5b506104297f3da0b50bb4d5d6bec02c8ac086b64467f3b994ab039cd101c8ae8e3651242edf81565b3480156109ac575f80fd5b506103e16109bb366004613105565b6115c5565b3480156109cb575f80fd5b506104296109da366004613105565b60056020525f908152604090205481565b3480156109f6575f80fd5b50610481610a0536600461324a565b6115fa565b348015610a15575f80fd5b50610481610a24366004613105565b61160c565b348015610a34575f80fd5b50610481610a4336600461320f565b6116bb565b348015610a53575f80fd5b50610481610a62366004613105565b611737565b348015610a72575f80fd5b50610481610a8136600461324a565b6117f1565b348015610a91575f80fd5b50600f546103e1906001600160401b031681565b348015610ab0575f80fd5b506105657f000000000000000000000000000000000000000000000000000000000000000081565b610429610ae6366004613402565b61181b565b348015610af6575f80fd5b50610481610b05366004613105565b61189a565b348015610b15575f80fd5b50610481610b2436600461322a565b6118ac565b348015610b34575f80fd5b50610481610b4336600461345e565b6118bf565b348015610b53575f80fd5b50610481610b6236600461324a565b611938565b348015610b72575f80fd5b50610481610b81366004613105565b6119bc565b348015610b91575f80fd5b506001546001600160a01b0316610565565b348015610bae575f80fd5b50610429610bbd366004613105565b60066020525f908152604090205481565b348015610bd9575f80fd5b506106277f000000000000000000000000000000000000000000000000000000000000000081565b348015610c0c575f80fd5b50610481610c1b36600461320f565b611a57565b348015610c2b575f80fd5b50610481610c3a36600461320f565b611aa8565b348015610c4a575f80fd5b50610627610c59366004613105565b60166020525f908152604090205460ff1681565b5f80610c9d837f0000000000000000000000000000000000000000000000000000000000000000620f4240611b18565b509050610ca981611b6a565b9392505050565b600a54600160401b90046001600160a01b03163314610ce2576040516323b0553560e21b815260040160405180910390fd5b610ceb81611bc3565b50565b5f610cf7611cf4565b610cff611d1f565b5f80610d2f877f0000000000000000000000000000000000000000000000000000000000000000620f4240611b18565b915091505f610d428984848a8a8a611d47565b9050610d528960018a8486611f53565b6040516370a0823160e01b81523060048201529094505f906001600160a01b037f000000000000000000000000000000000000000000000000000000000000000016906370a0823190602401602060405180830381865afa158015610db9573d5f803e3d5ffd5b505050506040513d601f19601f82011682018060405250810190610ddd9190613477565b9050610e146001600160a01b037f00000000000000000000000000000000000000000000000000000000000000001633308c61211c565b610e1e89826134a2565b6040516370a0823160e01b81523060048201527f00000000000000000000000000000000000000000000000000000000000000006001600160a01b0316906370a0823190602401602060405180830381865afa158015610e80573d5f803e3d5ffd5b505050506040513d601f19601f82011682018060405250810190610ea49190613477565b14610ec2576040516317f61d0960e31b815260040160405180910390fd5b50505050610ed06001600255565b95945050505050565b610ee1611d1f565b610eeb8133612189565b610ceb6001600255565b610efd61229d565b6001600160a01b038116610f245760405163d92e233d60e01b815260040160405180910390fd5b600a80546001600160a01b03909216600160401b0268010000000000000000600160e01b0319909216919091179055565b610f5d61229d565b601055565b610f6a61229d565b610f726122c9565b565b610f7c61229d565b811580610f87575080155b80610f9e57505f8281526008602052604090205415155b15610fbc576040516398325be360e01b815260040160405180910390fd5b610fc58161231e565b5f82815260086020526040908190208290555182907fad5a4b91fe1560dfc7117101e4f838645a57a37091c2fc09f2fab20e03ffa74b906110099084815260200190565b60405180910390a25050565b61101d611d1f565b6110278282612189565b6110316001600255565b5050565b600a54600160401b90046001600160a01b03163314611067576040516323b0553560e21b815260040160405180910390fd5b5f81900361108857604051633edae5df60e11b815260040160405180910390fd5b61109182611bc3565b5f9182526006602052604090912055565b6110aa61229d565b610ceb816123e9565b6110bb61229d565b604051638905116560e01b815260040160405180910390fd5b600a54600160401b90046001600160a01b03163314611106576040516323b0553560e21b815260040160405180910390fd5b61110e611d1f565b5f82815260126020526040902060026003820154600160801b900460ff16600481111561113d5761113d613278565b1461117457600381015460405163418f386d60e11b815261116b91600160801b900460ff16906004016134b5565b60405180910390fd5b61118462127500620151806134a2565b60038201546111a39190600160401b90046001600160401b03166134a2565b42106111c25760405163ecdd1c2960e01b815260040160405180910390fd5b5f8281526013602052604090205460ff16156111f457604051630b9a49fb60e41b81526004810183905260240161116b565b8115806113005750600181015460038201546001600160a01b037f00000000000000000000000000000000000000000000000000000000000000001691630a91fe8a9130918791879160601b906001600160401b0380821691611263916212750091600160401b9004166134a2565b6040516001600160e01b031960e089901b1681526001600160a01b039096166004870152602486019490945260448501929092526001600160601b03191660648401526001600160401b0390811660848401521660a482015260c401602060405180830381865afa1580156112da573d5f803e3d5ffd5b505050506040513d601f19601f820116820180604052508101906112fe91906134c3565b155b1561131e57604051633577d30b60e01b815260040160405180910390fd5b5f828152601360205260408120805460ff191660011790556003820154600a80546001600160401b03928316939192611359918591166134e2565b82546001600160401b039182166101009390930a92830291909202199091161790555060038101805460ff60801b1916600360801b17905560405182815283907f36b745fb090022b881c48d215775312daa664aad4220dfc838059269e9735f179060200160405180910390a26001810154600b5460028301546113f192600160a01b900460ff16916001600160a01b031690612447565b506110316001600255565b60015433906001600160a01b031681146114345760405163118cdaa760e01b81526001600160a01b038216600482015260240161116b565b610ceb81612503565b61144d62127500620151806134a2565b81565b6040805160e0810182525f80825260208201819052918101829052606081018290526080810182905260a0810182905260c08101919091525f82815260126020908152604091829020825160e08101845281546001600160a01b03168152600180830154606081901b6001600160601b031916948301949094529093919291840191600160a01b900460ff16908111156114ec576114ec613278565b60018111156114fd576114fd613278565b81526002820154602082015260038201546001600160401b038082166040840152600160401b8204166060830152608090910190600160801b900460ff16600481111561154c5761154c613278565b600481111561155d5761155d613278565b90525092915050565b61156e61229d565b610f7261251c565b5f6060805f805f606061158761255f565b61158f612591565b604080515f80825260208201909252600f60f81b9b939a50919850469750309650945092509050565b6115c061229d565b600c55565b5f80610c9d837f0000000000000000000000000000000000000000000000000000000000000000670de0b6b3a7640000611b18565b611602611d1f565b61102782826125be565b61161461229d565b5f8181526008602052604090205480158061163c57505f8281526009602052604090205460ff165b1561165a576040516398325be360e01b815260040160405180910390fd5b5f828152600960205260408120805460ff1916600117905560078054839290611684908490613516565b909155505060405181815282907f242142f1ce2976337f8e02733ea646f1a3c5b11b5d83c59193ae25ecb69eb9ca90602001611009565b6116c361229d565b7f000000000000000000000000000000000000000000000000000000000000000080156116f757506001600160a01b038116155b156117155760405163866697f760e01b815260040160405180910390fd5b601480546001600160a01b0319166001600160a01b0392909216919091179055565b600a54600160401b90046001600160a01b03163314611769576040516323b0553560e21b815260040160405180910390fd5b611771611d1f565b5f81815260126020526040902060016003820154600160801b900460ff1660048111156117a0576117a0613278565b146117ce57600381015460405163418f386d60e11b815261116b91600160801b900460ff16906004016134b5565b80546117e690839083906001600160a01b0316612687565b50610ceb6001600255565b3330146118115760405163029a949d60e31b815260040160405180910390fd5b6110318282612863565b5f611824611cf4565b61182c611d1f565b5f80611861347f0000000000000000000000000000000000000000000000000000000000000000670de0b6b3a7640000611b18565b915091505f6118748884848a8a8a611d47565b9050611883885f348486611f53565b93505050506118926001600255565b949350505050565b6118a2611d1f565b610eeb81336125be565b6118b461229d565b600d91909155600e55565b6118c761229d565b600a54677fffffffffffffff906118eb906001600160401b039081169084166134a2565b11156119155760405163de95a0f760e01b81526001600160401b038216600482015260240161116b565b600f805467ffffffffffffffff19166001600160401b0392909216919091179055565b611940611d1f565b5f828152601260205260409020546001600160a01b031633146119765760405163239700bf60e11b815260040160405180910390fd5b6001600160a01b038116158061199457506001600160a01b03811630145b156119b25760405163d92e233d60e01b815260040160405180910390fd5b6110278282612863565b6119c461229d565b6119cc611d1f565b5f81815260126020526040902060016003820154600160801b900460ff1660048111156119fb576119fb613278565b14158015611a29575060026003820154600160801b900460ff166004811115611a2657611a26613278565b14155b156117ce57600381015460405163418f386d60e11b815261116b91600160801b900460ff16906004016134b5565b611a5f61229d565b6001600160a01b038116611a865760405163d92e233d60e01b815260040160405180910390fd5b600b80546001600160a01b0319166001600160a01b0392909216919091179055565b611ab061229d565b600180546001600160a01b0383166001600160a01b03199091168117909155611ae05f546001600160a01b031690565b6001600160a01b03167f38d16b8cac22d99fc7c124b9cd0de2d3fa1faef420bfe791d8c362d765e2270060405160405180910390a350565b5f805f611b248561290e565b9050611b318682866129de565b92508380611b4157611b41613529565b81870915611b50576001611b52565b5f5b611b5f9060ff16846134a2565b915050935093915050565b5f80600c54836305f5e100611b7f919061353d565b611b899190613554565b9050801580611b9f5750677fffffffffffffff81115b15611bbd5760405163081cba6160e41b815260040160405180910390fd5b92915050565b5f81815260126020526040902060016003820154600160801b900460ff166004811115611bf257611bf2613278565b14611c2057600381015460405163418f386d60e11b815261116b91600160801b900460ff16906004016134b5565b6003810154611c43906212750090600160401b90046001600160401b03166134a2565b421015611c635760405163085de62560e01b815260040160405180910390fd5b611c7362127500620151806134a2565b6003820154611c929190600160401b90046001600160401b03166134a2565b4210611cb15760405163ecdd1c2960e01b815260040160405180910390fd5b60038101805460ff60801b1916600160811b17905560405182907f8803fc454569835e33f189a26b5ffa0e12e0bbe753c5ecde5d0fe8c8aafb7e0f905f90a25050565b600154600160a01b900460ff1615610f725760405163d93c066560e01b815260040160405180910390fd5b6002805403611d4157604051633ee5aeb560e01b815260040160405180910390fd5b60028055565b5f6001600160601b03198716611d7057604051635ae99cad60e01b815260040160405180910390fd5b600e541580611d805750600d5486105b80611d8c5750600e5485115b15611dad5760405163f0754ee560e01b81526004810187905260240161116b565b611db686611b6a565b9050836001600160401b0316816001600160401b03161015611dfe57604051636b6ce23f60e11b81526001600160401b0380831660048301528516602482015260440161116b565b600f546001600160401b039081169082161115611e4557600f546040516344dee32560e11b81526001600160401b038084166004830152909116602482015260440161116b565b611e5187868585612a94565b335f90815260176020526040812054611e6b9087906134a2565b6015549091508015801590611e7f57508082115b15611ea75760405163f480e28560e01b8152600481018390526024810182905260440161116b565b335f908152601760205260408120839055600f8054859290611ed39084906001600160401b03166134e2565b92506101000a8154816001600160401b0302191690836001600160401b0316021790555082600a5f8282829054906101000a90046001600160401b0316611f1a9190613573565b92506101000a8154816001600160401b0302191690836001600160401b03160217905550611f478761231e565b50509695505050505050565b601180545f9182611f6383613593565b909155505f81815260186020908152604091829020859055815160e0810183523381526001600160601b03198a16918101919091529192508101866001811115611faf57611faf613278565b8152602081018690526001600160401b03808616604083015242166060820152608001600190525f82815260126020908152604091829020835181546001600160a01b039091166001600160a01b0319918216178255918401516001808301805460609390931c9483168517815594860151929492936001600160a81b031990921690911790600160a01b90849081111561204c5761204c613278565b021790555060608201516002820155608082015160038201805460a08501516001600160401b03908116600160401b026fffffffffffffffffffffffffffffffff199092169316929092179190911780825560c0840151919060ff60801b1916600160801b8360048111156120c3576120c3613278565b0217905550905050336001600160a01b0316817f97212f4e24bd29ce596f32752c9c4f8d99676fe91b2c3264989bea554bc503eb8888888860405161210b94939291906135ab565b60405180910390a395945050505050565b6040516001600160a01b0384811660248301528381166044830152606482018390526121839186918216906323b872dd906084015b604051602081830303815290604052915060e01b6020820180516001600160e01b038381831617835250505050612c6a565b50505050565b5f82815260126020526040902060016003820154600160801b900460ff1660048111156121b8576121b8613278565b141580156121e6575060026003820154600160801b900460ff1660048111156121e3576121e3613278565b14155b1561221457600381015460405163418f386d60e11b815261116b91600160801b900460ff16906004016134b5565b80546001600160a01b0316331461223e5760405163239700bf60e11b815260040160405180910390fd5b61224e62127500620151806134a2565b600382015461226d9190600160401b90046001600160401b03166134a2565b42101561228d5760405163085de62560e01b815260040160405180910390fd5b612298838284612687565b505050565b5f546001600160a01b03163314610f725760405163118cdaa760e01b815233600482015260240161116b565b6122d1612cd6565b6001805460ff60a01b191690557f5db9ee0a495bf2e6ff9c91a7834c1ba4fdd244a5e8aa4e537bd38aeae4b073aa335b6040516001600160a01b03909116815260200160405180910390a1565b7f00000000000000000000000000000000000000000000000000000000000000006001600160401b031642108061237e57507f00000000000000000000000000000000000000000000000000000000000000006001600160401b03164210155b1561239c57604051635a4d284d60e11b815260040160405180910390fd5b5f816007546123ab91906134a2565b9050652d79883d20008111156123e35760405163f480e28560e01b815260048101829052652d79883d2000602482015260440161116b565b60075550565b7f0000000000000000000000000000000000000000000000000000000000000000801561242457508015806124245750652d79883d20008110155b1561244257604051637e236e0960e01b815260040160405180910390fd5b601555565b5f83600181111561245a5761245a613278565b036124cf575f826001600160a01b0316826040515f6040518083038185875af1925050503d805f81146124a8576040519150601f19603f3d011682016040523d82523d5f602084013e6124ad565b606091505b5050905080612183576040516312171d8360e31b815260040160405180910390fd5b6122986001600160a01b037f0000000000000000000000000000000000000000000000000000000000000000168383612d00565b600180546001600160a01b0319169055610ceb81612d31565b612524611cf4565b6001805460ff60a01b1916600160a01b1790557f62e78cea01bee320cd4e420270b5ea74000d11b0c9f74754ebdbfc544b05a2586123013390565b606061258c7f00000000000000000000000000000000000000000000000000000000000000006003612d80565b905090565b606061258c7f00000000000000000000000000000000000000000000000000000000000000006004612d80565b5f82815260126020526040902080546001600160a01b031633146125f55760405163239700bf60e11b815260040160405180910390fd5b60016003820154600160801b900460ff16600481111561261757612617613278565b1461264557600381015460405163418f386d60e11b815261116b91600160801b900460ff16906004016134b5565b6003810154612668906212750090600160401b90046001600160401b03166134a2565b421061228d5760405163ecdd1c2960e01b815260040160405180910390fd5b6001600160a01b03811615806126a557506001600160a01b03811630145b156126c35760405163d92e233d60e01b815260040160405180910390fd5b600382018054600160821b60ff60801b19821617909155600a80546001600160401b03928316925f916126f8918591166134e2565b82546101009290920a6001600160401b038181021990931691831602179091556003840154600f80549183169350915f9161273591859116613573565b92506101000a8154816001600160401b0302191690836001600160401b0316021790555060185f8481526020019081526020015f205460075f82825461277b9190613516565b90915550505f8381526018602090815260408083205485546001600160a01b03168452601790925282208054919290916127b6908490613516565b9091555050604051339084907f16e7a7a8fd7c51d6b4d059d6d7eea946bff398eee64dd1894af645edd23d502b905f90a360028201545f8481526005602052604090819020919091555163b8c3769760e01b8152600481018490526001600160a01b0382166024820152309063b8c3769790620249f0906044015f604051808303815f88803b158015612847575f80fd5b5087f193505050508015612859575060015b1561229857505050565b5f8281526005602052604081205490819003612892576040516356b6c1ab60e01b815260040160405180910390fd5b5f83815260056020908152604080832083905560129091529020600101546128c590600160a01b900460ff168383612447565b816001600160a01b0316837ff3f402280ef0a7905e124aa621b65eaeb2725c343e8b36d398ed78c29daf285c8360405161290191815260200190565b60405180910390a3505050565b5f805f836001600160a01b031663feaf968c6040518163ffffffff1660e01b815260040160a060405180830381865afa15801561294d573d5f803e3d5ffd5b505050506040513d601f19601f820116820180604052508101906129719190613600565b509350509250505f821361299857604051630d00677960e31b815260040160405180910390fd5b8015806129a457504281115b806129b957506010546129b78242613516565b115b156129d7576040516350669dd960e11b815260040160405180910390fd5b5092915050565b5f838302815f1985870982811083820303915050805f03612a1257838281612a0857612a08613529565b0492505050610ca9565b808411612a2957612a296003851502601118612e2a565b5f848688095f868103871696879004966002600389028118808a02820302808a02820302808a02820302808a02820302808a02820302808a02909103029181900381900460010186841190950394909402919094039290920491909117919091029150509392505050565b6014546001600160a01b031680612aab5750612183565b5f829003612acc5760405163866697f760e01b815260040160405180910390fd5b5f808080612adc8688018861364c565b9350935093509350826001600160401b0316421115612b0e57604051630abfec3f60e11b815260040160405180910390fd5b604080517f3da0b50bb4d5d6bec02c8ac086b64467f3b994ab039cd101c8ae8e3651242edf602082015233918101919091526001600160601b03198a166060820152608081018590526001600160401b03841660a082015260c081018390525f90612b919060e00160405160208183030381529060405280519060200120612e3b565b90505f80612b9f8385612e67565b5090925090505f816003811115612bb857612bb8613278565b141580612bd75750876001600160a01b0316826001600160a01b031614155b15612bf557604051630de54e5d60e31b815260040160405180910390fd5b5f8581526016602052604090205460ff1615612c24576040516337fc013d60e11b815260040160405180910390fd5b868b1115612c4557604051636aed347760e11b815260040160405180910390fd5b5050505f91825250601660205260409020805460ff1916600117905550505050505050565b5f8060205f8451602086015f885af180612c89576040513d5f823e3d81fd5b50505f513d91508115612ca0578060011415612cad565b6001600160a01b0384163b155b1561218357604051635274afe760e01b81526001600160a01b038516600482015260240161116b565b600154600160a01b900460ff16610f7257604051638dfc202b60e01b815260040160405180910390fd5b6040516001600160a01b0383811660248301526044820183905261229891859182169063a9059cbb90606401612151565b5f80546001600160a01b038381166001600160a01b0319831681178455604051919092169283917f8be0079c531659141344cd1fd0a4f28419497f9722a3daafe3b4186f6b6457e09190a35050565b606060ff8314612d9a57612d9383612eb0565b9050611bbd565b818054612da690613719565b80601f0160208091040260200160405190810160405280929190818152602001828054612dd290613719565b8015612e1d5780601f10612df457610100808354040283529160200191612e1d565b820191905f5260205f20905b815481529060010190602001808311612e0057829003601f168201915b5050505050905092915050565b634e487b715f52806020526024601cfd5b5f611bbd612e47612eed565b8360405161190160f01b8152600281019290925260228201526042902090565b5f805f8351604103612e9e576020840151604085015160608601515f1a612e9088828585613016565b955095509550505050612ea9565b505081515f91506002905b9250925092565b60605f612ebc836130de565b6040805160208082528183019092529192505f91906020820181803683375050509182525060208101929092525090565b5f306001600160a01b037f000000000000000000000000000000000000000000000000000000000000000016148015612f4557507f000000000000000000000000000000000000000000000000000000000000000046145b15612f6f57507f000000000000000000000000000000000000000000000000000000000000000090565b61258c604080517f8b73c3c69bb8fe3d512ecc4cf759cc79239f7b179b0ffacaa9a75d522b39400f60208201527f0000000000000000000000000000000000000000000000000000000000000000918101919091527f000000000000000000000000000000000000000000000000000000000000000060608201524660808201523060a08201525f9060c00160405160208183030381529060405280519060200120905090565b5f80807f7fffffffffffffffffffffffffffffff5d576e7357a4501ddfe92f46681b20a084111561304f57505f915060039050826130d4565b604080515f808252602082018084528a905260ff891692820192909252606081018790526080810186905260019060a0016020604051602081039080840390855afa1580156130a0573d5f803e3d5ffd5b5050604051601f1901519150506001600160a01b0381166130cb57505f9250600191508290506130d4565b92505f91508190505b9450945094915050565b5f60ff8216601f811115611bbd57604051632cd44ac360e21b815260040160405180910390fd5b5f60208284031215613115575f80fd5b5035919050565b80356001600160601b031981168114613133575f80fd5b919050565b80356001600160401b0381168114613133575f80fd5b5f8083601f84011261315e575f80fd5b5081356001600160401b03811115613174575f80fd5b60208301915083602082850101111561318b575f80fd5b9250929050565b5f805f805f608086880312156131a6575f80fd5b6131af8661311c565b9450602086013593506131c460408701613138565b925060608601356001600160401b038111156131de575f80fd5b6131ea8882890161314e565b969995985093965092949392505050565b6001600160a01b0381168114610ceb575f80fd5b5f6020828403121561321f575f80fd5b8135610ca9816131fb565b5f806040838503121561323b575f80fd5b50508035926020909101359150565b5f806040838503121561325b575f80fd5b82359150602083013561326d816131fb565b809150509250929050565b634e487b7160e01b5f52602160045260245ffd5b6002811061329c5761329c613278565b9052565b6005811061329c5761329c613278565b81516001600160a01b031681526020808301516001600160601b0319169082015260408083015160e08301916132e89084018261328c565b506060830151606083015260808301516001600160401b0380821660808501528060a08601511660a0850152505060c08301516129d760c08401826132a0565b5f81518084525f5b8181101561334c57602081850181015186830182015201613330565b505f602082860101526020601f19601f83011685010191505092915050565b60ff60f81b881681525f602060e0602084015261338b60e084018a613328565b838103604085015261339d818a613328565b606085018990526001600160a01b038816608086015260a0850187905284810360c0860152855180825260208088019350909101905f5b818110156133f0578351835292840192918401916001016133d4565b50909c9b505050505050505050505050565b5f805f8060608587031215613415575f80fd5b61341e8561311c565b935061342c60208601613138565b925060408501356001600160401b03811115613446575f80fd5b6134528782880161314e565b95989497509550505050565b5f6020828403121561346e575f80fd5b610ca982613138565b5f60208284031215613487575f80fd5b5051919050565b634e487b7160e01b5f52601160045260245ffd5b80820180821115611bbd57611bbd61348e565b60208101611bbd82846132a0565b5f602082840312156134d3575f80fd5b81518015158114610ca9575f80fd5b6001600160401b038281168282160390808211156129d7576129d761348e565b634e487b7160e01b5f52604160045260245ffd5b81810381811115611bbd57611bbd61348e565b634e487b7160e01b5f52601260045260245ffd5b8082028115828204841417611bbd57611bbd61348e565b5f8261356e57634e487b7160e01b5f52601260045260245ffd5b500490565b6001600160401b038181168382160190808211156129d7576129d761348e565b5f600182016135a4576135a461348e565b5060010190565b6001600160601b031985168152608081016135c9602083018661328c565b8360408301526001600160401b038316606083015295945050505050565b805169ffffffffffffffffffff81168114613133575f80fd5b5f805f805f60a08688031215613614575f80fd5b61361d866135e7565b9450602086015193506040860151925060608601519150613640608087016135e7565b90509295509295909350565b5f805f806080858703121561365f575f80fd5b8435935061366f60208601613138565b92506040850135915060608501356001600160401b0380821115613691575f80fd5b818701915087601f8301126136a4575f80fd5b8135818111156136b6576136b6613502565b604051601f8201601f19908116603f011681019083821181831017156136de576136de613502565b816040528281528a60208487010111156136f6575f80fd5b826020860160208301375f60208483010152809550505050505092959194509250565b600181811c9082168061372d57607f821691505b60208210810361374b57634e487b7160e01b5f52602260045260245ffd5b5091905056fea264697066735822122001419c14b264cdff799ce6ed0e21df11d1a8978638d1dceac2a32ca1e7e14b8164736f6c63430008180033",
}

// QwidSaleABI is the input ABI used to generate the binding from.
// Deprecated: Use QwidSaleMetaData.ABI instead.
var QwidSaleABI = QwidSaleMetaData.ABI

// QwidSaleBin is the compiled bytecode used for deploying new contracts.
// Deprecated: Use QwidSaleMetaData.Bin instead.
var QwidSaleBin = QwidSaleMetaData.Bin

// DeployQwidSale deploys a new Ethereum contract, binding an instance of QwidSale to it.
func DeployQwidSale(auth *bind.TransactOpts, backend bind.ContractBackend, owner_ common.Address, confirmer_ common.Address, treasury_ common.Address, usdc_ common.Address, ethUsdFeed_ common.Address, usdcUsdFeed_ common.Address, priceUsd_ *big.Int, start_ uint64, end_ uint64, bridge_ common.Address, campaignSigner common.Address, buyerCapUsd *big.Int) (common.Address, *types.Transaction, *QwidSale, error) {
	parsed, err := QwidSaleMetaData.GetAbi()
	if err != nil {
		return common.Address{}, nil, nil, err
	}
	if parsed == nil {
		return common.Address{}, nil, nil, errors.New("GetABI returned nil")
	}

	address, tx, contract, err := bind.DeployContract(auth, *parsed, common.FromHex(QwidSaleBin), backend, owner_, confirmer_, treasury_, usdc_, ethUsdFeed_, usdcUsdFeed_, priceUsd_, start_, end_, bridge_, campaignSigner, buyerCapUsd)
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

// AcceptIntent is a free data retrieval call binding the contract method 0xe921a404.
//
// Solidity: function acceptIntent(uint256 ) view returns(bytes32)
func (_QwidSale *QwidSaleCaller) AcceptIntent(opts *bind.CallOpts, arg0 *big.Int) ([32]byte, error) {
	var out []interface{}
	err := _QwidSale.contract.Call(opts, &out, "acceptIntent", arg0)

	if err != nil {
		return *new([32]byte), err
	}

	out0 := *abi.ConvertType(out[0], new([32]byte)).(*[32]byte)

	return out0, err

}

// AcceptIntent is a free data retrieval call binding the contract method 0xe921a404.
//
// Solidity: function acceptIntent(uint256 ) view returns(bytes32)
func (_QwidSale *QwidSaleSession) AcceptIntent(arg0 *big.Int) ([32]byte, error) {
	return _QwidSale.Contract.AcceptIntent(&_QwidSale.CallOpts, arg0)
}

// AcceptIntent is a free data retrieval call binding the contract method 0xe921a404.
//
// Solidity: function acceptIntent(uint256 ) view returns(bytes32)
func (_QwidSale *QwidSaleCallerSession) AcceptIntent(arg0 *big.Int) ([32]byte, error) {
	return _QwidSale.Contract.AcceptIntent(&_QwidSale.CallOpts, arg0)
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

// RefundDue is a free data retrieval call binding the contract method 0xa4cafc60.
//
// Solidity: function refundDue(uint256 ) view returns(uint256)
func (_QwidSale *QwidSaleCaller) RefundDue(opts *bind.CallOpts, arg0 *big.Int) (*big.Int, error) {
	var out []interface{}
	err := _QwidSale.contract.Call(opts, &out, "refundDue", arg0)

	if err != nil {
		return *new(*big.Int), err
	}

	out0 := *abi.ConvertType(out[0], new(*big.Int)).(**big.Int)

	return out0, err

}

// RefundDue is a free data retrieval call binding the contract method 0xa4cafc60.
//
// Solidity: function refundDue(uint256 ) view returns(uint256)
func (_QwidSale *QwidSaleSession) RefundDue(arg0 *big.Int) (*big.Int, error) {
	return _QwidSale.Contract.RefundDue(&_QwidSale.CallOpts, arg0)
}

// RefundDue is a free data retrieval call binding the contract method 0xa4cafc60.
//
// Solidity: function refundDue(uint256 ) view returns(uint256)
func (_QwidSale *QwidSaleCallerSession) RefundDue(arg0 *big.Int) (*big.Int, error) {
	return _QwidSale.Contract.RefundDue(&_QwidSale.CallOpts, arg0)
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

// VoucherRequired is a free data retrieval call binding the contract method 0xef59059c.
//
// Solidity: function voucherRequired() view returns(bool)
func (_QwidSale *QwidSaleCaller) VoucherRequired(opts *bind.CallOpts) (bool, error) {
	var out []interface{}
	err := _QwidSale.contract.Call(opts, &out, "voucherRequired")

	if err != nil {
		return *new(bool), err
	}

	out0 := *abi.ConvertType(out[0], new(bool)).(*bool)

	return out0, err

}

// VoucherRequired is a free data retrieval call binding the contract method 0xef59059c.
//
// Solidity: function voucherRequired() view returns(bool)
func (_QwidSale *QwidSaleSession) VoucherRequired() (bool, error) {
	return _QwidSale.Contract.VoucherRequired(&_QwidSale.CallOpts)
}

// VoucherRequired is a free data retrieval call binding the contract method 0xef59059c.
//
// Solidity: function voucherRequired() view returns(bool)
func (_QwidSale *QwidSaleCallerSession) VoucherRequired() (bool, error) {
	return _QwidSale.Contract.VoucherRequired(&_QwidSale.CallOpts)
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

// AcceptWithIntent is a paid mutator transaction binding the contract method 0x61a3a710.
//
// Solidity: function acceptWithIntent(uint256 id, bytes32 intent) returns()
func (_QwidSale *QwidSaleTransactor) AcceptWithIntent(opts *bind.TransactOpts, id *big.Int, intent [32]byte) (*types.Transaction, error) {
	return _QwidSale.contract.Transact(opts, "acceptWithIntent", id, intent)
}

// AcceptWithIntent is a paid mutator transaction binding the contract method 0x61a3a710.
//
// Solidity: function acceptWithIntent(uint256 id, bytes32 intent) returns()
func (_QwidSale *QwidSaleSession) AcceptWithIntent(id *big.Int, intent [32]byte) (*types.Transaction, error) {
	return _QwidSale.Contract.AcceptWithIntent(&_QwidSale.TransactOpts, id, intent)
}

// AcceptWithIntent is a paid mutator transaction binding the contract method 0x61a3a710.
//
// Solidity: function acceptWithIntent(uint256 id, bytes32 intent) returns()
func (_QwidSale *QwidSaleTransactorSession) AcceptWithIntent(id *big.Int, intent [32]byte) (*types.Transaction, error) {
	return _QwidSale.Contract.AcceptWithIntent(&_QwidSale.TransactOpts, id, intent)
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

// ClaimRefund is a paid mutator transaction binding the contract method 0xcec03ce3.
//
// Solidity: function claimRefund(uint256 id, address recipient) returns()
func (_QwidSale *QwidSaleTransactor) ClaimRefund(opts *bind.TransactOpts, id *big.Int, recipient common.Address) (*types.Transaction, error) {
	return _QwidSale.contract.Transact(opts, "claimRefund", id, recipient)
}

// ClaimRefund is a paid mutator transaction binding the contract method 0xcec03ce3.
//
// Solidity: function claimRefund(uint256 id, address recipient) returns()
func (_QwidSale *QwidSaleSession) ClaimRefund(id *big.Int, recipient common.Address) (*types.Transaction, error) {
	return _QwidSale.Contract.ClaimRefund(&_QwidSale.TransactOpts, id, recipient)
}

// ClaimRefund is a paid mutator transaction binding the contract method 0xcec03ce3.
//
// Solidity: function claimRefund(uint256 id, address recipient) returns()
func (_QwidSale *QwidSaleTransactorSession) ClaimRefund(id *big.Int, recipient common.Address) (*types.Transaction, error) {
	return _QwidSale.Contract.ClaimRefund(&_QwidSale.TransactOpts, id, recipient)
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

// PayBookedRefund is a paid mutator transaction binding the contract method 0xb8c37697.
//
// Solidity: function payBookedRefund(uint256 id, address recipient) returns()
func (_QwidSale *QwidSaleTransactor) PayBookedRefund(opts *bind.TransactOpts, id *big.Int, recipient common.Address) (*types.Transaction, error) {
	return _QwidSale.contract.Transact(opts, "payBookedRefund", id, recipient)
}

// PayBookedRefund is a paid mutator transaction binding the contract method 0xb8c37697.
//
// Solidity: function payBookedRefund(uint256 id, address recipient) returns()
func (_QwidSale *QwidSaleSession) PayBookedRefund(id *big.Int, recipient common.Address) (*types.Transaction, error) {
	return _QwidSale.Contract.PayBookedRefund(&_QwidSale.TransactOpts, id, recipient)
}

// PayBookedRefund is a paid mutator transaction binding the contract method 0xb8c37697.
//
// Solidity: function payBookedRefund(uint256 id, address recipient) returns()
func (_QwidSale *QwidSaleTransactorSession) PayBookedRefund(id *big.Int, recipient common.Address) (*types.Transaction, error) {
	return _QwidSale.Contract.PayBookedRefund(&_QwidSale.TransactOpts, id, recipient)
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

// QwidSaleRefundClaimedIterator is returned from FilterRefundClaimed and is used to iterate over the raw logs and unpacked data for RefundClaimed events raised by the QwidSale contract.
type QwidSaleRefundClaimedIterator struct {
	Event *QwidSaleRefundClaimed // Event containing the contract specifics and raw log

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
func (it *QwidSaleRefundClaimedIterator) Next() bool {
	// If the iterator failed, stop iterating
	if it.fail != nil {
		return false
	}
	// If the iterator completed, deliver directly whatever's available
	if it.done {
		select {
		case log := <-it.logs:
			it.Event = new(QwidSaleRefundClaimed)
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
		it.Event = new(QwidSaleRefundClaimed)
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
func (it *QwidSaleRefundClaimedIterator) Error() error {
	return it.fail
}

// Close terminates the iteration process, releasing any pending underlying
// resources.
func (it *QwidSaleRefundClaimedIterator) Close() error {
	it.sub.Unsubscribe()
	return nil
}

// QwidSaleRefundClaimed represents a RefundClaimed event raised by the QwidSale contract.
type QwidSaleRefundClaimed struct {
	Id        *big.Int
	Recipient common.Address
	Amount    *big.Int
	Raw       types.Log // Blockchain specific contextual infos
}

// FilterRefundClaimed is a free log retrieval operation binding the contract event 0xf3f402280ef0a7905e124aa621b65eaeb2725c343e8b36d398ed78c29daf285c.
//
// Solidity: event RefundClaimed(uint256 indexed id, address indexed recipient, uint256 amount)
func (_QwidSale *QwidSaleFilterer) FilterRefundClaimed(opts *bind.FilterOpts, id []*big.Int, recipient []common.Address) (*QwidSaleRefundClaimedIterator, error) {

	var idRule []interface{}
	for _, idItem := range id {
		idRule = append(idRule, idItem)
	}
	var recipientRule []interface{}
	for _, recipientItem := range recipient {
		recipientRule = append(recipientRule, recipientItem)
	}

	logs, sub, err := _QwidSale.contract.FilterLogs(opts, "RefundClaimed", idRule, recipientRule)
	if err != nil {
		return nil, err
	}
	return &QwidSaleRefundClaimedIterator{contract: _QwidSale.contract, event: "RefundClaimed", logs: logs, sub: sub}, nil
}

// WatchRefundClaimed is a free log subscription operation binding the contract event 0xf3f402280ef0a7905e124aa621b65eaeb2725c343e8b36d398ed78c29daf285c.
//
// Solidity: event RefundClaimed(uint256 indexed id, address indexed recipient, uint256 amount)
func (_QwidSale *QwidSaleFilterer) WatchRefundClaimed(opts *bind.WatchOpts, sink chan<- *QwidSaleRefundClaimed, id []*big.Int, recipient []common.Address) (event.Subscription, error) {

	var idRule []interface{}
	for _, idItem := range id {
		idRule = append(idRule, idItem)
	}
	var recipientRule []interface{}
	for _, recipientItem := range recipient {
		recipientRule = append(recipientRule, recipientItem)
	}

	logs, sub, err := _QwidSale.contract.WatchLogs(opts, "RefundClaimed", idRule, recipientRule)
	if err != nil {
		return nil, err
	}
	return event.NewSubscription(func(quit <-chan struct{}) error {
		defer sub.Unsubscribe()
		for {
			select {
			case log := <-logs:
				// New log arrived, parse the event and forward to the user
				event := new(QwidSaleRefundClaimed)
				if err := _QwidSale.contract.UnpackLog(event, "RefundClaimed", log); err != nil {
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

// ParseRefundClaimed is a log parse operation binding the contract event 0xf3f402280ef0a7905e124aa621b65eaeb2725c343e8b36d398ed78c29daf285c.
//
// Solidity: event RefundClaimed(uint256 indexed id, address indexed recipient, uint256 amount)
func (_QwidSale *QwidSaleFilterer) ParseRefundClaimed(log types.Log) (*QwidSaleRefundClaimed, error) {
	event := new(QwidSaleRefundClaimed)
	if err := _QwidSale.contract.UnpackLog(event, "RefundClaimed", log); err != nil {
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
