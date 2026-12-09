package console

import (
	"fmt"
	"html/template"
	"io/fs"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/efzynx/bd-addon/web"
)

// pages adalah nama file halaman (tanpa .html) yang dirender lewat layout.
// Satu set template dibuat per halaman supaya setiap file boleh mendefinisikan
// blok "page" tanpa saling menimpa.
var pages = []string{
	"portal",
	"masuk",
	"admin_ringkasan",
	"admin_keys",
	"admin_pengaturan",
	"admin_key_edit",
}

// loadPages mem-parse layout + partials + satu file halaman menjadi set
// template independen. Error berarti aset embed rusak: gagal saat boot lebih
// baik daripada halaman kosong saat runtime.
func loadPages() map[string]*template.Template {
	out := make(map[string]*template.Template, len(pages))
	for _, name := range pages {
		t, err := template.New("layout").Funcs(funcMap()).ParseFS(web.FS,
			web.Templates+"/layout.html",
			web.Templates+"/cek_result.html",
			web.Templates+"/credentials.html",
			web.Templates+"/partials/*.html",
			web.Templates+"/"+name+".html",
		)
		if err != nil {
			panic(fmt.Sprintf("console: parse template %s: %v", name, err))
		}
		out[name] = t
	}
	return out
}

// loadPartials mem-parse seluruh partial sebagai satu set untuk respons HTMX.
func loadPartials() *template.Template {
	t, err := template.New("partials").Funcs(funcMap()).ParseFS(web.FS,
		web.Templates+"/partials/*.html",
		web.Templates+"/cek_result.html",
		web.Templates+"/credentials.html",
	)
	if err != nil {
		panic(fmt.Sprintf("console: parse partial: %v", err))
	}
	return t
}

// svgIcon adalah satu ikon Material Symbols (grid 24) hasil ekstraksi
// design/icons24.json, disimpan sebagai path + ukuran kotak aslinya.
type svgIcon struct {
	d    string
	w, h float64
}

var (
	iconFile = regexp.MustCompile(`viewBox="0 0 ([0-9.]+) ([0-9.]+)"`)
	iconPath = regexp.MustCompile(`<path fill="currentColor" d="([^"]+)"/>`)
	iconSet  = loadIcons()
)

// loadIcons membaca web/static/icons/*.svg sekali saat boot. Hanya ikon yang
// benar-benar dipakai template yang ada di direktori itu.
func loadIcons() map[string]svgIcon {
	out := make(map[string]svgIcon, 40)
	entries, err := fs.ReadDir(web.FS, web.Static+"/icons")
	if err != nil {
		panic(fmt.Sprintf("console: baca ikon: %v", err))
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".svg") {
			continue
		}
		body, err := fs.ReadFile(web.FS, web.Static+"/icons/"+e.Name())
		if err != nil {
			panic(fmt.Sprintf("console: baca ikon %s: %v", e.Name(), err))
		}
		box := iconFile.FindSubmatch(body)
		path := iconPath.FindSubmatch(body)
		if len(box) != 3 || len(path) != 2 {
			panic(fmt.Sprintf("console: ikon %s tidak sesuai format", e.Name()))
		}
		w, _ := strconv.ParseFloat(string(box[1]), 64)
		h, _ := strconv.ParseFloat(string(box[2]), 64)
		name := strings.TrimSuffix(e.Name(), ".svg")
		out[name] = svgIcon{d: string(path[1]), w: w, h: h}
	}
	return out
}

// icon menulis SVG inline berukuran `size` pada skala grid 24 (sama seperti
// ICON() di design/lib.py: lebar = size*w/24). Nama ikon berasal dari konstanta
// template, bukan input pengguna; nama tak dikenal menghasilkan string kosong.
func icon(name string, size int) template.HTML {
	ic, ok := iconSet[name]
	if !ok || size <= 0 {
		return ""
	}
	w := math.Round(ic.w * float64(size) / 24)
	h := math.Round(ic.h * float64(size) / 24)
	return template.HTML(fmt.Sprintf(
		`<svg class="icon" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %s %s" width="%d" height="%d" aria-hidden="true" focusable="false"><path fill="currentColor" d="%s"/></svg>`,
		trimFloat(ic.w), trimFloat(ic.h), int(w), int(h), ic.d,
	))
}

// iconFilled memilih varian filled bila ada (dipakai untuk item nav aktif).
func iconFilled(name string, filled bool, size int) template.HTML {
	if filled {
		if _, ok := iconSet[name+"__fill"]; ok {
			return icon(name+"__fill", size)
		}
	}
	return icon(name, size)
}

func trimFloat(f float64) string {
	return strconv.FormatFloat(f, 'f', -1, 64)
}
