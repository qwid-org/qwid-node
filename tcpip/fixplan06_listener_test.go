package tcpip

import (
	"net"
	"strconv"
	"strings"
	"testing"
)

// G4 (fix plans 05/06): a port that cannot be bound stops the node with one
// line naming it, never a panic.
func TestListenerPortTakenIsFatalNamingThePort(t *testing.T) {
	held, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Skipf("cannot bind a test port: %v", err)
	}
	defer held.Close()
	port := held.Addr().(*net.TCPAddr).Port
	portsMutex.Lock()
	saved := Ports[SyncTopic]
	Ports[SyncTopic] = port
	portsMutex.Unlock()
	savedFatal := listenerFatal
	var msg string
	listenerFatal = func(m string) { msg = m }
	t.Cleanup(func() {
		listenerFatal = savedFatal
		portsMutex.Lock()
		Ports[SyncTopic] = saved
		portsMutex.Unlock()
	})
	StartNewListener(SyncTopic) // returns once listenerFatal returns
	if !strings.HasPrefix(msg, "FATAL:") || !strings.Contains(msg, strconv.Itoa(port)) {
		t.Fatalf("a taken port gave %q, want a FATAL line naming port %d", msg, port)
	}
}
