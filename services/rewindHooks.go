package services

import "sync"

// Rewind hooks (AUD-M10): node-local caches in packages that import services
// (so services cannot call them) register here to forget what they recorded
// for an abandoned branch. The rewind calls them with its target height once
// the chain is back at it.
var (
	rewindHooksMu sync.Mutex
	rewindHooks   []func(height int64)
)

// RegisterRewindHook adds f to the functions every rewind calls with its
// target height.
func RegisterRewindHook(f func(height int64)) {
	rewindHooksMu.Lock()
	rewindHooks = append(rewindHooks, f)
	rewindHooksMu.Unlock()
}

// NotifyRewind calls the registered rewind hooks with the rewind target.
func NotifyRewind(height int64) {
	rewindHooksMu.Lock()
	hooks := append([]func(int64){}, rewindHooks...)
	rewindHooksMu.Unlock()
	for _, f := range hooks {
		f(height)
	}
}
