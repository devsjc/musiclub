// Package static embeds the files served under /static.
package static

import "embed"

//go:embed style.css jukebox.css htmx.min.js
var FS embed.FS
