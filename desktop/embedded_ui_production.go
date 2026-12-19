//go:build production

package main

import (
	"embed"
	"io/fs"
)

// Match the entry and both types of assets explicitly so an incomplete
// production build fails at compile time instead of proxying the cloud root.
//
//go:embed all:frontend/embedded-ui frontend/embedded-ui/index.html frontend/embedded-ui/assets/*.js frontend/embedded-ui/assets/*.css
var productionFiles embed.FS

func init() {
	var err error
	embeddedUI, err = fs.Sub(productionFiles, "frontend/embedded-ui")
	if err != nil {
		panic(err)
	}
}
