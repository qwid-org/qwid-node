package tcpip

import "testing"

// Test-only setters of package globals that production goroutines read
// under a lock: a goroutine of an earlier test (a listener, a dial
// lifecycle) may still read them, so they are written under the same lock.

// setHandleSpace sets the number of usable peer handles.
func setHandleSpace(n int) {
	handleMutex.Lock()
	handleSpace = n
	handleMutex.Unlock()
}

// setHandleSpaceForTest sets it for one test and restores it after.
func setHandleSpaceForTest(t *testing.T, n int) {
	t.Helper()
	handleMutex.Lock()
	saved := handleSpace
	handleMutex.Unlock()
	setHandleSpace(n)
	t.Cleanup(func() { setHandleSpace(saved) })
}

// setPortForTest points topic at port for one test and restores it after.
func setPortForTest(t *testing.T, topic [2]byte, port int) {
	t.Helper()
	portsMutex.Lock()
	saved := Ports[topic]
	Ports[topic] = port
	portsMutex.Unlock()
	t.Cleanup(func() {
		portsMutex.Lock()
		Ports[topic] = saved
		portsMutex.Unlock()
	})
}
