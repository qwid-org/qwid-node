package oqs

import (
	"fmt"
	"testing"
	"time"
)

// S5-01: the config is exactly totalLength bytes. Trailing bytes used to be
// ignored while still keying the cache, so every distinct tail added a
// permanent cache entry and a key generation.
func TestEncryptionConfigRejectsTrailingBytes(t *testing.T) {
	c := NewConfigEnc2()
	base, err := GenerateBytesFromParams(c.SigName, c.PubKeyLength, c.PrivateKeyLength, c.SignatureLength, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := FromBytesToEncryptionConfig(base); err != nil {
		t.Fatalf("the canonical encoding was rejected: %v", err)
	}
	if _, err := FromBytesToEncryptionConfig(append(append([]byte{}, base...), 0xAB)); err == nil {
		t.Fatal("an encoding with a trailing byte was accepted")
	}
}

// A config is judged by its scheme's lengths alone. The test holds the lock key
// generation takes: a check that generates a key would never end.
func TestEncryptionConfigCheckGeneratesNoKey(t *testing.T) {
	randMutex.Lock()
	defer randMutex.Unlock()
	done := make(chan string, 1)
	go func() {
		for _, name := range EnabledSigs() {
			c, err := GenerateEncConfig(name)
			if err != nil {
				done <- err.Error()
				return
			}
			if !VerifyEncConfig(c) {
				done <- name + ": its own lengths are refused"
				return
			}
			for i, change := range []func(*ConfigEnc){
				func(c *ConfigEnc) { c.PubKeyLength++ },
				func(c *ConfigEnc) { c.PrivateKeyLength-- },
				func(c *ConfigEnc) { c.SignatureLength++ },
			} {
				wrong := c
				change(&wrong)
				if VerifyEncConfig(wrong) {
					done <- fmt.Sprintf("%s: wrong length %d accepted", name, i)
					return
				}
			}
		}
		if VerifyEncConfig(ConfigEnc{SigName: "no such scheme"}) {
			done <- "an unknown scheme is accepted"
			return
		}
		done <- ""
	}()
	select {
	case s := <-done:
		if s != "" {
			t.Fatal(s)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the check waits for the key generation lock")
	}
}
