package account

import (
	"os"
	"testing"
)

func TestMain(m *testing.M) {
	UseMemStoreForTest()
	os.Exit(m.Run())
}
