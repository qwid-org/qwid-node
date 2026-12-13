package core_test

import (
	"errors"

	"github.com/qwid-org/qwid-node/mobile/core"
)

func asError(err error, e **core.Error) bool { return errors.As(err, e) }

func codeOf(err error) core.Code {
	var e *core.Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}
