// SPDX-License-Identifier: MIT
pragma solidity ^0.8.24;

import {IQwidDeliveryBridge} from "./IQwidDeliveryBridge.sol";
import {Ownable} from "@openzeppelin/contracts/access/Ownable.sol";
import {Ownable2Step} from "@openzeppelin/contracts/access/Ownable2Step.sol";
import {Pausable} from "@openzeppelin/contracts/utils/Pausable.sol";
import {ReentrancyGuard} from "@openzeppelin/contracts/utils/ReentrancyGuard.sol";
import {Math} from "@openzeppelin/contracts/utils/math/Math.sol";
import {IERC20} from "@openzeppelin/contracts/token/ERC20/IERC20.sol";
import {IERC20Metadata} from "@openzeppelin/contracts/token/ERC20/extensions/IERC20Metadata.sol";
import {SafeERC20} from "@openzeppelin/contracts/token/ERC20/utils/SafeERC20.sol";
import {EIP712} from "@openzeppelin/contracts/utils/cryptography/EIP712.sol";
import {ECDSA} from "@openzeppelin/contracts/utils/cryptography/ECDSA.sol";
import {AggregatorV3Interface} from "@chainlink/src/v0.8/shared/interfaces/AggregatorV3Interface.sol";

/// @notice Sale of native QWID (QWD) for ETH or USDC. The buyer's payment is held
/// here until the Foundation delivers QWD on the QWID chain and the confirmer
/// confirms the delivery. QWD amounts are int64 base units (8 decimals).
interface IBoundSaleBridge { function saleContract() external view returns (address); }

contract QwidSale is Ownable2Step, Pausable, ReentrancyGuard, EIP712 {
    using SafeERC20 for IERC20;

    enum Asset { ETH, USDC }
    enum Status { None, Pending, Accepted, Confirmed, Refunded }

    struct Purchase {
        address buyer;
        bytes20 qwid;
        Asset asset;
        uint256 amountPaid;
        uint64 qwdAmount;
        uint64 createdAt;
        Status status;
    }

    event Purchased(
        uint256 indexed id, address indexed buyer, bytes20 qwid, Asset asset, uint256 amountPaid, uint64 qwdAmount
    );

    error ZeroQwidAddress();
    error StaleFeed();
    error BadFeedAnswer();
    error OutsideLimits(uint256 usd);
    error Slippage(uint64 qwd, uint64 minQwd);
    error SoldOut(uint64 qwd, uint64 remaining);
    error ZeroQwd();
    error ZeroAddress();
    error BadStatus(Status status);
    error TooLate();
    error TooEarly();
    error QwidTxReused(bytes32 qwidTxHash);
    error NotConfirmer();
    error NotBuyer();
    error TransferFailed();
    error UnsupportedUSDC();
    error NoRefundDue();
    error OnlySelf();
    mapping(uint256 => uint256) public refundDue;
    event RefundClaimed(uint256 indexed id, address indexed recipient, uint256 amount);
    error InvalidBuyerCap();
    error VoucherRequired();
    error BadVoucher();
    error VoucherExpired();
    error VoucherUsed();
    error VoucherAmount();
    error CapExceeded(uint256 bought, uint256 cap);
    error BadFeedDecimals(uint8 decimals);
    error RemainingTooLarge(uint64 remaining);

    mapping(uint256 => bytes32) public acceptIntent;
    event Accepted(uint256 indexed id);
    event Confirmed(uint256 indexed id, bytes32 qwidTxHash);
    event Refunded(uint256 indexed id, address indexed by);

    /// @dev Settlement deadline measured from purchase creation: a delivery counts only when QWID
    /// credited it before this second (the bridge's `settleDeadline`). A Pending purchase refunds from here.
    uint256 public constant REFUND_TIMEOUT = WITHDRAWAL_PERIOD + 24 hours;
    /// @dev Time after the settlement deadline to prove (or attest) a settlement made before it.
    /// `confirm` works until `REFUND_TIMEOUT + PROOF_GRACE`; an Accepted purchase refunds from there.
    uint256 public constant PROOF_GRACE = 7 days;

    IERC20 public immutable usdc;
    AggregatorV3Interface public immutable ethUsdFeed;
    AggregatorV3Interface public immutable usdcUsdFeed;
    uint256 public constant hardCapUsd = 500_000e8;
    uint256 public totalRaisedUsd;
    uint64 public immutable campaignStart;
    uint64 public immutable campaignEnd;
    error CampaignClosed();
    error InvalidExternalSale();
    event ExternalSaleRecorded(bytes32 indexed referenceId, uint256 usd);
    event ExternalSaleRefunded(bytes32 indexed referenceId, uint256 usd);
    mapping(bytes32 => uint256) public externalSaleUsd;
    mapping(bytes32 => bool) public externalSaleRefunded;
    uint64 public reservedQwd;
    uint256 public constant WITHDRAWAL_PERIOD = 14 days;

    IQwidDeliveryBridge public immutable deliveryBridge;
    error DeliveryUnproven();
    address public confirmer;
    address public treasury;

    /// @dev USD per ONE whole QWD, 8 decimals (0.10 USD = 1e7).
    uint256 public priceUsd;
    /// @dev Purchase size limits in USD (8 decimals). maxUsd == 0 means unconfigured: the sale is closed.
    uint256 public minUsd;
    uint256 public maxUsd;
    /// @dev QWD (base units) still on offer; 0 until the owner sets it. Never above int64 max
    /// (the QWID chain's amount type), so a refund adding back cannot overflow.
    uint64 public remainingQwd;
    uint64 private constant MAX_QWD = uint64(type(int64).max);
    /// @dev The USD arithmetic assumes an 8-decimal ETH/USD feed.
    uint8 private constant FEED_DECIMALS = 8;
    uint256 public maxFeedAge = 3600;

    uint256 public nextId = 1;
    mapping(uint256 => Purchase) private _purchases;
    /// @dev QWID delivery transactions already used to confirm a purchase.
    mapping(bytes32 => bool) public usedQwidTx;

    bytes32 public constant VOUCHER_TYPEHASH =
        keccak256("Voucher(address buyer,bytes20 qwid,uint256 maxUsd,uint64 expiry,uint256 nonce)");

    /// @dev Gate is on while non-zero: a purchase needs a voucher signed by this address (EIP-712).
    address public voucherSigner;
    bool public immutable voucherRequired;
    /// @dev Per-address cap on cumulative purchase USD (8 decimals); 0 = off.
    uint256 public perAddressCapUsd;
    mapping(uint256 => bool) public usedVoucherNonce;
    /// @dev Cumulative USD (8 decimals) of an address's non-refunded purchases; tracked even while the cap is off.
    mapping(address => uint256) public boughtUsd;
    /// @dev USD value of each purchase, so a refund releases exactly what the purchase added.
    mapping(uint256 => uint256) private _purchaseUsd;

    modifier onlyConfirmer() {
        if (msg.sender != confirmer) revert NotConfirmer();
        _;
    }

    constructor(
        address owner_,
        address confirmer_,
        address treasury_,
        IERC20 usdc_,
        AggregatorV3Interface ethUsdFeed_,
        AggregatorV3Interface usdcUsdFeed_,
        uint256 priceUsd_, uint64 start_, uint64 end_, IQwidDeliveryBridge bridge_, address campaignSigner, uint256 buyerCapUsd
    ) Ownable(owner_) EIP712("QwidSale", "1") {
        if (confirmer_ == address(0) || treasury_ == address(0)) revert ZeroAddress();
        if (address(bridge_).code.length == 0) revert DeliveryUnproven();
        if (campaignSigner != address(0) && IBoundSaleBridge(address(bridge_)).saleContract() != address(this)) revert DeliveryUnproven();
        deliveryBridge = bridge_;
        voucherRequired = campaignSigner != address(0);
        voucherSigner = campaignSigner;
        _setBuyerCap(buyerCapUsd);
        if (start_ >= end_ || end_ <= block.timestamp) revert CampaignClosed();
        campaignStart = start_;
        campaignEnd = end_;
        uint8 d = ethUsdFeed_.decimals();
        if (d != FEED_DECIMALS) revert BadFeedDecimals(d);
        usdcUsdFeed = usdcUsdFeed_;
        d = usdcUsdFeed_.decimals();
        if (d != FEED_DECIMALS) revert BadFeedDecimals(d);
        confirmer = confirmer_;
        treasury = treasury_;
        if (IERC20Metadata(address(usdc_)).decimals() != 6) revert UnsupportedUSDC();
        usdc = usdc_;
        ethUsdFeed = ethUsdFeed_;
        priceUsd = priceUsd_;
    }

    function purchases(uint256 id) external view returns (Purchase memory) {
        return _purchases[id];
    }

    // ---- quotes ----

    function quoteETH(uint256 weiAmount) external view returns (uint64) {
        (uint256 usd,) = _value(weiAmount, ethUsdFeed, 1e18);
        return _qwdFor(usd);
    }

    function quoteUSDC(uint256 usdcAmount) external view returns (uint64) {
        (uint256 usd,) = _value(usdcAmount, usdcUsdFeed, 1e6);
        return _qwdFor(usd);
    }

    // ---- purchases ----

    /// @param voucher `abi.encode(uint256 maxUsd, uint64 expiry, uint256 nonce, bytes signature)`; ignored while the gate is off.
    function buyWithETH(bytes20 qwid, uint64 minQwd, bytes calldata voucher)
        external
        payable
        whenNotPaused
        nonReentrant
        returns (uint256 id)
    {
        (uint256 usd, uint256 booked) = _value(msg.value, ethUsdFeed, 1e18);
        uint64 qwd = _checkAndReserve(qwid, usd, booked, minQwd, voucher);
        id = _record(qwid, Asset.ETH, msg.value, qwd, booked);
    }

    /// @param voucher see buyWithETH.
    function buyWithUSDC(bytes20 qwid, uint256 usdcAmount, uint64 minQwd, bytes calldata voucher)
        external
        whenNotPaused
        nonReentrant
        returns (uint256 id)
    {
        (uint256 usd, uint256 booked) = _value(usdcAmount, usdcUsdFeed, 1e6);
        uint64 qwd = _checkAndReserve(qwid, usd, booked, minQwd, voucher);
        id = _record(qwid, Asset.USDC, usdcAmount, qwd, booked);
        uint256 beforeBalance = usdc.balanceOf(address(this));
        usdc.safeTransferFrom(msg.sender, address(this), usdcAmount);
        if (usdc.balanceOf(address(this)) != beforeBalance + usdcAmount) revert UnsupportedUSDC();
    }

    // ---- settlement (works while paused) ----

    /// @notice Return the original payment to its buyer throughout the withdrawal period, even when paused.
    function cancelPurchase(uint256 id) external nonReentrant {
        _cancel(id, payable(msg.sender));
    }

    function cancelPurchaseTo(uint256 id, address payable recipient) external nonReentrant {
        _cancel(id, recipient);
    }

    function _cancel(uint256 id, address payable recipient) private {
        Purchase storage p = _purchases[id];
        if (msg.sender != p.buyer) revert NotBuyer();
        if (p.status != Status.Pending) revert BadStatus(p.status);
        if (block.timestamp >= uint256(p.createdAt) + WITHDRAWAL_PERIOD) revert TooLate();
        _refund(id, p, recipient);
    }

    /// @notice Accept during the delivery window (day 14 to day 15). An Accepted purchase that is not
    /// confirmed becomes refundable when the proof grace ends.
    function accept(uint256 id) external onlyConfirmer {
        _accept(id);
    }

    function acceptWithIntent(uint256 id, bytes32 intent) external onlyConfirmer {
        if (intent == 0) revert InvalidIntent();
        _accept(id);
        acceptIntent[id] = intent;
    }

    error InvalidIntent();

    function _accept(uint256 id) private {
        Purchase storage p = _purchases[id];
        if (p.status != Status.Pending) revert BadStatus(p.status);
        if (block.timestamp < uint256(p.createdAt) + WITHDRAWAL_PERIOD) revert TooEarly();
        if (block.timestamp >= uint256(p.createdAt) + REFUND_TIMEOUT) revert TooLate();
        p.status = Status.Accepted;
        emit Accepted(id);
    }

    /// @notice QWD delivered on the QWID chain in `qwidTxHash`; the payment goes to the treasury.
    function confirm(uint256 id, bytes32 qwidTxHash) external onlyConfirmer nonReentrant {
        Purchase storage p = _purchases[id];
        if (p.status != Status.Accepted) revert BadStatus(p.status);
        if (block.timestamp >= uint256(p.createdAt) + REFUND_TIMEOUT + PROOF_GRACE) revert TooLate();
        if (usedQwidTx[qwidTxHash]) revert QwidTxReused(qwidTxHash);
        if (qwidTxHash == 0 || !deliveryBridge.isSettled(address(this), id, qwidTxHash, p.qwid, p.qwdAmount,
                uint64(uint256(p.createdAt) + WITHDRAWAL_PERIOD), uint64(uint256(p.createdAt) + REFUND_TIMEOUT))) {
            revert DeliveryUnproven();
        }
        usedQwidTx[qwidTxHash] = true;
        reservedQwd -= p.qwdAmount;
        p.status = Status.Confirmed;
        emit Confirmed(id, qwidTxHash);
        _pay(p.asset, treasury, p.amountPaid);
    }

    /// @notice The Foundation declines a Pending purchase; the buyer is refunded.
    function reject(uint256 id) external onlyConfirmer nonReentrant {
        Purchase storage p = _purchases[id];
        if (p.status != Status.Pending) revert BadStatus(p.status);
        _refund(id, p, p.buyer);
    }

    /// @notice Owner override for Pending or Accepted purchases (see the bot runbook for Accepted ones).
    function ownerRefund(uint256 id) external onlyOwner nonReentrant {
        Purchase storage p = _purchases[id];
        if (p.status != Status.Pending && p.status != Status.Accepted) revert BadStatus(p.status);
        _refund(id, p, p.buyer);
    }

    /// @notice The buyer reclaims an unconfirmed purchase: a Pending one from REFUND_TIMEOUT, an Accepted
    /// one from REFUND_TIMEOUT + PROOF_GRACE (its delivery may have settled before the deadline and still
    /// be proven until then).
    function refund(uint256 id) external nonReentrant {
        _expiredRefund(id, payable(msg.sender));
    }

    function refundTo(uint256 id, address payable recipient) external nonReentrant {
        _expiredRefund(id, recipient);
    }

    function _expiredRefund(uint256 id, address payable recipient) private {
        Purchase storage p = _purchases[id];
        if (p.status != Status.Pending && p.status != Status.Accepted) revert BadStatus(p.status);
        if (msg.sender != p.buyer) revert NotBuyer();
        uint256 due = uint256(p.createdAt) + REFUND_TIMEOUT;
        if (p.status == Status.Accepted) due += PROOF_GRACE;
        if (block.timestamp < due) revert TooEarly();
        _refund(id, p, recipient);
    }

    // ---- owner ----

    error RenounceDisabled();

    /// @dev Settlement and refunds depend on the owner; renouncing would strand pending funds.
    function renounceOwnership() public view override onlyOwner {
        revert RenounceDisabled();
    }

    /// @notice Book the USD value before concluding an external sale.
    function recordExternalSale(bytes32 referenceId, uint256 usd) external onlyOwner {
        if (referenceId == 0 || usd == 0 || externalSaleUsd[referenceId] != 0) revert InvalidExternalSale();
        _countUsd(usd);
        externalSaleUsd[referenceId] = usd;
        emit ExternalSaleRecorded(referenceId, usd);
    }

    /// @notice Record a completed off-chain refund against its original booking.
    function recordExternalRefund(bytes32 referenceId) external onlyOwner {
        uint256 usd = externalSaleUsd[referenceId];
        if (usd == 0 || externalSaleRefunded[referenceId]) revert InvalidExternalSale();
        externalSaleRefunded[referenceId] = true;
        totalRaisedUsd -= usd;
        emit ExternalSaleRefunded(referenceId, usd);
    }

    function setPrice(uint256 priceUsd_) external onlyOwner {
        priceUsd = priceUsd_;
    }

    function setLimits(uint256 minUsd_, uint256 maxUsd_) external onlyOwner {
        minUsd = minUsd_;
        maxUsd = maxUsd_;
    }

    function setRemainingQwd(uint64 remaining) external onlyOwner {
        if (uint256(remaining) + reservedQwd > MAX_QWD) revert RemainingTooLarge(remaining);
        remainingQwd = remaining;
    }

    /// @notice address(0) switches the voucher gate off.
    function setVoucherSigner(address signer) external onlyOwner {
        if (voucherRequired && signer == address(0)) revert VoucherRequired();
        voucherSigner = signer;
    }

    /// @notice 0 switches the per-address cap off.
    function setPerAddressCapUsd(uint256 cap) external onlyOwner {
        _setBuyerCap(cap);
    }

    function _setBuyerCap(uint256 cap) private {
        if (voucherRequired && (cap == 0 || cap >= hardCapUsd)) revert InvalidBuyerCap();
        perAddressCapUsd = cap;
    }

    function setMaxFeedAge(uint256 age) external onlyOwner {
        maxFeedAge = age;
    }

    function setConfirmer(address confirmer_) external onlyOwner {
        if (confirmer_ == address(0)) revert ZeroAddress();
        confirmer = confirmer_;
    }

    function setTreasury(address treasury_) external onlyOwner {
        if (treasury_ == address(0)) revert ZeroAddress();
        treasury = treasury_;
    }

    function pause() external onlyOwner {
        _pause();
    }

    function unpause() external onlyOwner {
        _unpause();
    }

    // ---- internals ----

    /// @dev Effects first, then the payout; callers are nonReentrant.
    function _refund(uint256 id, Purchase storage p, address recipient) private {
        if (recipient == address(0) || recipient == address(this)) revert ZeroAddress();
        p.status = Status.Refunded;
        reservedQwd -= p.qwdAmount;
        remainingQwd += p.qwdAmount;
        totalRaisedUsd -= _purchaseUsd[id];
        boughtUsd[p.buyer] -= _purchaseUsd[id];
        emit Refunded(id, msg.sender);
        refundDue[id] = p.amountPaid;
        // Limit the automatic attempt. A failed transfer leaves the full claim
        // with the buyer and cannot undo the campaign accounting above.
        try this.payBookedRefund{gas: 150_000}(id, recipient) {} catch {}
    }

    function payBookedRefund(uint256 id, address recipient) external {
        if (msg.sender != address(this)) revert OnlySelf();
        _claimRefund(id, recipient);
    }

    function claimRefund(uint256 id, address recipient) external nonReentrant {
        if (msg.sender != _purchases[id].buyer) revert NotBuyer();
        if (recipient == address(0) || recipient == address(this)) revert ZeroAddress();
        _claimRefund(id, recipient);
    }

    function _claimRefund(uint256 id, address recipient) private {
        uint256 amount = refundDue[id];
        if (amount == 0) revert NoRefundDue();
        delete refundDue[id];
        _pay(_purchases[id].asset, recipient, amount);
        emit RefundClaimed(id, recipient, amount);
    }

    function _pay(Asset asset, address to, uint256 amount) private {
        if (asset == Asset.ETH) {
            (bool ok,) = to.call{value: amount}("");
            if (!ok) revert TransferFailed();
        } else {
            usdc.safeTransfer(to, amount);
        }
    }

    function _checkAndReserve(bytes20 qwid, uint256 usd, uint256 booked, uint64 minQwd, bytes calldata voucher)
        private
        returns (uint64 qwd)
    {
        if (qwid == bytes20(0)) revert ZeroQwidAddress();
        if (maxUsd == 0 || usd < minUsd || booked > maxUsd) revert OutsideLimits(usd);
        qwd = _qwdFor(usd);
        if (qwd < minQwd) revert Slippage(qwd, minQwd);
        if (qwd > remainingQwd) revert SoldOut(qwd, remainingQwd);
        _checkVoucher(qwid, booked, voucher);
        uint256 total = boughtUsd[msg.sender] + booked;
        uint256 cap = perAddressCapUsd;
        if (cap != 0 && total > cap) revert CapExceeded(total, cap);
        boughtUsd[msg.sender] = total;
        remainingQwd -= qwd;
        reservedQwd += qwd;
        _countUsd(booked);
    }

    function _checkVoucher(bytes20 qwid, uint256 usd, bytes calldata voucher) private {
        address signer = voucherSigner;
        if (signer == address(0)) return;
        if (voucher.length == 0) revert VoucherRequired();
        (uint256 maxUsd_, uint64 expiry, uint256 nonce, bytes memory sig) =
            abi.decode(voucher, (uint256, uint64, uint256, bytes));
        if (block.timestamp > expiry) revert VoucherExpired();
        bytes32 digest = _hashTypedDataV4(keccak256(abi.encode(VOUCHER_TYPEHASH, msg.sender, qwid, maxUsd_, expiry, nonce)));
        (address recovered, ECDSA.RecoverError err,) = ECDSA.tryRecover(digest, sig);
        if (err != ECDSA.RecoverError.NoError || recovered != signer) revert BadVoucher();
        if (usedVoucherNonce[nonce]) revert VoucherUsed();
        if (usd > maxUsd_) revert VoucherAmount();
        usedVoucherNonce[nonce] = true;
    }

    function _record(bytes20 qwid, Asset asset, uint256 amountPaid, uint64 qwd, uint256 usd)
        private
        returns (uint256 id)
    {
        id = nextId++;
        _purchaseUsd[id] = usd;
        _purchases[id] = Purchase({
            buyer: msg.sender,
            qwid: qwid,
            asset: asset,
            amountPaid: amountPaid,
            qwdAmount: qwd,
            createdAt: uint64(block.timestamp),
            status: Status.Pending
        });
        emit Purchased(id, msg.sender, qwid, asset, amountPaid, qwd);
    }

    function _countUsd(uint256 usd) private {
        if (block.timestamp < campaignStart || block.timestamp >= campaignEnd) revert CampaignClosed();
        uint256 total = totalRaisedUsd + usd;
        if (total > hardCapUsd) revert CapExceeded(total, hardCapUsd);
        totalRaisedUsd = total;
    }

    function _value(uint256 amount, AggregatorV3Interface feed, uint256 scale)
        private view returns (uint256 usd, uint256 booked)
    {
        uint256 price = _usdPrice(feed);
        usd = Math.mulDiv(amount, price, scale);
        booked = usd + (mulmod(amount, price, scale) == 0 ? 0 : 1);
    }

    function _usdPrice(AggregatorV3Interface feed) private view returns (uint256) {
        (, int256 answer,, uint256 updatedAt,) = feed.latestRoundData();
        if (answer <= 0) revert BadFeedAnswer();
        if (updatedAt == 0 || updatedAt > block.timestamp || block.timestamp - updatedAt > maxFeedAge) revert StaleFeed();
        return uint256(answer);
    }

    /// @dev Rounds down (against the buyer); the result must fit the chain's int64 amounts.
    function _qwdFor(uint256 usd) private view returns (uint64) {
        uint256 qwd = usd * 1e8 / priceUsd;
        if (qwd == 0 || qwd > uint256(MAX_QWD)) revert ZeroQwd();
        return uint64(qwd);
    }
}
