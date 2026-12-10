package r2

import (
	"net/url"
	"strings"
	"testing"
	"time"
)

// Vektor uji resmi AWS Signature Version 4 (aws4_testsuite, dipakai juga oleh
// botocore). Nilai canonical request, string to sign, dan signature di bawah
// disalin apa adanya dari suite — implementasi diuji terhadap angka yang tidak
// kita hitung sendiri.
//
// Kredensial suite: AKIDEXAMPLE / wJalrXUtnFEMI/K7MDENG+bPxRfiCYEXAMPLEKEY,
// (perhatikan tanda "+": suite botocore memakai variant ini, sedangkan contoh
// presigned URL di dokumentasi S3 memakai variant "/" — keduanya diuji di sini),
// tanggal 20150830T123600Z, region us-east-1, service "service".
const (
	suiteAccess  = "AKIDEXAMPLE"
	suiteSecret  = "wJalrXUtnFEMI/K7MDENG+bPxRfiCYEXAMPLEKEY"
	suiteRegion  = "us-east-1"
	suiteService = "service"
	suiteAmzDate = "20150830T123600Z"
	suiteDate    = "20150830"
	// emptyPayload adalah sha256 dari body kosong.
	emptyPayload = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
)

// TestSigV4Vanilla memakai kasus get-vanilla: GET / tanpa query.
func TestSigV4Vanilla(t *testing.T) {
	wantCReq := strings.Join([]string{
		"GET",
		"/",
		"",
		"host:example.amazonaws.com",
		"x-amz-date:" + suiteAmzDate,
		"",
		"host;x-amz-date",
		emptyPayload,
	}, "\n")
	wantSTS := "bb579772317eb040ac9ed261061d46c1f17a8133879d6129b6e1c25292927e63"
	wantSig := "5fa00fa31553b73ebf1942676e86291e8372ff2a2260956d9b8aae1d763fbf31"

	if got := sha256Hex([]byte(wantCReq)); got != wantSTS {
		t.Fatalf("hash canonical request = %s, vektor AWS %s", got, wantSTS)
	}
	got := signWithService(suiteSecret, suiteRegion, suiteService, suiteDate, suiteAmzDate, wantCReq)
	if got != wantSig {
		t.Fatalf("signature = %s, mau %s", got, wantSig)
	}
}

// TestSigV4PostVanilla membuktikan metode ikut ditandatangani.
func TestSigV4PostVanilla(t *testing.T) {
	creq := strings.Join([]string{
		"POST", "/", "",
		"host:example.amazonaws.com",
		"x-amz-date:" + suiteAmzDate,
		"",
		"host;x-amz-date",
		emptyPayload,
	}, "\n")
	const wantSig = "5da7c1a2acd57cee7505fc6676e4e544621c30862966e37dddb68e92efbe5d6b"
	if got := signWithService(suiteSecret, suiteRegion, suiteService, suiteDate, suiteAmzDate, creq); got != wantSig {
		t.Fatalf("signature = %s, mau %s", got, wantSig)
	}
}

// TestSigV4HeaderValueTrim memakai kasus get-header-value-trim: AWS menciutkan
// spasi berurutan di dalam nilai header sebelum menandatangani. Kalau aturan ini
// salah, signature berbeda dan R2 menjawab 403 tanpa menjelaskan sebabnya.
func TestSigV4HeaderValueTrim(t *testing.T) {
	headers := map[string]string{
		"host":       "example.amazonaws.com",
		"my-header1": " value1 ",
		"my-header2": ` "a   b   c" `,
		"x-amz-date": suiteAmzDate,
	}
	wantHeaders := "host:example.amazonaws.com\nmy-header1:value1\nmy-header2:\"a b c\"\nx-amz-date:" + suiteAmzDate + "\n"
	if got := canonicalHeaders(headers); got != wantHeaders {
		t.Fatalf("canonical headers =\n%q\nmau\n%q", got, wantHeaders)
	}

	creq := strings.Join([]string{
		"GET", "/", "", wantHeaders,
		signedHeaders(headers),
		emptyPayload,
	}, "\n")
	const wantSig = "acc3ed3afb60bb290fc8d2dd0098b9911fcaa05412b367055dee359757a9c736"
	if got := signWithService(suiteSecret, suiteRegion, suiteService, suiteDate, suiteAmzDate, creq); got != wantSig {
		t.Fatalf("signature = %s, mau %s", got, wantSig)
	}
}

// TestSigV4QueryOrder memakai get-vanilla-query-order-key-case: query diurutkan
// berdasarkan nama, bukan urutan kemunculan.
func TestSigV4QueryOrder(t *testing.T) {
	got := canonicalQuery(url.Values{"Param2": {"value2"}, "Param1": {"value1"}})
	if got != "Param1=value1&Param2=value2" {
		t.Fatalf("query kanonik = %q", got)
	}
}

// TestPresignMatchesAWSExample memakai contoh presigned URL resmi AWS:
// bucket examplebucket, path /test.txt, 86400 detik, 2013-05-24.
// Signature yang diharapkan: aeeed9bbccd4d02ee5c0109b86d86835f995330da4c265957d157751f604d404
func TestPresignMatchesAWSExample(t *testing.T) {
	now := time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC)
	c, err := New(Config{
		AccountID: "unused",
		AccessKey: "AKIAIOSFODNN7EXAMPLE",
		SecretKey: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY",
		Bucket:    "examplebucket",
		Endpoint:  "https://examplebucket.s3.amazonaws.com",
		Region:    "us-east-1",
		Now:       func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	q, err := c.presignQuery("GET", "/test.txt", "examplebucket.s3.amazonaws.com", 86400*time.Second)
	if err != nil {
		t.Fatalf("presignQuery: %v", err)
	}
	values, err := url.ParseQuery(q)
	if err != nil {
		t.Fatalf("query tidak bisa diparse: %v", err)
	}
	const wantSig = "aeeed9bbccd4d02ee5c0109b86d86835f995330da4c265957d157751f604d404"
	if got := values.Get("X-Amz-Signature"); got != wantSig {
		t.Fatalf("signature presign = %s, mau %s (query: %s)", got, wantSig, q)
	}
	if got := values.Get("X-Amz-Credential"); got != "AKIAIOSFODNN7EXAMPLE/20130524/us-east-1/s3/aws4_request" {
		t.Fatalf("credential = %q", got)
	}
	if got := values.Get("X-Amz-Expires"); got != "86400" {
		t.Fatalf("expires = %q", got)
	}
	if got := values.Get("X-Amz-SignedHeaders"); got != "host" {
		t.Fatalf("signed headers = %q", got)
	}
}

func TestURIEncode(t *testing.T) {
	cases := map[string]string{
		"Tulus/Kelana/02. Kelana.flac": "Tulus%2FKelana%2F02.%20Kelana.flac",
		"a+b&c=d":                      "a%2Bb%26c%3Dd",
		"ruang~x_y-z.flac":             "ruang~x_y-z.flac",
	}
	for in, want := range cases {
		if got := uriEncode(in, true); got != want {
			t.Errorf("uriEncode(%q) = %q, mau %q", in, got, want)
		}
	}
	if got := uriEncode("Tulus/Kelana/x.flac", false); got != "Tulus/Kelana/x.flac" {
		t.Errorf("path tanpa encode slash = %q", got)
	}
}
