package billing

import (
	"errors"
	"strings"
	"testing"
)

func sampleStaticQRIS(t *testing.T, extraTags ...qrisTLV) string {
	t.Helper()
	var b strings.Builder
	write := func(tag, val string) {
		b.WriteString(tag)
		if len(val) < 10 {
			b.WriteByte('0')
		}
		b.WriteString(itoa(len(val)))
		b.WriteString(val)
	}
	write("00", "01")
	write("01", "11")
	write("26", "0014ID.CO.QRIS.WWW01189360091800000000010303UMI")
	write("52", "5411")
	write("53", "360")
	for _, et := range extraTags {
		write(et.tag, et.value)
	}
	write("58", "ID")
	write("59", "BANKSAL AUDIO")
	write("60", "JAKARTA")
	write("61", "12345")
	b.WriteString("6304")
	body := b.String()
	return body + CRC16CCITT(body)
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [12]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

func TestParseAndBuildDynamicQRIS(t *testing.T) {
	static := sampleStaticQRIS(t)
	info, _, err := ParseQRIS(static)
	if err != nil {
		t.Fatalf("ParseQRIS static gagal: %v", err)
	}
	if !info.Valid || info.PointOfInitiation != "11" {
		t.Fatalf("info static tidak sesuai: %+v", info)
	}
	if info.MerchantName != "BANKSAL AUDIO" || info.MerchantCity != "JAKARTA" || info.PostalCode != "12345" {
		t.Fatalf("metadata merchant salah: %+v", info)
	}
	if info.HasAmount {
		t.Fatalf("static QRIS seharusnya belum punya tag 54")
	}

	dyn, err := BuildDynamicQRIS(static, 15137)
	if err != nil {
		t.Fatalf("BuildDynamicQRIS gagal: %v", err)
	}
	dynInfo, _, err := ParseQRIS(dyn)
	if err != nil {
		t.Fatalf("ParseQRIS dynamic gagal: %v", err)
	}
	if dynInfo.PointOfInitiation != "12" {
		t.Fatalf("expected tag 01=12, got %q", dynInfo.PointOfInitiation)
	}
	if !dynInfo.HasAmount || dynInfo.RawAmount != "15137" {
		t.Fatalf("expected tag 54=15137, got %+v", dynInfo)
	}
	if dynInfo.MerchantName != "BANKSAL AUDIO" {
		t.Fatalf("merchant name berubah: %q", dynInfo.MerchantName)
	}

	// Sumber QR yang sudah punya tag 54 harus diganti, bukan digandakan.
	withOldAmt := sampleStaticQRIS(t, qrisTLV{tag: "54", value: "99000"})
	replaced, err := BuildDynamicQRIS(withOldAmt, 20456)
	if err != nil {
		t.Fatalf("BuildDynamicQRIS replace tag 54 gagal: %v", err)
	}
	repInfo, repTags, err := ParseQRIS(replaced)
	if err != nil {
		t.Fatalf("ParseQRIS replaced gagal: %v", err)
	}
	if repInfo.RawAmount != "20456" {
		t.Fatalf("nominal tag 54 seharusnya 20456, dapat %q", repInfo.RawAmount)
	}
	count54 := 0
	for _, tg := range repTags {
		if tg.tag == "54" {
			count54++
		}
	}
	if count54 != 1 {
		t.Fatalf("tag 54 terduplikasi: %d", count54)
	}
}

func TestParseQRISRejectsInvalidInputs(t *testing.T) {
	static := sampleStaticQRIS(t)
	badCRC := static[:len(static)-4] + "0000"
	if _, _, err := ParseQRIS(badCRC); !errors.Is(err, ErrInvalidQRIS) {
		t.Fatalf("bad CRC harus ditolak, got %v", err)
	}
	if _, _, err := ParseQRIS("not-a-qris"); !errors.Is(err, ErrInvalidQRIS) {
		t.Fatalf("string acak harus ditolak, got %v", err)
	}
	if _, err := BuildDynamicQRIS(static, 0); !errors.Is(err, ErrInvalidQRIS) {
		t.Fatalf("nominal 0 harus ditolak, got %v", err)
	}

	// CRC valid tapi sub-TLV merchant (tag 26) tidak memiliki GUI sub-tag 00.
	buildCustom := func(tags ...qrisTLV) string {
		var b strings.Builder
		for _, tg := range tags {
			b.WriteString(tg.tag)
			if len(tg.value) < 10 {
				b.WriteByte('0')
			}
			b.WriteString(itoa(len(tg.value)))
			b.WriteString(tg.value)
		}
		b.WriteString("6304")
		body := b.String()
		return body + CRC16CCITT(body)
	}

	badMerchant := buildCustom(
		qrisTLV{"00", "01"},
		qrisTLV{"01", "11"},
		qrisTLV{"26", "X"},
		qrisTLV{"53", "360"},
		qrisTLV{"58", "ID"},
		qrisTLV{"59", "MERCHANT"},
		qrisTLV{"60", "JAKARTA"},
	)
	if _, _, err := ParseQRIS(badMerchant); !errors.Is(err, ErrInvalidQRIS) {
		t.Fatalf("tag 26 invalid harus ditolak, got %v", err)
	}

	noName := buildCustom(
		qrisTLV{"00", "01"},
		qrisTLV{"01", "11"},
		qrisTLV{"26", "0014ID.CO.QRIS.WWW"},
		qrisTLV{"53", "360"},
		qrisTLV{"58", "ID"},
		qrisTLV{"60", "JAKARTA"},
	)
	if _, _, err := ParseQRIS(noName); !errors.Is(err, ErrInvalidQRIS) {
		t.Fatalf("missing tag 59 harus ditolak, got %v", err)
	}

	noCity := buildCustom(
		qrisTLV{"00", "01"},
		qrisTLV{"01", "11"},
		qrisTLV{"26", "0014ID.CO.QRIS.WWW"},
		qrisTLV{"53", "360"},
		qrisTLV{"58", "ID"},
		qrisTLV{"59", "MERCHANT"},
	)
	if _, _, err := ParseQRIS(noCity); !errors.Is(err, ErrInvalidQRIS) {
		t.Fatalf("missing tag 60 harus ditolak, got %v", err)
	}

	// CRC valid tapi payload melebihi batas EMVCo 512 byte.
	var bigTags []qrisTLV
	bigTags = append(bigTags,
		qrisTLV{"00", "01"},
		qrisTLV{"01", "11"},
		qrisTLV{"26", "0014ID.CO.QRIS.WWW"},
		qrisTLV{"53", "360"},
		qrisTLV{"58", "ID"},
		qrisTLV{"59", "MERCHANT"},
		qrisTLV{"60", "JAKARTA"},
	)
	for i := 0; i < 6; i++ {
		bigTags = append(bigTags, qrisTLV{"62", strings.Repeat("A", 80)})
	}
	oversized := buildCustom(bigTags...)
	if _, _, err := ParseQRIS(oversized); !errors.Is(err, ErrInvalidQRIS) {
		t.Fatalf("payload oversized (%d byte) harus ditolak, got %v", len(oversized), err)
	}

	// Tag 62 injection mempertahankan sub-tag 07 asli dan menambahkan 05 + 08 dengan CRC valid.
	withTerm := sampleStaticQRIS(t, qrisTLV{tag: "62", value: "0703A01"})
	dynMeta, err := BuildDynamicQRISWithMeta(withTerm, 25137, &QRISMeta{
		ReferenceLabel: "bf04d78b6cc66494e060d450",
		Purpose:        FormatQRISPurpose(123456789, "subscription", "pro"),
	})
	if err != nil {
		t.Fatalf("BuildDynamicQRISWithMeta gagal: %v", err)
	}
	_, metaTags, err := ParseQRIS(dynMeta)
	if err != nil {
		t.Fatalf("ParseQRIS dynMeta gagal: %v", err)
	}
	found62 := ""
	for _, tg := range metaTags {
		if tg.tag == "62" {
			found62 = tg.value
		}
	}
	if !strings.Contains(found62, "0703A01") ||
		!strings.Contains(found62, "0524bf04d78b6cc66494e060d450") ||
		!strings.Contains(found62, "0817BKS 123456789 PRO") {
		t.Fatalf("tag 62 merge tidak lengkap: %q", found62)
	}
}
