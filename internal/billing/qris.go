package billing

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

var (
	// ErrInvalidQRIS dikembalikan saat string QRIS tidak memenuhi struktur EMVCo atau CRC-16 salah.
	ErrInvalidQRIS = errors.New("billing: payload QRIS tidak valid")
)

// QRISInfo memuat ringkasan metadata aman dari string QRIS EMVCo yang sudah tervalidasi.
type QRISInfo struct {
	Valid             bool   `json:"valid"`
	PointOfInitiation string `json:"point_of_initiation,omitempty"` // 11=statis, 12=dinamis
	MerchantName      string `json:"merchant_name,omitempty"`
	MerchantCity      string `json:"merchant_city,omitempty"`
	PostalCode        string `json:"postal_code,omitempty"`
	HasAmount         bool   `json:"has_amount,omitempty"`
	RawAmount         string `json:"raw_amount,omitempty"`
}

type qrisTLV struct {
	tag   string
	value string
}

// CRC16CCITT menghitung checksum CRC-16/CCITT-FALSE (poly 0x1021, init 0xFFFF)
// sesuai spesifikasi EMVCo QRIS.
func CRC16CCITT(input string) string {
	var crc uint16 = 0xFFFF
	for i := 0; i < len(input); i++ {
		crc ^= uint16(input[i]) << 8
		for j := 0; j < 8; j++ {
			if crc&0x8000 != 0 {
				crc = (crc << 1) ^ 0x1021
			} else {
				crc <<= 1
			}
		}
	}
	return fmt.Sprintf("%04X", crc)
}

func isTwoDigits(s string) bool {
	return len(s) == 2 && s[0] >= '0' && s[0] <= '9' && s[1] >= '0' && s[1] <= '9'
}

const (
	// maxQRISPayloadBytes mengikuti batas spesifikasi EMVCo QRIS (512 byte)
	// agar payload dinamis tetap dapat di-encode dan dipindai semua aplikasi bank/e-wallet.
	maxQRISPayloadBytes = 512
	maxQRISTags         = 64
)

func parseEMVTags(payload string) ([]qrisTLV, error) {
	if len(payload) < 12 {
		return nil, fmt.Errorf("%w: terlalu pendek", ErrInvalidQRIS)
	}
	if len(payload) > maxQRISPayloadBytes {
		return nil, fmt.Errorf("%w: panjang payload melebihi %d byte", ErrInvalidQRIS, maxQRISPayloadBytes)
	}
	if strings.ContainsAny(payload, "\r\n\t") {
		return nil, fmt.Errorf("%w: mengandung karakter baris baru/tab", ErrInvalidQRIS)
	}
	return parseEMVSubTags(payload)
}

func parseEMVSubTags(payload string) ([]qrisTLV, error) {
	var tags []qrisTLV
	for i := 0; i < len(payload); {
		if len(tags) >= maxQRISTags {
			return nil, fmt.Errorf("%w: jumlah tag melebihi batas (%d)", ErrInvalidQRIS, maxQRISTags)
		}
		if i+4 > len(payload) {
			return nil, fmt.Errorf("%w: header TLV terpotong", ErrInvalidQRIS)
		}
		tag := payload[i : i+2]
		lenStr := payload[i+2 : i+4]
		if !isTwoDigits(tag) || !isTwoDigits(lenStr) {
			return nil, fmt.Errorf("%w: tag/panjang TLV bukan angka", ErrInvalidQRIS)
		}
		n, err := strconv.Atoi(lenStr)
		if err != nil || n < 0 || i+4+n > len(payload) {
			return nil, fmt.Errorf("%w: panjang nilai TLV melebihi payload", ErrInvalidQRIS)
		}
		tags = append(tags, qrisTLV{tag: tag, value: payload[i+4 : i+4+n]})
		i += 4 + n
	}
	return tags, nil
}

// ParseQRIS memvalidasi struktur EMVCo QRIS beserta checksum CRC-16 (tag 63).
func ParseQRIS(raw string) (*QRISInfo, []qrisTLV, error) {
	payload := strings.TrimSpace(raw)
	if payload == "" {
		return nil, nil, fmt.Errorf("%w: payload kosong", ErrInvalidQRIS)
	}
	tags, err := parseEMVTags(payload)
	if err != nil {
		return nil, nil, err
	}
	if len(tags) < 5 {
		return nil, nil, fmt.Errorf("%w: jumlah tag tidak lengkap", ErrInvalidQRIS)
	}
	if tags[0].tag != "00" || tags[0].value != "01" {
		return nil, nil, fmt.Errorf("%w: tag 00 harus 01", ErrInvalidQRIS)
	}
	last := tags[len(tags)-1]
	if last.tag != "63" || len(last.value) != 4 {
		return nil, nil, fmt.Errorf("%w: tag checksum 63 tidak valid", ErrInvalidQRIS)
	}
	expectedCRC := CRC16CCITT(payload[:len(payload)-4])
	if !strings.EqualFold(last.value, expectedCRC) {
		return nil, nil, fmt.Errorf("%w: checksum CRC-16 tidak cocok", ErrInvalidQRIS)
	}

	var (
		hasMerchant bool
		hasCurrency bool
		hasCountry  bool
		info        = &QRISInfo{Valid: true}
	)
	for _, t := range tags {
		num, _ := strconv.Atoi(t.tag)
		if num >= 26 && num <= 51 && t.value != "" {
			subTags, serr := parseEMVSubTags(t.value)
			if serr != nil {
				return nil, nil, fmt.Errorf("%w: sub-TLV merchant tag %s tidak valid", ErrInvalidQRIS, t.tag)
			}
			for _, st := range subTags {
				if st.tag == "00" && strings.TrimSpace(st.value) != "" {
					hasMerchant = true
					break
				}
			}
		}
		switch t.tag {
		case "01":
			info.PointOfInitiation = t.value
		case "53":
			if t.value != "360" {
				return nil, nil, fmt.Errorf("%w: mata uang QRIS harus IDR (360)", ErrInvalidQRIS)
			}
			hasCurrency = true
		case "54":
			info.HasAmount = true
			info.RawAmount = t.value
		case "58":
			if !strings.EqualFold(t.value, "ID") {
				return nil, nil, fmt.Errorf("%w: negara QRIS harus ID", ErrInvalidQRIS)
			}
			hasCountry = true
		case "59":
			info.MerchantName = strings.TrimSpace(t.value)
		case "60":
			info.MerchantCity = strings.TrimSpace(t.value)
		case "61":
			info.PostalCode = strings.TrimSpace(t.value)
		}
	}
	if !hasMerchant {
		return nil, nil, fmt.Errorf("%w: info merchant (tag 26-51 dengan sub-tag 00 GUI) tidak ditemukan", ErrInvalidQRIS)
	}
	if !hasCurrency {
		return nil, nil, fmt.Errorf("%w: tag mata uang (53) tidak ditemukan", ErrInvalidQRIS)
	}
	if !hasCountry {
		return nil, nil, fmt.Errorf("%w: tag negara (58) tidak ditemukan", ErrInvalidQRIS)
	}
	if info.MerchantName == "" {
		return nil, nil, fmt.Errorf("%w: nama merchant (tag 59) wajib ada", ErrInvalidQRIS)
	}
	if info.MerchantCity == "" {
		return nil, nil, fmt.Errorf("%w: kota merchant (tag 60) wajib ada", ErrInvalidQRIS)
	}
	return info, tags, nil
}

// BuildDynamicQRIS mengonversi QRIS statis menjadi QRIS dinamis dengan nominal
// tetap (tag 01=12, tag 54=nominal, CRC-16 baru di tag 63).
func BuildDynamicQRIS(staticRaw string, amountIDR int64) (string, error) {
	if amountIDR <= 0 {
		return "", fmt.Errorf("%w: nominal harus > 0", ErrInvalidQRIS)
	}
	_, tags, err := ParseQRIS(staticRaw)
	if err != nil {
		return "", err
	}
	amtStr := strconv.FormatInt(amountIDR, 10)
	if len(amtStr) > 13 {
		return "", fmt.Errorf("%w: nominal terlalu besar", ErrInvalidQRIS)
	}

	var (
		out      strings.Builder
		wrote01  bool
		wrote54  bool
		writeTag = func(tag, val string) error {
			if len(val) > 99 {
				return fmt.Errorf("%w: nilai tag %s melebihi 99 byte", ErrInvalidQRIS, tag)
			}
			out.WriteString(tag)
			fmt.Fprintf(&out, "%02d", len(val))
			out.WriteString(val)
			return nil
		}
	)
	for _, t := range tags {
		switch t.tag {
		case "00":
			if err := writeTag("00", t.value); err != nil {
				return "", err
			}
		case "01":
			if !wrote01 {
				if err := writeTag("01", "12"); err != nil {
					return "", err
				}
				wrote01 = true
			}
		case "54":
			// Hapus nominal lama jika QR sumber sudah memiliki tag 54.
			continue
		case "58":
			if !wrote01 {
				if err := writeTag("01", "12"); err != nil {
					return "", err
				}
				wrote01 = true
			}
			if !wrote54 {
				if err := writeTag("54", amtStr); err != nil {
					return "", err
				}
				wrote54 = true
			}
			if err := writeTag("58", t.value); err != nil {
				return "", err
			}
		case "63":
			continue
		default:
			if err := writeTag(t.tag, t.value); err != nil {
				return "", err
			}
		}
	}
	out.WriteString("6304")
	body := out.String()
	result := body + CRC16CCITT(body)
	if len(result) > maxQRISPayloadBytes {
		return "", fmt.Errorf("%w: payload QRIS dinamis melebihi %d byte", ErrInvalidQRIS, maxQRISPayloadBytes)
	}
	return result, nil
}
