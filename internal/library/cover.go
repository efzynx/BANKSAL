package library

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"image"
	"image/color"
	"image/jpeg"
	_ "image/png" // decoder PNG stdlib (pure Go)

	"github.com/efzynx/banksal/internal/store"
)

const (
	// maxPictureBytes membatasi ukuran blok PICTURE/covr mentah yang dibaca
	// dari berkas audio. Sampul Hi-Res Qobuz 3000×3000 biasanya 1–6 MiB.
	maxPictureBytes = 12 << 20
	// maxCoverStoredBytes adalah batas keras akhir gambar yang disimpan di DB.
	maxCoverStoredBytes = 2 << 20
	// coverReencodeThreshold: sampul JPEG/PNG di atas ukuran ini akan dikompres
	// ulang menjadi JPEG agar basis data tetap ramping dan cepat dimuat klien.
	coverReencodeThreshold = 300 << 10
	// coverMaxDim membatasi sisi terpanjang sampul yang disimpan (tajam di HiDPI,
	// tapi biasanya hanya 40–100 KiB dalam JPEG kualitas 85).
	coverMaxDim = 800
	// maxCoverPixels mencegah decompression bomb (mis. gambar 50000×50000).
	maxCoverPixels = 100_000_000
)

// sniffCoverMime memeriksa magic byte gambar yang aman disajikan sebagai sampul.
// Kita tidak pernah mempercayai string MIME dari tag berkas audio.
func sniffCoverMime(data []byte) string {
	switch {
	case len(data) >= 3 && data[0] == 0xff && data[1] == 0xd8 && data[2] == 0xff:
		return "image/jpeg"
	case len(data) >= 8 &&
		data[0] == 0x89 && data[1] == 0x50 && data[2] == 0x4e && data[3] == 0x47 &&
		data[4] == 0x0d && data[5] == 0x0a && data[6] == 0x1a && data[7] == 0x0a:
		return "image/png"
	case len(data) >= 12 &&
		string(data[0:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return "image/webp"
	default:
		return ""
	}
}

// normalizeCover memvalidasi, mengecilkan bila terlalu besar, dan menghitung
// sha256 sampul untuk deduplikasi. Mengembalikan ok=false bila bukan gambar sah.
func normalizeCover(raw []byte) (store.Cover, bool) {
	mime := sniffCoverMime(raw)
	if mime == "" {
		return store.Cover{}, false
	}

	out := raw
	outMime := mime

	if mime == "image/jpeg" || mime == "image/png" {
		cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
		if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
			return store.Cover{}, false
		}
		if int64(cfg.Width)*int64(cfg.Height) > maxCoverPixels {
			return store.Cover{}, false
		}
		tooBigDim := cfg.Width > coverMaxDim || cfg.Height > coverMaxDim
		if tooBigDim || len(raw) > coverReencodeThreshold {
			if img, _, derr := image.Decode(bytes.NewReader(raw)); derr == nil {
				if tooBigDim {
					dstW, dstH := fitDimensions(cfg.Width, cfg.Height, coverMaxDim)
					img = downscaleImage(img, dstW, dstH)
				}
				var buf bytes.Buffer
				if eerr := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); eerr == nil && buf.Len() > 0 {
					// Pakai hasil JPEG baru bila dimensi memang dikecilkan atau
					// ukurannya benar-benar lebih ramping dari aslinya.
					if tooBigDim || buf.Len() < len(raw) {
						out = buf.Bytes()
						outMime = "image/jpeg"
					}
				}
			}
		}
	}

	if len(out) == 0 || len(out) > maxCoverStoredBytes {
		return store.Cover{}, false
	}
	sum := sha256.Sum256(out)
	return store.Cover{
		Hash: hex.EncodeToString(sum[:]),
		Mime: outMime,
		Data: out,
	}, true
}

// fitDimensions menghitung ukuran baru proporsional agar sisi terpanjang = maxDim.
func fitDimensions(w, h, maxDim int) (int, int) {
	if w <= maxDim && h <= maxDim {
		return w, h
	}
	if w >= h {
		nh := h * maxDim / w
		if nh < 1 {
			nh = 1
		}
		return maxDim, nh
	}
	nw := w * maxDim / h
	if nw < 1 {
		nw = 1
	}
	return nw, maxDim
}

// downscaleImage mengecilkan gambar memakai rata-rata area (box filter) supaya
// hasil sampul tetap halus dan tajam tanpa dependensi eksternal.
func downscaleImage(src image.Image, dstW, dstH int) *image.RGBA {
	sb := src.Bounds()
	srcW := sb.Dx()
	srcH := sb.Dy()
	dst := image.NewRGBA(image.Rect(0, 0, dstW, dstH))

	for y := 0; y < dstH; y++ {
		sy0 := sb.Min.Y + y*srcH/dstH
		sy1 := sb.Min.Y + (y+1)*srcH/dstH
		if sy1 <= sy0 {
			sy1 = sy0 + 1
		}
		if sy1 > sb.Max.Y {
			sy1 = sb.Max.Y
		}
		for x := 0; x < dstW; x++ {
			sx0 := sb.Min.X + x*srcW/dstW
			sx1 := sb.Min.X + (x+1)*srcW/dstW
			if sx1 <= sx0 {
				sx1 = sx0 + 1
			}
			if sx1 > sb.Max.X {
				sx1 = sb.Max.X
			}
			var rSum, gSum, bSum, count uint64
			for sy := sy0; sy < sy1; sy++ {
				for sx := sx0; sx < sx1; sx++ {
					r, g, b, _ := src.At(sx, sy).RGBA()
					rSum += uint64(r)
					gSum += uint64(g)
					bSum += uint64(b)
					count++
				}
			}
			if count == 0 {
				continue
			}
			dst.SetRGBA(x, y, color.RGBA{
				R: uint8((rSum / count) >> 8),
				G: uint8((gSum / count) >> 8),
				B: uint8((bSum / count) >> 8),
				A: 255,
			})
		}
	}
	return dst
}
