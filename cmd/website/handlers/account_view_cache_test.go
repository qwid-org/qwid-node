package handlers

import "testing"

// resetAccountViewCaches empties the shared STAT/VALS caches around a test,
// so a reply cached by another test's node is not served to it.
func resetAccountViewCaches(t *testing.T) {
	t.Helper()
	accountViewStat.Reset()
	accountViewVals.Reset()
	t.Cleanup(func() { accountViewStat.Reset(); accountViewVals.Reset() })
}
