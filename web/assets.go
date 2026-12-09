// Package web menyatukan aset konsol (template + static) ke dalam binary.
//
// Paket ini sengaja berada di root direktori web/ karena go:embed hanya bisa
// menempelkan file di dalam direktori paketnya: internal/console tidak boleh
// memakai pola "../web/static". Konsol mengimpornya sebagai web.FS.
package web

import "embed"

// FS berisi templates/ dan static/ apa adanya (tanpa hashing nama file).
//
//go:embed templates static
var FS embed.FS

// Templates adalah akar direktori template di dalam FS.
const Templates = "templates"

// Static adalah akar direktori aset di dalam FS.
const Static = "static"
