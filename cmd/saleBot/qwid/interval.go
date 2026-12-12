package qwid

// BlockIntervalSeconds is the chain's genesis block_time_interval, the mean
// block time the difficulty controller steers to. The bot cannot read it from
// its node (ENCR carries no interval), so its time budget counts in this
// constant, pinned to the shipped genesis configs by a test.
const BlockIntervalSeconds = 10
