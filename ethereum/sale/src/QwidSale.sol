// SPDX-License-Identifier: MIT
pragma solidity ^0.8.24;

import {Ownable} from "@openzeppelin/contracts/access/Ownable.sol";
import {Ownable2Step} from "@openzeppelin/contracts/access/Ownable2Step.sol";
import {Pausable} from "@openzeppelin/contracts/utils/Pausable.sol";
import {ReentrancyGuard} from "@openzeppelin/contracts/utils/ReentrancyGuard.sol";
import {IERC20} from "@openzeppelin/contracts/token/ERC20/IERC20.sol";
import {SafeERC20} from "@openzeppelin/contracts/token/ERC20/utils/SafeERC20.sol";
import {EIP712} from "@openzeppelin/contracts/utils/cryptography/EIP712.sol";
import {ECDSA} from "@openzeppelin/contracts/utils/cryptography/ECDSA.sol";
import {AggregatorV3Interface} from "@chainlink/src/v0.8/shared/interfaces/AggregatorV3Interface.sol";

/// @notice Sale of native QWID (QWD) for ETH or USDC. The buyer's payment is held
/// here until the Foundation delivers QWD on the QWID chain and the confirmer
/// confirms the delivery. QWD amounts are int64 base units (8 decimals).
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
    error VoucherRequired();
    error BadVoucher();
    error VoucherExpired();
    error VoucherUsed();
    error VoucherAmount();
    error CapExceeded(uint256 bought, uint256 cap);
    error BadFeedDecimals(uint8 decimals);
    error RemainingTooLarge(uint64 remaining);

    event Accepted(uint256 indexed id);
    event Confirmed(uint256 indexed id, bytes32 qwidTxHash);
    event Refunded(uint256 indexed id, address indexed by);

    /// @dev A Pending purchase the Foundation has not accepted within this time can be refunded by its buyer.
    uint256 public constant REFUND_TIMEOUT = 24 hours;

    IERC20 public immutable usdc;
    AggregatorV3Interface public immutable ethUsdFeed;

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
        uint256 priceUsd_
    ) Ownable(owner_) EIP712("QwidSale", "1") {
        if (confirmer_ == address(0) || treasury_ == address(0)) revert ZeroAddress();
        uint8 d = ethUsdFeed_.decimals();
        if (d != FEED_DECIMALS) revert BadFeedDecimals(d);
        confirmer = confirmer_;
        treasury = treasury_;
        usdc = usdc_;
        ethUsdFeed = ethUsdFeed_;
        priceUsd = priceUsd_;
    }

    function purchases(uint256 id) external view returns (Purchase memory) {
        return _purchases[id];
    }

    // ---- quotes ----

    function quoteETH(uint256 weiAmount) external view returns (uint64) {
        return _qwdFor(_ethToUsd(weiAmount));
    }

    function quoteUSDC(uint256 usdcAmount) external view returns (uint64) {
        return _qwdFor(_usdcToUsd(usdcAmount));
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
        uint256 usd = _ethToUsd(msg.value);
        uint64 qwd = _checkAndReserve(qwid, usd, minQwd, voucher);
        id = _record(qwid, Asset.ETH, msg.value, qwd, usd);
    }

    /// @param voucher see buyWithETH.
    function buyWithUSDC(bytes20 qwid, uint256 usdcAmount, uint64 minQwd, bytes calldata voucher)
        external
        whenNotPaused
        nonReentrant
        returns (uint256 id)
    {
        uint256 usd = _usdcToUsd(usdcAmount);
        uint64 qwd = _checkAndReserve(qwid, usd, minQwd, voucher);
        id = _record(qwid, Asset.USDC, usdcAmount, qwd, usd);
        usdc.safeTransferFrom(msg.sender, address(this), usdcAmount);
    }

    // ---- settlement (works while paused) ----

    /// @notice The Foundation commits to deliver; the buyer can no longer refund on their own.
    function accept(uint256 id) external onlyConfirmer {
        Purchase storage p = _purchases[id];
        if (p.status != Status.Pending) revert BadStatus(p.status);
        if (block.timestamp >= uint256(p.createdAt) + REFUND_TIMEOUT) revert TooLate();
        p.status = Status.Accepted;
        emit Accepted(id);
    }

    /// @notice QWD delivered on the QWID chain in `qwidTxHash`; the payment goes to the treasury.
    function confirm(uint256 id, bytes32 qwidTxHash) external onlyConfirmer nonReentrant {
        Purchase storage p = _purchases[id];
        if (p.status != Status.Accepted) revert BadStatus(p.status);
        if (usedQwidTx[qwidTxHash]) revert QwidTxReused(qwidTxHash);
        usedQwidTx[qwidTxHash] = true;
        p.status = Status.Confirmed;
        emit Confirmed(id, qwidTxHash);
        _pay(p.asset, treasury, p.amountPaid);
    }

    /// @notice The Foundation declines a Pending purchase; the buyer is refunded.
    function reject(uint256 id) external onlyConfirmer nonReentrant {
        Purchase storage p = _purchases[id];
        if (p.status != Status.Pending) revert BadStatus(p.status);
        _refund(id, p);
    }

    /// @notice Owner override for Pending or Accepted purchases (see the bot runbook for Accepted ones).
    function ownerRefund(uint256 id) external onlyOwner nonReentrant {
        Purchase storage p = _purchases[id];
        if (p.status != Status.Pending && p.status != Status.Accepted) revert BadStatus(p.status);
        _refund(id, p);
    }

    /// @notice The buyer reclaims an unaccepted purchase after REFUND_TIMEOUT.
    function refund(uint256 id) external nonReentrant {
        Purchase storage p = _purchases[id];
        if (p.status != Status.Pending) revert BadStatus(p.status);
        if (msg.sender != p.buyer) revert NotBuyer();
        if (block.timestamp < uint256(p.createdAt) + REFUND_TIMEOUT) revert TooEarly();
        _refund(id, p);
    }

    // ---- owner ----

    error RenounceDisabled();

    /// @dev Settlement and refunds depend on the owner; renouncing would strand pending funds.
    function renounceOwnership() public view override onlyOwner {
        revert RenounceDisabled();
    }

    function setPrice(uint256 priceUsd_) external onlyOwner {
        priceUsd = priceUsd_;
    }

    function setLimits(uint256 minUsd_, uint256 maxUsd_) external onlyOwner {
        minUsd = minUsd_;
        maxUsd = maxUsd_;
    }

    function setRemainingQwd(uint64 remaining) external onlyOwner {
        if (remaining > MAX_QWD) revert RemainingTooLarge(remaining);
        remainingQwd = remaining;
    }

    /// @notice address(0) switches the voucher gate off.
    function setVoucherSigner(address signer) external onlyOwner {
        voucherSigner = signer;
    }

    /// @notice 0 switches the per-address cap off.
    function setPerAddressCapUsd(uint256 cap) external onlyOwner {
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
    function _refund(uint256 id, Purchase storage p) private {
        p.status = Status.Refunded;
        // Saturating: an overflow here would block every refund.
        uint256 restored = uint256(remainingQwd) + p.qwdAmount;
        remainingQwd = restored > MAX_QWD ? MAX_QWD : uint64(restored);
        boughtUsd[p.buyer] -= _purchaseUsd[id];
        emit Refunded(id, msg.sender);
        _pay(p.asset, p.buyer, p.amountPaid);
    }

    function _pay(Asset asset, address to, uint256 amount) private {
        if (asset == Asset.ETH) {
            (bool ok,) = to.call{value: amount}("");
            if (!ok) revert TransferFailed();
        } else {
            usdc.safeTransfer(to, amount);
        }
    }

    function _checkAndReserve(bytes20 qwid, uint256 usd, uint64 minQwd, bytes calldata voucher)
        private
        returns (uint64 qwd)
    {
        if (qwid == bytes20(0)) revert ZeroQwidAddress();
        if (maxUsd == 0 || usd < minUsd || usd > maxUsd) revert OutsideLimits(usd);
        qwd = _qwdFor(usd);
        if (qwd < minQwd) revert Slippage(qwd, minQwd);
        if (qwd > remainingQwd) revert SoldOut(qwd, remainingQwd);
        _checkVoucher(qwid, usd, voucher);
        uint256 total = boughtUsd[msg.sender] + usd;
        uint256 cap = perAddressCapUsd;
        if (cap != 0 && total > cap) revert CapExceeded(total, cap);
        boughtUsd[msg.sender] = total;
        remainingQwd -= qwd;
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

    /// @dev USDC has 6 decimals, USD values 8.
    function _usdcToUsd(uint256 usdcAmount) private pure returns (uint256) {
        return usdcAmount * 100;
    }

    function _ethToUsd(uint256 weiAmount) private view returns (uint256) {
        (, int256 answer,, uint256 updatedAt,) = ethUsdFeed.latestRoundData();
        if (answer <= 0) revert BadFeedAnswer();
        if (updatedAt > block.timestamp || block.timestamp - updatedAt > maxFeedAge) revert StaleFeed();
        return weiAmount * uint256(answer) / 1e18;
    }

    /// @dev Rounds down (against the buyer); the result must fit the chain's int64 amounts.
    function _qwdFor(uint256 usd) private view returns (uint64) {
        uint256 qwd = usd * 1e8 / priceUsd;
        if (qwd == 0 || qwd > uint256(MAX_QWD)) revert ZeroQwd();
        return uint64(qwd);
    }
}
