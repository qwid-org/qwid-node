package static

import "embed"

//go:embed *.html *.js *.css *.ico fonts
var Files embed.FS
