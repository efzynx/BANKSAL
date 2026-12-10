package console

import (
	"database/sql"
	"fmt"
	"html/template"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/efzynx/banksal/internal/config"
	"github.com/efzynx/banksal/internal/httpx"
	"github.com/efzynx/banksal/internal/store"
)

// pageSize adalah jumlah baris tabel admin per halaman.
const pageSize = 10

// chartDays adalah panjang deret grafik "Tren Track Harian".
const chartDays = 7

// topIPLimit adalah jumlah alamat yang ditampilkan di panel "IP paling aktif".
const topIPLimit = 4

// eventsLimit adalah jumlah baris audit yang ditampilkan di Ringkasan.
const eventsLimit = 50

// Flash adalah satu pesan yang ditampilkan sekali (setelah POST/redirect).
// Fase 4 belum mengisinya; Fase 5 tinggal mengisi Kind + Text dari sesi.
type Flash struct {
	Kind string // success | error | warning | info
	Text string
}

// Page adalah data lengkap untuk template layout. Satu halaman mengisi satu
// sub-struct; sisanya nil dan tidak dirender.
type Page struct {
	Title   string
	Nav     string // portal | admin
	Active  string // portal | ringkasan | keys | pengaturan
	Path    string
	Admin   bool
	CSRF    string // token CSRF: sesi di halaman admin, bd_csrf anonim di form publik
	Version string // versi build, ditampilkan di pill header
	Healthy bool   // hasil ping DB saat render (dot pill)
	Flash   *Flash

	Ringkasan  *RingkasanVM
	Keys       *KeysVM
	Settings   *SettingsVM
	Login      *LoginVM
	KeyEdit    *KeyEditVM
	Member     *MemberVM
	Users      *UsersVM
	Storage    *StorageVM
	StatusCode int

	// User adalah akun pemilik sesi (nama tampil + role) dan Owner adalah
	// hasil pemeriksaan peran. Keduanya kosong pada halaman tanpa sesi.
	User  *UserVM
	Owner bool

	// Uptime proses konsol, format ringkas ("3j 12m"). Ditampilkan di footer
	// sebagai pengganti "Uptime API 99,98%" pada desain: persentase uptime
	// butuh riwayat probe yang belum kita simpan, sedangkan umur proses nyata.
	Uptime string
}

// Limits adalah angka batas yang berlaku (dari tabel settings, bukan env).
type Limits struct {
	Days        int
	TracksPerIP int
	MaxPerKey   int
	BudgetGB    int
	BudgetBytes int64
	Slots       int
	KeysPerHour int
}

// ---- member (/saya) -----------------------------------------------------

// MemberVM adalah halaman "/saya": ringkasan key milik akun yang sedang masuk.
// Hanya key ber-user_id = sesi yang tampil; key lama tanpa pemilik tidak.
type MemberVM struct {
	User UserVM
	// Keys adalah seluruh key milik akun (terbaru dulu) untuk tabel ringkas.
	Keys []KeyRow
	// Issued terisi sekali saat key baru terbit (kredensial tampil sekali).
	Issued *IssuedVM
	// TracksToday dan BytesToday adalah pemakaian hari ini milik akun ini.
	TracksToday int64
	BytesToday  int64
	KeyCount    int
	ActiveCount int
	Limits      Limits
	// KPIs adalah kartu ringkas: key aktif, total key, track hari ini.
	KPIs []KPI
	// Dialog menandai panel buat key terbuka ("baru") pada halaman /saya/key.
	Dialog string
}

// UserVM adalah satu akun yang ditampilkan di panel member/admin.
type UserVM struct {
	ID       int64
	Username string
	Display  string
	Role     string
	RoleText string
	// Initial dipakai avatar teks (huruf pertama nama tampilan).
	Initial    string
	Disabled   bool
	CreatedAt  int64
	Created    string
	LastLogin  string
	IsSelf     bool
	KeyCount   int
	ActiveKeys int
}

// UsersVM adalah halaman "/admin/pengguna".
type UsersVM struct {
	Rows    []UserVM
	Count   int
	Active  int
	Owners  int
	Members int
	Limits  Limits
	KPIs    []KPI
	// SelfID adalah id akun yang sedang masuk (form tidak boleh menonaktifkan
	// diri sendiri).
	SelfID int64
}

// IssuedVM adalah kredensial yang baru terbit (ditampilkan sekali).
type IssuedVM struct {
	Plain     string
	Name      string
	Days      int
	ExpiresAt int64
}

// RingkasanVM adalah halaman admin "/admin".
type RingkasanVM struct {
	Total       int64
	Aktif       int64
	Dicabut     int64
	TracksToday int64
	UniqueIPs   int64
	BudgetUsed  int64
	BudgetTotal int64
	Limits      Limits
	KPIs        []KPI
	Series      []ChartPoint
	Peak        int64
	HasTraffic  bool
	Top         []TopVM
	// Events adalah 50 baris audit terakhir (audit §4.5).
	Events []EventVM
}

// EventVM adalah satu baris kartu "Aktivitas terakhir".
type EventVM struct {
	At     string
	Kind   string
	Tone   string
	Detail string
	// Actor adalah username pelaku bila event menyebutkannya (kolom
	// events.user_id). Kosong untuk event jalur sistem/importer.
	Actor string
}

// Delta adalah satu potongan teks kecil di bawah angka KPI.
type Delta struct {
	Text string
	Tone string
	// MobileHidden menyembunyikan segmen ini di <640 px. Desain mobile hanya
	// menampilkan "N aktif · N dicabut", tanpa segmen kedaluwarsa.
	MobileHidden bool
}

// KPI adalah satu kartu KPI di halaman ringkasan.
type KPI struct {
	Label       string
	LabelMobile string // copy lebih pendek untuk 390 px; kosong = pakai Label
	Value       string
	Icon        string
	Tone        string
	Small       bool
	Wide        bool
	Bar         int
	BarTone     string
	Meter       *MeterVM
	Deltas      []Delta
	// HideMobile menyembunyikan kartu di <640 px supaya mobile tetap 2 kartu
	// seperti desain (Total Key + Budget Hari Ini).
	HideMobile bool
}

// RevokeVM adalah isi partial "saya_revoke": satu key milik sesi + token CSRF
// form pencabutan. Dibangun oleh revokeForm supaya template member tidak perlu
// menyalin dua nilai dari konteks yang berbeda (baris dan halaman).
type RevokeVM struct {
	ID      int64
	CSRF    string
	Revoked bool
}

// BadgeVM adalah isi partial badge.
type BadgeVM struct {
	Label string
	Tone  string
	Small bool
}

// MeterVM adalah isi partial meter.
type MeterVM struct {
	Label string
	Value string
	Pct   int
	Tone  string
	Thin  bool
}

// EmptyVM adalah isi partial empty (state kosong).
type EmptyVM struct {
	Icon        string
	Title       string
	Text        string
	Large       bool
	Compact     bool
	Tight       bool
	ActionLabel string
	ActionHref  string
	ActionIcon  string
}

// ChartPoint adalah satu kolom grafik 7 hari.
type ChartPoint struct {
	Label string
	Value int64
	Bar   int // tinggi bar dalam persen (1..100)
	Tone  string
	Today bool
}

// TopVM adalah satu baris panel "IP paling aktif". ID selalu hash, karena IP
// mentah tidak pernah disimpan (docs/ARCHITECTURE.md §5).
type TopVM struct {
	ID     string
	Full   string
	Tracks int64
	Cap    int64
	Pct    int
	Tone   string
}

// KeysVM adalah halaman admin "/admin/key".
type KeysVM struct {
	Rows          []KeyRow
	Total         int
	Page          int
	Pages         int
	From          int
	To            int
	Query         string
	Status        string
	Sort          string
	Filtered      bool
	StatusOptions []Option
	SortOptions   []Option
	PrevHref      string
	NextHref      string
	Dialog        string // tambah | edit | hapus
	Target        *KeyRow
	Issued        *IssuedVM
	Limits        Limits
}

// Option adalah satu pilihan pada filter status / urutan.
type Option struct {
	Value    string
	Label    string
	Selected bool
}

// KeyRow adalah satu baris tabel/card API key.
type KeyRow struct {
	ID     int64
	Name   string
	Hint   string
	Masked string
	// CopyValue adalah nilai yang benar-benar bisa disalin klien: prefix +
	// 6 karakter hint. Key penuh tidak pernah disimpan (hanya sha256), jadi
	// tombol salin di tabel menyalin identifier ini, bukan kredensial.
	CopyValue    string
	Status       string
	Tone         string
	ExpiresAt    int64
	ExpiresLabel string
	DaysLeft     int
	// DaysTotal adalah durasi total key sejak created_at. Form Edit memakai
	// ini (bukan DaysLeft) karena store menafsirkan "hari" sebagai total:
	// menyimpan ulang sisa hari akan memendekkan masa berlaku (audit §3.2).
	DaysTotal int
	Unlimited bool
	Revoked   bool
	// Created adalah tanggal terbit (WIB) untuk kolom "Dibuat" di panel
	// member. Ditambahkan di Fase 3c: server hanya mengirim unix time, label
	// tanggal dibangun di sini supaya template tidak tahu format.
	Created string
	// QuotaText meringkas kuota harian key untuk kolom "Kuota": "Tanpa batas",
	// "Ikut kuota IP", atau "60 track · 1 GB / hari".
	QuotaText   string
	DailyTracks *int
	DailyMB     *int
	// DailyGB adalah DailyMB sebagai teks GB desimal yang bisa diketik balik
	// tanpa membesarkan nilai (1024 MB → "1", 1536 MB → "1.5").
	DailyGB string
	Slots   *int
}

// SettingsVM adalah halaman admin "/admin/pengaturan".
type SettingsVM struct {
	Limits      Limits
	BudgetUsed  int64
	BudgetTotal int64
	Feedback    *Flash
}

// LoginVM adalah halaman "/masuk".
type LoginVM struct {
	// Username adalah nilai yang diketik ulang setelah login gagal, supaya
	// pengguna tidak perlu mengetik dua kali.
	Username string
	Error    string
}

// KeyEditVM adalah halaman fallback "/admin/key/{id}".
type KeyEditVM struct {
	Row    KeyRow
	Limits Limits
}

// views memegang dependensi untuk membangun view model. Dibuat per request
// supaya "sekarang" konsisten di seluruh halaman.
type views struct {
	db  *sql.DB
	cfg *config.Config
	now time.Time
}

func newViews(db *sql.DB, cfg *config.Config) *views {
	return &views{db: db, cfg: cfg, now: time.Now()}
}

// settings membaca enam angka runtime; gagal baca = nilai default produk.
func (v *views) settings() store.Settings {
	s, err := store.LoadSettings(v.db, v.cfg)
	if err != nil {
		return store.DefaultSettings
	}
	return s
}

func limitsOf(s store.Settings) Limits {
	return Limits{
		Days:        s.DurasiMaksimalKey,
		TracksPerIP: s.KuotaPerIP,
		MaxPerKey:   s.KuotaMaksPerKey,
		BudgetGB:    s.BudgetHarian,
		BudgetBytes: int64(s.BudgetHarian) * 1 << 30,
		Slots:       s.StreamBersamaan,
		KeysPerHour: s.BuatKeyPerJam,
	}
}

func (v *views) day() string { return config.WIBDay(v.now) }

// ---- member (/saya) -----------------------------------------------------

// saya membangun ringkasan "/saya" untuk satu akun: key miliknya, pemakaian
// hari ini, dan kredensial yang baru terbit (bila ada).
func (v *views) saya(r *http.Request, u *store.User) (*Page, error) {
	keys, err := store.KeysByUser(v.db, u.ID)
	if err != nil {
		return nil, err
	}
	bytes, tracks, err := store.UsageTodayForUser(v.db, u.ID, v.day())
	if err != nil {
		return nil, err
	}

	vm := &MemberVM{
		User:        userRow(u),
		TracksToday: tracks,
		BytesToday:  bytes,
		KeyCount:    len(keys),
		Limits:      limitsOf(v.settings()),
	}
	for _, k := range keys {
		row := keyRow(k, v.now.Unix())
		vm.Keys = append(vm.Keys, row)
		if store.StatusOf(k, v.now.Unix()) == store.Aktif {
			vm.ActiveCount++
		}
	}
	vm.KPIs = []KPI{
		{Label: "Key aktif", Value: rp(vm.ActiveCount), Icon: "vpn_key", Tone: "success"},
		{Label: "Total key", Value: rp(vm.KeyCount), Icon: "key", Tone: "neutral"},
		{Label: "Track hari ini", Value: rp(vm.TracksToday), Icon: "graphic_eq", Tone: "accent"},
		{Label: "Data hari ini", Value: gb(vm.BytesToday) + " GB", Icon: "bar_chart", Tone: "neutral"},
	}
	return &Page{
		Title:  "Ringkasan Saya",
		Nav:    "saya",
		Active: "saya",
		Path:   r.URL.Path,
		Member: vm,
	}, nil
}

// sayaKeys membangun daftar key milik satu akun (halaman "/saya/key").
func (v *views) sayaKeys(r *http.Request, u *store.User) (*Page, error) {
	p, err := v.saya(r, u)
	if err != nil {
		return nil, err
	}
	p.Title = "API Key Saya"
	p.Active = "saya_key"
	if r.URL.Query().Get("dialog") == "baru" {
		p.Member.Dialog = "baru"
	}
	return p, nil
}

// usersPage membangun daftar akun untuk "/admin/pengguna".
func (v *views) usersPage(r *http.Request, selfID int64) (*Page, error) {
	users, err := store.ListUsers(v.db)
	if err != nil {
		return nil, err
	}
	vm := &UsersVM{SelfID: selfID, Limits: limitsOf(v.settings())}
	for _, u := range users {
		row := userRow(u)
		row.IsSelf = u.ID == selfID
		if keys, err := store.KeysByUser(v.db, u.ID); err == nil {
			row.KeyCount = len(keys)
			for _, k := range keys {
				if store.StatusOf(k, v.now.Unix()) == store.Aktif {
					row.ActiveKeys++
				}
			}
		}
		vm.Count++
		if !row.Disabled {
			vm.Active++
		}
		if u.Role == store.RoleOwner {
			vm.Owners++
		} else {
			vm.Members++
		}
		vm.Rows = append(vm.Rows, row)
	}
	vm.KPIs = []KPI{
		{Label: "Akun", Value: rp(vm.Count), Icon: "verified_user", Tone: "neutral"},
		{Label: "Aktif", Value: rp(vm.Active), Icon: "check_circle", Tone: "success"},
		{Label: "Owner", Value: rp(vm.Owners), Icon: "admin_panel_settings", Tone: "accent"},
		{Label: "Member", Value: rp(vm.Members), Icon: "vpn_key", Tone: "neutral"},
	}
	return &Page{
		Title:  "Pengguna",
		Nav:    "admin",
		Active: "pengguna",
		Path:   r.URL.Path,
		Admin:  true,
		Users:  vm,
	}, nil
}

// userRow memetakan satu akun ke view model. Label waktu dibangun di sini
// supaya template tidak perlu tahu format tanggal.
func userRow(u *store.User) UserVM {
	row := UserVM{
		ID:        u.ID,
		Username:  u.Username,
		Display:   u.DisplayName,
		Role:      string(u.Role),
		CreatedAt: u.CreatedAt,
		Created:   dateID(u.CreatedAt),
		Disabled:  !u.Active(),
		LastLogin: "Belum pernah",
	}
	if u.Role == store.RoleOwner {
		row.RoleText = "Owner"
	} else {
		row.RoleText = "Member"
	}
	if row.Display == "" {
		row.Display = row.Username
	}
	if initial := []rune(row.Display); len(initial) > 0 {
		row.Initial = strings.ToUpper(string(initial[0]))
	}
	if u.LastLoginAt != nil {
		row.LastLogin = dateID(*u.LastLoginAt)
	}
	return row
}

// ---- admin ringkasan ----------------------------------------------------

func (v *views) ringkasan(r *http.Request) (*Page, error) {
	s := v.settings()
	now := v.now.Unix()
	day := v.day()

	vm := &RingkasanVM{Limits: limitsOf(s)}
	if err := v.db.QueryRow(
		`SELECT COUNT(*),
		        COALESCE(SUM(CASE WHEN revoked_at IS NULL AND expires_at > ? THEN 1 ELSE 0 END), 0),
		        COALESCE(SUM(CASE WHEN revoked_at IS NOT NULL THEN 1 ELSE 0 END), 0)
		   FROM keys`, now,
	).Scan(&vm.Total, &vm.Aktif, &vm.Dicabut); err != nil {
		return nil, fmt.Errorf("console: hitung key: %w", err)
	}

	if err := v.db.QueryRow(
		`SELECT COALESCE(SUM(tracks), 0), COUNT(*) FROM usage_ip WHERE day = ?`, day,
	).Scan(&vm.TracksToday, &vm.UniqueIPs); err != nil {
		return nil, fmt.Errorf("console: hitung pemakaian: %w", err)
	}
	vm.BudgetUsed = store.GlobalBytes(v.db, day)
	vm.BudgetTotal = vm.Limits.BudgetBytes
	vm.HasTraffic = vm.TracksToday > 0

	vm.Series = v.series()
	for _, p := range vm.Series {
		if p.Value > vm.Peak {
			vm.Peak = p.Value
		}
	}
	for _, ip := range store.TopIPs(v.db, day, topIPLimit) {
		vm.Top = append(vm.Top, topRow(ip, int64(vm.Limits.TracksPerIP)))
	}
	vm.Events = v.recentEvents()

	budgetPct := pct(vm.BudgetUsed, vm.BudgetTotal)
	totalDeltas := []Delta{
		{Text: rp(vm.Aktif) + " aktif", Tone: "success-ink"},
		{Text: rp(vm.Dicabut) + " dicabut", Tone: "muted"},
	}
	// Key kedaluwarsa bukan "dicabut", jadi dihitung terpisah supaya angka KPI
	// tidak meninggalkan selisih yang tidak dijelaskan.
	if expired := vm.Total - vm.Aktif - vm.Dicabut; expired > 0 {
		totalDeltas = append(totalDeltas, Delta{Text: rp(expired) + " kedaluwarsa", Tone: "warning-ink", MobileHidden: true})
	}
	vm.KPIs = []KPI{
		{
			Label:       "Total API Key",
			LabelMobile: "Total Key",
			Value:       rp(vm.Total),
			Icon:        "vpn_key",
			Tone:        "accent",
			Deltas:      totalDeltas,
		},
		{
			Label:      "Track Hari Ini",
			Value:      rp(vm.TracksToday),
			HideMobile: true,
			Icon:       "query_stats",
			Tone:       "info",
			Deltas: []Delta{
				{Text: rp(vm.UniqueIPs) + " alamat IP unik", Tone: "muted"},
			},
		},
		{
			Label:   "Budget Hari Ini",
			Value:   gb(vm.BudgetUsed) + " / " + gb(vm.BudgetTotal) + " GB",
			Icon:    "speed",
			Tone:    "success",
			Wide:    true,
			Bar:     budgetPct,
			BarTone: "tertiary",
			Deltas: []Delta{
				{Text: decimal(float64(budgetPct), 0) + "% terpakai", Tone: "tertiary-ink"},
				{Text: "pulih 00:00 WIB", Tone: "muted"},
			},
		},
	}

	return &Page{
		Title:     "Ringkasan Admin & Penggunaan",
		Nav:       "admin",
		Active:    "ringkasan",
		Path:      r.URL.Path,
		Admin:     true,
		Ringkasan: vm,
	}, nil
}

// recentEvents membaca 50 baris audit terakhir untuk kartu "Aktivitas terakhir".
// Kegagalan baca tidak boleh menggagalkan halaman: kartu cukup kosong.
func (v *views) recentEvents() []EventVM {
	events, err := store.RecentEvents(v.db, eventsLimit)
	if err != nil {
		return nil
	}
	// Satu lookup per akun, bukan per baris: 50 event bisa berasal dari 2-3
	// akun yang sama.
	names := make(map[int64]string, 4)
	out := make([]EventVM, 0, len(events))
	for _, e := range events {
		ev := EventVM{At: eventTime(e.At)}
		ev.Kind, ev.Tone = eventLabel(e.Kind)
		if e.Detail != nil {
			ev.Detail = *e.Detail
		}
		// Event akun (user_*) mencatat akun yang menjadi sasaran, bukan pelaku,
		// jadi username-nya tidak ditampilkan sebagai "oleh …".
		if e.UserID != nil && !strings.HasPrefix(e.Kind, "user_") {
			name, ok := names[*e.UserID]
			if !ok {
				if u, err := store.UserByID(v.db, *e.UserID); err == nil {
					name = u.Username
				}
				names[*e.UserID] = name
			}
			ev.Actor = name
		}
		if e.KeyID != nil && ev.Detail == "" {
			ev.Detail = fmt.Sprintf("key #%d", *e.KeyID)
		}
		// Baris lama menulis detail "user #3 bunda (member)"; dengan username
		// pelaku ditampilkan terpisah, id internal itu hanya jadi bising.
		if strings.HasPrefix(ev.Detail, "user #") {
			ev.Detail = ""
		}
		out = append(out, ev)
	}
	return out
}

// eventLabel menerjemahkan jenis event jadi teks manusia + tone badge.
// Jenis yang tidak dikenal ditampilkan apa adanya — lebih jujur daripada
// menyembunyikannya, tapi setiap jenis yang kita tulis sendiri harus punya
// label di sini.
func eventLabel(kind string) (label, tone string) {
	switch kind {
	case "create":
		return "Key dibuat", "neutral"
	case "revoke", "revoke_portal":
		return "Key dicabut", "warning"
	case "revoke_all":
		return "Semua key dicabut", "warning"
	case "restore":
		return "Key dipulihkan", "success"
	case "delete":
		return "Key dihapus", "error"
	case "update":
		return "Key diubah", "neutral"
	case "user_create":
		return "Akun dibuat", "success"
	case "user_disable":
		return "Akun dinonaktifkan", "warning"
	case "user_password":
		return "Sandi direset", "warning"
	case "import":
		return "Impor pustaka", "neutral"
	case "import_notag":
		return "Impor tanpa tag", "warning"
	case "object_index":
		return "Objek diindeks", "success"
	case "object_index_bulk":
		return "Indeks massal", "success"
	default:
		return kind, "neutral"
	}
}

// eventTime memformat waktu event dalam WIB: "9 Des 2026, 16:34".
func eventTime(unix int64) string {
	if unix <= 0 {
		return "—"
	}
	t := time.Unix(unix, 0).In(config.WIB)
	return fmt.Sprintf("%d %s %d, %02d:%02d", t.Day(), monthID[int(t.Month())-1], t.Year(), t.Hour(), t.Minute())
}

// series membangun 7 kolom grafik; tinggi bar dinormalisasi terhadap nilai
// tertinggi supaya grafik tetap terbaca walau angkanya kecil.
func (v *views) series() []ChartPoint {
	days := store.UsageSeries(v.db, chartDays, v.now)
	var max int64
	for _, d := range days {
		if d.Tracks > max {
			max = d.Tracks
		}
	}
	out := make([]ChartPoint, 0, len(days))
	last := len(days) - 1
	today := v.day()
	for i, d := range days {
		p := ChartPoint{Label: weekdayID(d.Day), Value: d.Tracks, Tone: "muted"}
		if d.Day == today || i == last {
			p.Label = "Hari Ini"
			p.Today = true
			p.Tone = "today"
		} else if max > 0 && d.Tracks*10 >= max*8 {
			p.Tone = "accent-strong"
		} else if max > 0 && d.Tracks*10 >= max*5 {
			p.Tone = "accent-mid"
		} else if d.Tracks > 0 {
			p.Tone = "accent"
		}
		if max > 0 {
			p.Bar = int(math.Round(float64(d.Tracks) / float64(max) * 100))
			if p.Bar < 3 {
				p.Bar = 3
			}
		} else {
			p.Bar = 3
		}
		out = append(out, p)
	}
	return out
}

func topRow(ip store.IPUsage, cap int64) TopVM {
	tone := "tertiary"
	if cap > 0 {
		ratio := float64(ip.Tracks) / float64(cap)
		switch {
		case ratio >= 0.9:
			tone = "warning"
		case ratio >= 0.6:
			tone = "accent"
		case ratio < 0.35:
			tone = "success"
		}
	}
	return TopVM{
		ID:     shortHash(ip.IPHash),
		Full:   ip.IPHash,
		Tracks: ip.Tracks,
		Cap:    cap,
		Pct:    pct(ip.Tracks, cap),
		Tone:   tone,
	}
}

// ---- admin api key ------------------------------------------------------

func (v *views) keysPage(r *http.Request) (*Page, error) {
	s := v.settings()
	lim := limitsOf(s)
	q := r.URL.Query()

	vm := &KeysVM{
		Limits:        lim,
		Query:         strings.TrimSpace(q.Get("q")),
		Status:        normalStatus(q.Get("status")),
		Sort:          normalSort(q.Get("sort")),
		StatusOptions: statusOptions(q.Get("status")),
		SortOptions:   sortOptions(q.Get("sort")),
	}
	vm.Filtered = vm.Query != "" || vm.Status != ""
	vm.Page = clampInt(atoi(q.Get("page")), 1, 1_000_000)

	opts := store.ListOpts{
		Query:  vm.Query,
		Status: store.Status(vm.Status),
		Sort:   vm.Sort,
		Limit:  pageSize,
		Offset: (vm.Page - 1) * pageSize,
	}
	list, total, err := store.ListKeys(v.db, opts)
	if err != nil {
		return nil, fmt.Errorf("console: daftar key: %w", err)
	}
	vm.Total = total
	vm.Pages = (total + pageSize - 1) / pageSize
	if vm.Pages == 0 {
		vm.Pages = 1
	}
	if vm.Page > vm.Pages {
		vm.Page = vm.Pages
	}
	for _, k := range list {
		vm.Rows = append(vm.Rows, keyRow(k, v.now.Unix()))
	}
	if n := len(vm.Rows); n > 0 {
		vm.From = (vm.Page-1)*pageSize + 1
		vm.To = vm.From + n - 1
	}
	vm.PrevHref = v.pageHref(r, vm.Page-1, vm.Pages)
	vm.NextHref = v.pageHref(r, vm.Page+1, vm.Pages)

	switch q.Get("dialog") {
	case "tambah":
		vm.Dialog = "tambah"
	case "hapus":
		if id := atoi64(q.Get("id")); id > 0 {
			if k, err := store.FindByID(v.db, id); err == nil {
				row := keyRow(k, v.now.Unix())
				vm.Target = &row
				vm.Dialog = "hapus"
			}
		}
	}

	return &Page{
		Title:  "API Key",
		Nav:    "admin",
		Active: "keys",
		Path:   r.URL.Path,
		Admin:  true,
		Keys:   vm,
	}, nil
}

// pageHref membangun ulang URL pager dengan filter yang sedang aktif.
func (v *views) pageHref(r *http.Request, page, pages int) string {
	if page < 1 || page > pages {
		return ""
	}
	q := url.Values{}
	for _, k := range []string{"q", "status", "sort"} {
		if val := r.URL.Query().Get(k); val != "" {
			q.Set(k, val)
		}
	}
	q.Set("page", strconv.Itoa(page))
	return r.URL.Path + "?" + q.Encode()
}

func keyRow(k *store.Key, now int64) KeyRow {
	st := store.StatusOf(k, now)
	tone := "success"
	switch st {
	case store.Dicabut:
		tone = "error"
	case store.Kedaluwarsa:
		tone = "warning"
	}
	row := KeyRow{
		ID:           k.ID,
		Name:         k.Note,
		Hint:         k.Hint,
		Masked:       maskKey(k.Hint),
		CopyValue:    maskKeyCopy(k.Hint),
		Status:       statusLabel(st, k.Unlimited),
		Tone:         tone,
		ExpiresAt:    k.ExpiresAt,
		ExpiresLabel: dateID(k.ExpiresAt),
		DaysLeft:     daysLeft(k.ExpiresAt),
		DaysTotal:    daysTotal(k.CreatedAt, k.ExpiresAt),
		Unlimited:    k.Unlimited,
		Revoked:      k.RevokedAt != nil,
		Created:      dateID(k.CreatedAt),
		QuotaText:    quotaText(k),
		DailyTracks:  k.DailyTracks,
		DailyMB:      k.DailyMB,
		DailyGB:      gbLabel(k.DailyMB),
		Slots:        k.Slots,
	}
	if st == store.Aktif && k.Unlimited {
		row.Tone = "neutral"
	}
	if row.Name == "" {
		row.Name = "Tanpa nama"
	}
	return row
}

// quotaText meringkas kuota harian satu key untuk kolom "Kuota" di panel
// member. daily_tracks/daily_mb NULL berarti key ikut kuota per alamat IP di
// setelan panel — bukan tanpa batas, jadi copy-nya harus jujur soal itu.
func quotaText(k *store.Key) string {
	if k == nil {
		return "—"
	}
	if k.Unlimited {
		return "Tanpa batas"
	}
	parts := make([]string, 0, 2)
	if k.DailyTracks != nil && *k.DailyTracks > 0 {
		parts = append(parts, rp(*k.DailyTracks)+" track")
	}
	if label := gbLabel(k.DailyMB); label != "" {
		parts = append(parts, label+" GB")
	}
	if len(parts) == 0 {
		return "Ikut kuota IP"
	}
	return strings.Join(parts, " · ") + " / hari"
}

func statusOptions(current string) []Option {
	cur := normalStatus(current)
	out := make([]Option, 0, 4)
	for _, o := range []Option{
		{Value: "", Label: "Semua Status"},
		{Value: string(store.Aktif), Label: "Aktif"},
		{Value: string(store.Kedaluwarsa), Label: "Kedaluwarsa"},
		{Value: string(store.Dicabut), Label: "Dicabut"},
	} {
		o.Selected = o.Value == cur
		out = append(out, o)
	}
	return out
}

func sortOptions(current string) []Option {
	cur := normalSort(current)
	out := make([]Option, 0, 3)
	for _, o := range []Option{
		{Value: "terbaru", Label: "Urut: terbaru"},
		{Value: "terlama", Label: "Urut: terlama"},
		{Value: "nama", Label: "Urut: nama"},
	} {
		o.Selected = o.Value == cur
		out = append(out, o)
	}
	return out
}

func normalStatus(s string) string {
	switch store.Status(strings.TrimSpace(s)) {
	case store.Aktif, store.Dicabut, store.Kedaluwarsa:
		return strings.TrimSpace(s)
	}
	return ""
}

func normalSort(s string) string {
	switch strings.TrimSpace(s) {
	case "terlama", "nama":
		return strings.TrimSpace(s)
	}
	return "terbaru"
}

// ---- admin pengaturan ---------------------------------------------------

func (v *views) settingsPage(r *http.Request) *Page {
	s := v.settings()
	lim := limitsOf(s)
	vm := &SettingsVM{
		Limits:      lim,
		BudgetUsed:  store.GlobalBytes(v.db, v.day()),
		BudgetTotal: lim.BudgetBytes,
	}
	if f := flashFromQuery(r); f != nil {
		vm.Feedback = f
	}
	return &Page{
		Title:    "Pengaturan",
		Nav:      "admin",
		Active:   "pengaturan",
		Path:     r.URL.Path,
		Admin:    true,
		Settings: vm,
	}
}

// flashFromQuery adalah pintu pratinjau Fase 4 untuk tiga state feedback
// pengaturan (copy diambil apa adanya dari halaman 03 States). Fase 5
// menggantinya dengan Flash dari hasil POST.
func flashFromQuery(r *http.Request) *Flash {
	switch r.URL.Query().Get("flash") {
	case "simpan":
		return &Flash{Kind: "success", Text: "Pengaturan disimpan. Berlaku untuk request berikutnya."}
	case "invalid":
		return &Flash{Kind: "error", Text: "Durasi maksimal tidak boleh lebih dari 30 hari. Nilai lama dipakai."}
	case "belum":
		return &Flash{Kind: "info", Text: "Ada perubahan yang belum disimpan."}
	}
	return nil
}

// ---- login --------------------------------------------------------------

// login membangun form /masuk. Isi field dan pesan galat diisi handler lewat
// renderLoginError; di sini hanya kerangka kosong.
func (v *views) login(r *http.Request) *Page {
	return &Page{
		Title:  "Masuk",
		Nav:    "masuk",
		Active: "masuk",
		Path:   r.URL.Path,
		Login:  &LoginVM{},
	}
}

// ---- admin key edit (halaman fallback tanpa JS) -------------------------

func (v *views) keyEdit(r *http.Request, id int64) (*Page, error) {
	k, err := store.FindByID(v.db, id)
	if err != nil {
		return nil, err
	}
	row := keyRow(k, v.now.Unix())
	return &Page{
		Title:   "Edit API Key",
		Nav:     "admin",
		Active:  "keys",
		Path:    r.URL.Path,
		Admin:   true,
		KeyEdit: &KeyEditVM{Row: row, Limits: limitsOf(v.settings())},
	}, nil
}

// ---- formatting helpers (dipakai template) ------------------------------

// rp memformat bilangan bulat dengan pemisah ribuan titik (id-ID). Menerima
// int maupun int64 supaya template bisa memakainya langsung pada field mana pun.
func rp(v any) string {
	var n int64
	switch t := v.(type) {
	case int:
		n = int64(t)
	case int32:
		n = int64(t)
	case int64:
		n = t
	case uint:
		n = int64(t)
	case uint32:
		n = int64(t)
	case uint64:
		n = int64(t)
	default:
		return fmt.Sprint(v)
	}
	s := strconv.FormatInt(n, 10)
	neg := strings.HasPrefix(s, "-")
	if neg {
		s = s[1:]
	}
	var b strings.Builder
	if neg {
		b.WriteByte('-')
	}
	for i := 0; i < len(s); i++ {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte('.')
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// rk memformat angka grafik: di bawah 1000 apa adanya, di atasnya satu desimal
// dengan akhiran k dan koma desimal (id-ID).
func rk(n int64) string {
	if n < 1000 {
		return rp(n)
	}
	v := float64(n) / 1000
	// Titik, bukan koma: desain menulis "3.4k" pada label grafik. Nilai uang
	// dan byte tetap memakai koma lewat decimal().
	return strconv.FormatFloat(v, 'f', 1, 64) + "k"
}

// uptimeText memformat umur proses jadi ringkas: "5m", "3j 12m", "2h 4j".
func uptimeText(d time.Duration) string {
	if d < time.Minute {
		return "baru saja"
	}
	total := int(d / time.Minute)
	days := total / (60 * 24)
	hours := (total / 60) % 24
	mins := total % 60
	switch {
	case days > 0 && hours > 0:
		return strconv.Itoa(days) + "h " + strconv.Itoa(hours) + "j"
	case days > 0:
		return strconv.Itoa(days) + "h"
	case hours > 0 && mins > 0:
		return strconv.Itoa(hours) + "j " + strconv.Itoa(mins) + "m"
	case hours > 0:
		return strconv.Itoa(hours) + "j"
	default:
		return strconv.Itoa(mins) + "m"
	}
}

// gb memformat byte sebagai GB: satu desimal ("8,4"), tanpa desimal kalau
// nilainya bulat ("20") supaya cocok dengan copy "8,4 / 20 GB".
func gb(b int64) string {
	return byteAmount(b, 1<<30)
}

// mb memformat byte sebagai MB dengan aturan desimal yang sama.
func mb(b int64) string {
	return byteAmount(b, 1<<20)
}

func byteAmount(b, unit int64) string {
	v := float64(b) / float64(unit)
	if v == math.Trunc(v) {
		return strconv.FormatInt(int64(v), 10)
	}
	return decimal(v, 1)
}

func decimal(v float64, digits int) string {
	s := strconv.FormatFloat(v, 'f', digits, 64)
	return strings.Replace(s, ".", ",", 1)
}

// pct menghitung persentase 0..100 yang dibulatkan.
func pct(part, whole int64) int {
	if whole <= 0 {
		return 0
	}
	p := int(math.Round(float64(part) * 100 / float64(whole)))
	if p < 0 {
		return 0
	}
	if p > 100 {
		return 100
	}
	return p
}

var monthID = [...]string{"Jan", "Feb", "Mar", "Apr", "Mei", "Jun", "Jul", "Agu", "Sep", "Okt", "Nov", "Des"}

// dateID memformat unix detik sebagai "4 Jan 2027" pada zona WIB.
func dateID(unix int64) string {
	if unix <= 0 {
		return "—"
	}
	t := time.Unix(unix, 0).In(config.WIB)
	return fmt.Sprintf("%d %s %d", t.Day(), monthID[int(t.Month())-1], t.Year())
}

// daysTotal adalah durasi total key dalam hari sejak created_at. Angka ini yang
// dirender ke form Edit: store menafsirkan "hari" sebagai total, bukan sisa.
func daysTotal(created, expires int64) int {
	if created <= 0 || expires <= created {
		return 0
	}
	return int((expires - created + store.DaySeconds - 1) / store.DaySeconds)
}

// gbLabel merender MB sebagai teks GB desimal tanpa kehilangan presisi
// (1024 MB → "1", 1536 MB → "1.5"), sehingga render → POST mengembalikan
// nilai yang sama persis.
func gbLabel(mb *int) string {
	if mb == nil || *mb <= 0 {
		return ""
	}
	return strconv.FormatFloat(float64(*mb)/1024, 'f', -1, 64)
}

// daysLeft mengembalikan sisa hari (dibulatkan ke atas) menuju kedaluwarsa.
func daysLeft(unix int64) int {
	if unix <= 0 {
		return 0
	}
	d := time.Until(time.Unix(unix, 0))
	if d <= 0 {
		return 0
	}
	return int(math.Ceil(d.Hours() / 24))
}

// statusLabel memetakan status store ke copy badge (03 Components).
func statusLabel(s store.Status, unlimited bool) string {
	if unlimited {
		return "Tanpa Kuota"
	}
	switch s {
	case store.Aktif:
		return "Aktif"
	case store.Dicabut:
		return "Dicabut"
	default:
		return "Kedaluwarsa"
	}
}

// maskKey menampilkan key dalam bentuk tersamarkan. Database hanya menyimpan
// hint 6 karakter setelah prefix, jadi sisa nilainya tidak bisa ditampilkan.
func maskKey(hint string) string {
	hint = strings.TrimSpace(hint)
	if hint == "" {
		return "bd_live_…"
	}
	return "bd_live_" + hint + "…"
}

// maskKeyCopy mengembalikan identifier yang bisa disalin: prefix + hint tanpa
// elipsis. Kredensial utuh tidak tersedia di server (hanya sha256 + 6 karakter
// hint), sehingga tombol salin di tabel menyalin identifier ini.
func maskKeyCopy(hint string) string {
	hint = strings.TrimSpace(hint)
	if hint == "" {
		return "bd_live_"
	}
	return "bd_live_" + hint
}

// shortHash memendekkan ip_hash untuk ditampilkan (IP mentah tidak disimpan).
func shortHash(h string) string {
	if len(h) <= 12 {
		return h
	}
	return h[:12] + "…"
}

func weekdayID(day string) string {
	t, err := time.ParseInLocation("2006-01-02", day, config.WIB)
	if err != nil {
		return day
	}
	return [...]string{"Min", "Sen", "Sel", "Rab", "Kam", "Jum", "Sab"}[int(t.Weekday())]
}

// retryText mengubah sisa detik sampai 00:00 WIB menjadi "6 jam 12 menit".
func retryText(now time.Time) string {
	secs := config.SecondsToWIBMidnight(now)
	h, m := secs/3600, (secs%3600)/60
	switch {
	case h > 0 && m > 0:
		return fmt.Sprintf("%d jam %d menit", h, m)
	case h > 0:
		return fmt.Sprintf("%d jam", h)
	case m > 0:
		return fmt.Sprintf("%d menit", m)
	default:
		return "kurang dari 1 menit"
	}
}

func (v *views) clientIP(r *http.Request) string {
	if v == nil || v.cfg == nil {
		return httpx.ClientIP(r, nil)
	}
	return httpx.ClientIP(r, v.cfg.TrustedNets)
}

func atoi(s string) int {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		return 0
	}
	return n
}

func atoi64(s string) int64 {
	n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil {
		return 0
	}
	return n
}

func clampInt(n, lo, hi int) int {
	if n < lo {
		return lo
	}
	if n > hi {
		return hi
	}
	return n
}

// funcMap adalah seluruh helper yang boleh dipanggil template.
func funcMap() template.FuncMap {
	return template.FuncMap{
		"rp":          rp,
		"rk":          rk,
		"gb":          gb,
		"mb":          mb,
		"pct":         pct,
		"dateID":      dateID,
		"daysLeft":    daysLeft,
		"statusLabel": statusLabel,
		"maskKey":     maskKey,
		"icon":        icon,
		"iconFilled":  iconFilled,
		"lower":       strings.ToLower,
		"sub":         func(a, b int64) int64 { return a - b },
		"add":         func(a, b int) int { return a + b },
		"flash":       func(kind, text string) *Flash { return &Flash{Kind: kind, Text: text} },
		"alertIcon":   alertIcon,
		"badge":       func(label, tone string) BadgeVM { return BadgeVM{Label: label, Tone: tone} },
		"badgeSmall":  func(label, tone string) BadgeVM { return BadgeVM{Label: label, Tone: tone, Small: true} },
		"revokeForm": func(k KeyRow, csrf string) RevokeVM {
			return RevokeVM{ID: k.ID, CSRF: csrf, Revoked: k.Revoked}
		},
		"meter": func(label, value string, p int, tone string) MeterVM {
			return MeterVM{Label: label, Value: value, Pct: p, Tone: tone}
		},
		"emptyState": func(title, text, icon string) EmptyVM { return EmptyVM{Title: title, Text: text, Icon: icon} },
		"emptyStateAction": func(title, text, icon, label, href, btnIcon string) EmptyVM {
			return EmptyVM{Title: title, Text: text, Icon: icon, Large: true,
				ActionLabel: label, ActionHref: href, ActionIcon: btnIcon}
		},
	}
}

// alertIcon memilih ikon Material untuk tiap jenis pesan (02 Components).
func alertIcon(kind string) string {
	switch kind {
	case "error":
		return "error"
	case "warning":
		return "warning"
	case "success":
		return "check_circle"
	default:
		return "monitoring"
	}
}
