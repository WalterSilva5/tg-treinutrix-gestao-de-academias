// Embute o PWA no binário Go (servido pela API na mesma origem).
package front

import "embed"

//go:embed index.html evento.html sorteio.html qr.js sw.js icon.svg manifest.webmanifest
var FS embed.FS
