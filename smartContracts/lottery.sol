// SPDX-License-Identifier: MIT
pragma solidity ^0.8.4;

/// A lottery that draws its winner with the chain's own randomness.
///
/// A ticket costs 1 QWD. The first ticket of a round opens it, and it sells
/// tickets for OPEN_BLOCKS blocks. DRAW_DELAY blocks after that anyone may call
/// draw(): one ticket wins the whole pot, and its owner takes it with claim().
///
/// The RAND oracle is the precompile at 0x101. It returns the random value of
/// the block that includes the transaction, so three rules keep the draw fair:
///  1. Tickets and draw never share a block: the value does not exist yet when
///     the last ticket is sold.
///  2. Only an account may draw, not a contract. A contract could look at the
///     winner and revert until it likes the result.
///  3. Whoever sees draw() is open should call it at once. The producer of a
///     block knows the block's value before anyone else and can leave a draw
///     out of it. Keep the pots small compared with a block reward.
contract Lottery {
    address constant RAND_ORACLE = address(0x101);

    uint256 public constant TICKET = 1e8; // 1 QWD: the coin has 8 decimals
    uint256 public constant OPEN_BLOCKS = 30; // about 5 minutes
    uint256 public constant DRAW_DELAY = 2;

    uint256 public round = 1;
    uint256 public closeBlock; // last block that sells tickets; 0: no round is open
    address public lastWinner;
    mapping(uint256 => address[]) private tickets; // round => owner of each ticket
    mapping(address => uint256) public prizes; // won and not yet claimed

    event Ticket(uint256 indexed round, address indexed player);
    event Winner(uint256 indexed round, address indexed winner, uint256 prize);

    function enter() external payable {
        require(msg.value == TICKET, "a ticket costs exactly 1 QWD");
        if (closeBlock == 0) closeBlock = block.number + OPEN_BLOCKS;
        require(block.number <= closeBlock, "closed: call draw() first");
        tickets[round].push(msg.sender);
        emit Ticket(round, msg.sender);
    }

    function draw() external {
        require(msg.sender == tx.origin, "contracts may not draw");
        require(closeBlock != 0, "no tickets sold");
        require(block.number >= closeBlock + DRAW_DELAY, "too early");

        (bool ok, bytes memory out) = RAND_ORACLE.staticcall("");
        require(ok && out.length == 32, "RAND oracle unavailable");
        uint256 rand = abi.decode(out, (uint256));
        require(rand != 0, "RAND oracle not established");

        address[] storage sold = tickets[round];
        address winner = sold[uint256(keccak256(abi.encode(rand, address(this), round))) % sold.length];
        uint256 prize = sold.length * TICKET;

        prizes[winner] += prize;
        lastWinner = winner;
        emit Winner(round, winner, prize);
        round++;
        closeBlock = 0;
    }

    function claim() external {
        uint256 prize = prizes[msg.sender];
        require(prize > 0, "nothing to claim");
        prizes[msg.sender] = 0; // before the transfer, so claim() cannot be re-entered
        (bool ok, ) = msg.sender.call{value: prize}("");
        require(ok, "transfer failed");
    }

    function ticketsSold() external view returns (uint256) {
        return tickets[round].length;
    }
}
