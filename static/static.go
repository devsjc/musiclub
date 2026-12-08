// Package static embeds the files served under /static.
package static

import "embed"

//go:embed style.css jukebox.css stats.css htmx.min.js carousel.js player.js sriracha.woff2
var FS embed.FS
