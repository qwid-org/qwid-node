// SPDX-License-Identifier: MIT
pragma solidity ^0.8.24;

import {Ownable} from "@openzeppelin/contracts/access/Ownable.sol";
import {Ownable2Step} from "@openzeppelin/contracts/access/Ownable2Step.sol";
import {Pausable} from "@openzeppelin/contracts/utils/Pausable.sol";
import {ReentrancyGuard} from "@openzeppelin/contracts/utils/ReentrancyGuard.sol";
import {IERC20} from "@openzeppelin/contracts/token/ERC20/IERC20.sol";
import {SafeERC20} from "@openzeppelin/contracts/token/ERC20/utils/SafeERC20.sol";
import {AggregatorV3Interface} from "@chainlink/src/v0.8/shared/interfaces/AggregatorV3Interface.sol";

/// @notice Sale of native QWID (QWD) for ETH or USDC. The buyer's payment is held
/// here until the Foundation delivers QWD on the QWID chain (settlement is added
/// in later tasks). QWD amounts are int64 base units (8 decimals).
contract QwidSale is Ownable2Step, Pausable, ReentrancyGuard {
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

    IERC20 public immutable usdc;
    AggregatorV3Interface public immutable ethUsdFeed;

    address public confirmer;
    address public treasury;

    /// @dev USD per ONE whole QWD, 8 decimals (0.10 USD = 1e7).
    uint256 public priceUsd;
    /// @dev Purchase size limits in USD (8 decimals). maxUsd == 0 means unconfigured: the sale is closed.
    uint256 public minUsd;
    uint256 public maxUsd;
    /// @dev QWD (base units) still on offer; 0 until the owner sets it.
    uint64 public remainingQwd;
    uint256 public maxFeedAge = 3600;

    uint256 public nextId = 1;
    mapping(uint256 => Purchase) private _purchases;

    constructor(
        address owner_,
        address confirmer_,
        address treasury_,
        IERC20 usdc_,
        AggregatorV3Interface ethUsdFeed_,
        uint256 priceUsd_
    ) Ownable(owner_) {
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

    /// @param voucher reserved for the optional voucher gate; ignored for now.
    function buyWithETH(bytes20 qwid, uint64 minQwd, bytes calldata voucher)
        external
        payable
        whenNotPaused
        nonReentrant
        returns (uint256 id)
    {
        voucher;
        uint64 qwd = _checkAndReserve(qwid, _ethToUsd(msg.value), minQwd);
        id = _record(qwid, Asset.ETH, msg.value, qwd);
    }

    /// @param voucher reserved for the optional voucher gate; ignored for now.
    function buyWithUSDC(bytes20 qwid, uint256 usdcAmount, uint64 minQwd, bytes calldata voucher)
        external
        whenNotPaused
        nonReentrant
        returns (uint256 id)
    {
        voucher;
        uint64 qwd = _checkAndReserve(qwid, _usdcToUsd(usdcAmount), minQwd);
        id = _record(qwid, Asset.USDC, usdcAmount, qwd);
        usdc.safeTransferFrom(msg.sender, address(this), usdcAmount);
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
        remainingQwd = remaining;
    }

    function setMaxFeedAge(uint256 age) external onlyOwner {
        maxFeedAge = age;
    }

    function setConfirmer(address confirmer_) external onlyOwner {
        confirmer = confirmer_;
    }

    function setTreasury(address treasury_) external onlyOwner {
        treasury = treasury_;
    }

    function pause() external onlyOwner {
        _pause();
    }

    function unpause() external onlyOwner {
        _unpause();
    }

    // ---- internals ----

    function _checkAndReserve(bytes20 qwid, uint256 usd, uint64 minQwd) private returns (uint64 qwd) {
        if (qwid == bytes20(0)) revert ZeroQwidAddress();
        if (maxUsd == 0 || usd < minUsd || usd > maxUsd) revert OutsideLimits(usd);
        qwd = _qwdFor(usd);
        if (qwd < minQwd) revert Slippage(qwd, minQwd);
        if (qwd > remainingQwd) revert SoldOut(qwd, remainingQwd);
        remainingQwd -= qwd;
    }

    function _record(bytes20 qwid, Asset asset, uint256 amountPaid, uint64 qwd) private returns (uint256 id) {
        id = nextId++;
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
        if (qwd == 0 || qwd > uint256(uint64(type(int64).max))) revert ZeroQwd();
        return uint64(qwd);
    }
}
