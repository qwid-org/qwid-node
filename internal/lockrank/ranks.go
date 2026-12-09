// Package lockrank checks native state lock ordering in qwid_assert builds.
package lockrank

type Rank uint8

const (
	Block Rank = iota + 1
	State
	Mirror
	Native
)
