//go:build !qwid_assert

package account

func AssertWriterRole() {}

func TakeWriterForTest() func() { return func() {} }
