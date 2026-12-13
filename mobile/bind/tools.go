//go:build tools

package qwidmobile

// gomobile bind needs this package in the module that holds the bound one.
import _ "golang.org/x/mobile/bind"
