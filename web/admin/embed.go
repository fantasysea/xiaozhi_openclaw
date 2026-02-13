package admin

import "embed"

//go:embed *.html css/*.css js/*.js
var StaticFiles embed.FS
