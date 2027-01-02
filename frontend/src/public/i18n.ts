export type Lang = 'en' | 'id';

const LANG_KEY = 'banksal-lang';

const DICT: Record<Lang, Record<string, string>> = {
  en: {
    'meta.title.home': 'BANKSAL — Private Lossless Music Storage and Player',
    'meta.title.pricing': 'Plans and Pricing — BANKSAL',
    'meta.title.terms': 'Terms of Service — BANKSAL',
    'meta.title.privacy': 'Privacy Policy — BANKSAL',
    'meta.title.refund': 'Refund and Cancellation Policy — BANKSAL',

    'skip': 'Skip to content',
    'nav.pricing': 'Pricing',
    'nav.terms': 'Terms',
    'nav.privacy': 'Privacy',
    'nav.login': 'Sign In',
    'nav.signup': 'Create Account',
    'nav.open_app': 'Open App',
    'nav.home': 'Home',
    'nav.menu': 'Menu',
    'nav.github': 'GitHub',
    'nav.license': 'License (GPL-3.0-or-later)',
    'nav.manage_plans': 'Manage plans (/app/plans)',
    'theme.to_light': 'Switch to light theme (Retro Sage)',
    'theme.to_dark': 'Switch to dark theme (Hi-Fi Dark)',
    'lang.label': 'Language',

    'hero.title': 'Private storage and lossless playback for FLAC and ALAC',
    'hero.lead': 'Upload your own audio files to Cloudflare R2 or a private BYO R2 bucket, index metadata automatically, and stream without transcoding across web, desktop, Android, OpenSubsonic, and the external addon listener.',
    'hero.cta_primary': 'Create Account',
    'hero.cta_pricing': 'View Pricing',
    'hero.cta_login': 'Already have an account',
    'hero.spec_format': 'Formats',
    'hero.spec_storage': 'Storage',
    'hero.spec_protocol': 'Protocols',
    'hero.spec_source': 'Source',
    'hero.stage_caption': 'Banksal Player Desktop & Android · theme follows system preference',

    'wb.heading': 'Application interface',
    'wb.sub': 'Select a section to inspect live captures matching your active theme.',
    'wb.tab_player': 'Player & Lyrics',
    'wb.tab_browse': 'Album Library',
    'wb.tab_vault': 'Personal Vault',
    'wb.tab_settings': 'Audio & Settings',
    'wb.tab_stats': 'Profile & Statistics',
    'wb.note_player': 'Primary playback view featuring the turntable platter, track queue, synchronized lyrics, and direct audio output selection.',
    'wb.note_browse': 'Filter your library by All, Local, Global, or Vault source. Album covers shown are personal files used for documentation.',
    'wb.note_vault': 'Chunked uploads with per-file pause and resume, visibility controls (Private, Public stream, Public download), and track metadata editing.',
    'wb.note_settings': 'Bit-perfect mode, gapless playback, ReplayGain, UI scaling, VU meters, Hi-Fi Dark or Retro Sage themes, and color scheme presets.',
    'wb.note_stats': 'Daily to yearly listening history computed from server records, top artists, and instant multi-account switching in one profile.',

    'storage.heading': 'Upload pipeline and storage isolation',
    'storage.s1_title': 'Chunked upload',
    'storage.s1_desc': 'FLAC, ALAC, WAV, or M4A files upload in chunks into your Personal Vault or BYO R2 bucket without altering the original file.',
    'storage.s2_title': 'Metadata indexing',
    'storage.s2_desc': 'SQLite FTS5 indexes titles, artists, albums, audio specs, and normalized LRC lyrics for fast search across clients.',
    'storage.s3_title': 'HTTP Range streaming',
    'storage.s3_desc': 'Audio streams in HMAC-signed 206 Partial Content chunks directly from R2 with no transcoding.',
    'storage.th_space': 'Space',
    'storage.th_location': 'Location',
    'storage.th_quota': 'Stream quota',
    'storage.th_addon': 'Addon :8081',
    'storage.r1_space': 'Global',
    'storage.r1_loc': 'Primary server R2',
    'storage.r1_quota': 'Follows account quota',
    'storage.r1_addon': 'Yes',
    'storage.r2_space': 'Personal Vault',
    'storage.r2_loc': 'Server R2 (isolated)',
    'storage.r2_quota': 'Exempt from global quota',
    'storage.r2_addon': 'No',
    'storage.r3_space': 'BYO R2',
    'storage.r3_loc': 'User-owned R2 bucket',
    'storage.r3_quota': 'Direct presigned',
    'storage.r3_addon': 'No',
    'storage.foot': 'BYO R2 credentials are encrypted with AES-256-GCM. Vault files stay private by default; Public stream or Public download requires explicit owner action.',

    'clients.heading': 'Clients and protocols',
    'clients.lead': 'Access the same music library from a browser, native desktop and mobile apps, or compatible third-party players.',
    'clients.web_dt': 'Web Console / PWA',
    'clients.web_dd': '/app/* with Hi-Fi Dark and Retro Sage themes, Vault management, synced lyrics, and offline app shell.',
    'clients.desk_dt': 'Desktop (Rust + GPUI)',
    'clients.desk_dd': 'Linux and Windows client with GPU-accelerated UI, lossless playback, local cache, listening statistics, and system tray.',
    'clients.mob_dt': 'Android (arm64-v8a)',
    'clients.mob_dd': 'USB-OTG Direct UAC1/UAC2 bit-perfect output, 10-band GEQ, PEQ, AutoEQ, and MediaStore offline export.',
    'clients.sub_dt': 'OpenSubsonic',
    'clients.sub_dd': '/rest/* endpoint with dedicated tokens for compatible third-party clients.',
    'clients.addon_dt': 'External Addon',
    'clients.addon_dd': 'Dedicated listener on port :8081 using bks_live_* keys (Global catalog only).',
    'clients.download_title': 'Download Banksal Player (beta)',
    'clients.download_desc': 'Native player for Linux and Windows (x86_64) and Android 8.0+ (arm64). macOS is not supported. It connects to https://api.banksal.my.id by default, or to your own self-hosted server.',
    'clients.download_cta': 'Download from GitHub Releases',
    'clients.download_src': 'Player source code',
    'clients.cap_home': 'Home',
    'clients.cap_player': 'Player',
    'clients.cap_stats': 'Statistics',

    'selfhost.heading': 'Open source. Run it on your own server.',
    'selfhost.lead': 'BANKSAL runs the exact same software under the GPL-3.0-or-later license and is free to self-host. Paid plans cover only the managed hosted service (server maintenance, storage, and operations).',
    'selfhost.link_repo': 'github.com/efzynx/BANKSAL',
    'selfhost.link_readme': 'README',
    'selfhost.link_deploy': 'Deployment guide (docs/DEPLOY.md)',
    'selfhost.req_title': 'Self-host requirements',
    'selfhost.r1_title': 'VPS',
    'selfhost.r1_desc': 'Linux server running the single Go binary for the console, API, and addon listener.',
    'selfhost.r2_title': 'Cloudflare R2 bucket',
    'selfhost.r2_desc': 'S3-compatible bucket and credentials for audio storage and optional Stream Worker.',
    'selfhost.r3_title': 'Domain and HTTPS',
    'selfhost.r3_desc': 'Public domain with TLS termination for the web console, API, and native clients.',

    'pricing.heading': 'Plans and pricing',
    'pricing.sub': 'Current plan names, IDR rates, and quotas, kept in sync with the server.',
    'pricing.compare': 'Full comparison',
    'pricing.selfhost_note_lead': 'Self-hosting the same GPL-3.0-or-later software on your own server is free.',
    'pricing.selfhost_note_link': 'See self-host requirements',
    'pricing.monthly': 'Monthly',
    'pricing.yearly': 'Yearly',
    'pricing.per_month': 'per month (30 days)',
    'pricing.per_year': 'per year (365 days)',
    'pricing.free_forever': 'free forever · default tier',
    'pricing.yearly_save': 'Save {amount} vs paying monthly',
    'pricing.unavailable': 'Unavailable',
    'pricing.disabled_btn': 'Billing Disabled',
    'pricing.disabled_notice': 'Payments are currently disabled on this server. Plan details remain visible based on admin configuration.',
    'pricing.empty': 'No paid plans are enabled on this server yet.',
    'pricing.error': 'Unable to load plans right now. Reload this page or open /app/plans after signing in.',
    'pricing.select': 'Select',
    'pricing.vault_unlimited': 'Vault Unlimited',
    'pricing.vault_gb': 'Vault {n} GB',
    'pricing.vault_none': 'No server Vault storage',
    'pricing.stream_exempt': 'Global catalog: exempt from daily stream quota',
    'pricing.stream_quota': 'Global catalog: stream quota {n} tracks/day',
    'pricing.stream_on': 'Global catalog: streaming enabled',
    'pricing.stream_off': 'Global catalog: streaming disabled',
    'pricing.dl_on': 'Global catalog: offline download enabled',
    'pricing.dl_off': 'Global catalog: offline download disabled (own Vault always allowed)',
    'pricing.byo_on': 'BYO R2 enabled',
    'pricing.byo_off': 'BYO R2 locked',
    'pricing.byo_addon_hint': 'BYO R2 available as one-time add-on',
    'pricing.byo_badge': 'One-Time Add-On · BYO R2',
    'pricing.byo_once': 'pay once · lifetime access (no renewal)',
    'pricing.byo_desc': 'Connect your own Cloudflare R2 bucket permanently on any tier, independent of monthly or yearly subscriptions. Subscription-included BYO R2 lasts only while an eligible plan is active.',
    'pricing.byo_desc_with_tier': 'For accounts without included BYO R2 and after a subscription expires: {tiers} already includes BYO R2 while active. This one-time add-on connects your own Cloudflare R2 bucket permanently, on any tier.',
    'pricing.byo_desc_with_tiers': 'For accounts without included BYO R2 and after a subscription expires: {tiers} already include BYO R2 while active. This one-time add-on connects your own Cloudflare R2 bucket permanently, on any tier.',
    'pricing.byo_f1': 'Uses your own Cloudflare R2 bucket (zero server storage quota)',
    'pricing.byo_f2': 'AES-256-GCM encrypted credentials across Web, Desktop, Android & OpenSubsonic',
    'pricing.byo_f3': 'Stays unlocked permanently regardless of monthly or yearly tier',
    'pricing.byo_cta': 'Unlock BYO R2',
    'pricing.pay_title': 'Payments and checkout',
    'pricing.pay_channels_default': 'Payment methods follow the active channels enabled by the server admin (such as QRIS Direct or Mayar V2).',
    'pricing.pay_channels_active': 'Active payment channels: {list}.',
    'pricing.pay_channels_none': 'No payment channels are currently enabled by the admin.',
    'pricing.pay_channels_app': 'Active payment channels appear during checkout at /app/plans.',
    'pricing.pay_note': 'This /pricing page is public for reviewing plans. Checkout, upgrades, renewals, cancelling pending orders, order history, and receipts happen inside /app/plans after signing in.',
    'pricing.don_title': 'Voluntary donation',
    'pricing.don_default': 'Donations are optional to help cover server and R2 storage costs and do not change your account tier.',
    'pricing.don_range': 'Voluntary donation range: {min} to {max} (does not change account tier).',
    'pricing.don_links': 'Related documents:',

    'footer.disclaimer': 'Private music storage and playback software for user-owned audio files, not a licensed music streaming catalog.',
    'footer.nav_title': 'Navigation',
    'footer.legal_title': 'Legal & contact',
    'footer.terms': 'Terms of Service',
    'footer.privacy': 'Privacy Policy',
    'footer.refund': 'Refund Policy',
    'footer.operator': 'Operated by efzyn (Ahmad Fauzan Adiman) · Indonesia',

    'legal.toc': 'On this page',
    'legal.related': 'Other documents',
    'legal.effective': 'Effective date: January 1, 2027 · Operator: efzyn (Ahmad Fauzan Adiman) · Domicile: Indonesia',

    'terms.title': 'Terms of Service',
    'terms.t1': '1. Service model',
    'terms.p1': 'BANKSAL is private storage and playback software for audio files owned by the user (such as FLAC, ALAC, WAV, and M4A). BANKSAL is not a licensed music streaming service and does not sell, license, or distribute commercial music catalogs.',
    'terms.t2': '2. Copyright and user content',
    'terms.p2': 'Users bear full responsibility for the legality, licensing, and copyright of every audio file, cover image, and lyric file uploaded to server storage, Personal Vault, or a user-owned BYO R2 bucket. The operator may remove files or suspend access upon verified copyright infringement notices sent to admin@banksal.my.id.',
    'terms.t3': '3. Vault and BYO R2 isolation',
    'terms.p3': 'Files stored in Personal Vault and BYO R2 are isolated per account and private by default. Enabling Public stream or Public download visibility is solely the responsibility of the file owner. BYO R2 credentials are encrypted at rest with AES-256-GCM.',
    'terms.t4': '4. Billing, renewal, and cancellation',
    'terms.l4a': 'Plan rates in Indonesian Rupiah (IDR) reflect the active configuration on /pricing and /app/plans when an order is created.',
    'terms.l4b': 'Subscriptions remain valid for the selected period (30 days monthly, 365 days yearly) and do not auto-renew without a new payment from the user.',
    'terms.l4c': 'Pending orders may be cancelled at any time before payment. Active paid plans cannot be downgraded mid-period; users may upgrade to a higher tier per server policy.',
    'terms.l4d': 'Refund conditions are detailed separately in the Refund and Cancellation Policy.',
    'terms.t5': '5. Changes and contact',
    'terms.p5': 'These terms may be updated periodically with an updated effective date at the top of this page. For account inquiries, support, or copyright notices, contact admin@banksal.my.id.',

    'privacy.title': 'Privacy Policy',
    'privacy.t1': '1. Data collected',
    'privacy.l1a': 'Account information supplied during registration (username, email address, and password hash).',
    'privacy.l1b': 'Uploaded audio metadata (title, artist, album, codec, duration, bitrate, sample rate, and lyrics) plus stored media files in R2.',
    'privacy.l1c': 'Playback history, favorites, playlists, and billing order records when using subscription or donation features.',
    'privacy.l1d': 'BYO R2 bucket credentials optionally provided by the user (encrypted with AES-256-GCM).',
    'privacy.t2': '2. How data is used',
    'privacy.p2': 'Data is used strictly to authenticate accounts, index personal libraries, calculate quotas and listening statistics for the account holder, secure HMAC-signed streaming, and verify payments. BANKSAL does not sell personal data to third parties.',
    'privacy.t3': '3. Isolation and security',
    'privacy.p3': 'Personal Vault and BYO R2 files are scoped to their owner and never exposed through the external addon listener (:8081). Stream Worker URLs expire automatically and rely on per-request HMAC signatures.',
    'privacy.t4': '4. Deletion and contact',
    'privacy.p4': 'Users may delete Vault files directly inside the app or request account and data deletion by emailing admin@banksal.my.id.',

    'refund.title': 'Refund and Cancellation Policy',
    'refund.t1': '1. Order cancellation',
    'refund.l1a': 'Orders in pending status (unpaid) may be cancelled at any time from /app/plans at no charge.',
    'refund.l1b': 'Once payment is settled and a plan is active, the subscription cannot be cancelled mid-period for a prorated refund. Access continues until the end of the billing period, and users may upgrade to a higher tier.',
    'refund.t2': '2. Refund eligibility',
    'refund.l2a': 'Duplicate charges for the same order.',
    'refund.l2b': 'Successful payment where the plan fails to activate or remains inaccessible due to an unresolved server-side issue.',
    'refund.l2c': 'Requests submitted within 7 calendar days of the transaction date with the order ID and proof of payment.',
    'refund.t3': '3. Non-refundable transactions',
    'refund.l3a': 'Change of mind after a plan has been activated and used.',
    'refund.l3b': 'Voluntary donations, except in cases of verified technical error such as duplicate charges.',
    'refund.l3c': 'Account suspensions resulting from violations of the Terms of Service or copyright.',
    'refund.t4': '4. Request procedure',
    'refund.p4': 'Send refund requests to admin@banksal.my.id with subject "Refund Order [ORDER_ID]" and attach payment proof. Eligible requests are reviewed manually and returned to the original payment method within 3 to 7 business days.',
  },
  id: {
    'meta.title.home': 'BANKSAL — Penyimpanan dan Pemutar Musik Lossless Pribadi',
    'meta.title.pricing': 'Paket dan Harga — BANKSAL',
    'meta.title.terms': 'Syarat Layanan — BANKSAL',
    'meta.title.privacy': 'Kebijakan Privasi — BANKSAL',
    'meta.title.refund': 'Kebijakan Refund dan Pembatalan — BANKSAL',

    'skip': 'Lewati ke konten',
    'nav.pricing': 'Harga',
    'nav.terms': 'Syarat',
    'nav.privacy': 'Privasi',
    'nav.login': 'Masuk',
    'nav.signup': 'Buat Akun',
    'nav.open_app': 'Buka Aplikasi',
    'nav.home': 'Beranda',
    'nav.menu': 'Menu',
    'nav.github': 'GitHub',
    'nav.license': 'Lisensi (GPL-3.0-or-later)',
    'nav.manage_plans': 'Kelola paket (/app/plans)',
    'theme.to_light': 'Ganti ke tema terang (Retro Sage)',
    'theme.to_dark': 'Ganti ke tema gelap (Hi-Fi Dark)',
    'lang.label': 'Bahasa',

    'hero.title': 'Penyimpanan dan pemutar musik pribadi untuk file FLAC dan ALAC',
    'hero.lead': 'Unggah koleksi audio milik sendiri ke Cloudflare R2 atau bucket R2 pribadi, indeks metadata otomatis, lalu putar tanpa transcode lewat web, desktop, Android, OpenSubsonic, dan listener addon eksternal.',
    'hero.cta_primary': 'Buat Akun',
    'hero.cta_pricing': 'Lihat Harga',
    'hero.cta_login': 'Sudah punya akun',
    'hero.spec_format': 'Format',
    'hero.spec_storage': 'Penyimpanan',
    'hero.spec_protocol': 'Protokol',
    'hero.spec_source': 'Sumber',
    'hero.stage_caption': 'Banksal Player Desktop & Android · tema menyesuaikan pengaturan sistem',

    'wb.heading': 'Antarmuka aplikasi',
    'wb.sub': 'Pilih bagian di samping untuk melihat tangkapan layar asli sesuai tema aktif.',
    'wb.tab_player': 'Pemutar & Lirik',
    'wb.tab_browse': 'Pustaka Album',
    'wb.tab_vault': 'Personal Vault',
    'wb.tab_settings': 'Audio & Setelan',
    'wb.tab_stats': 'Profil & Statistik',
    'wb.note_player': 'Pemutar utama menampilkan turntable, antrean lagu, lirik tersinkron, serta pemilih output audio langsung dari perangkat.',
    'wb.note_browse': 'Filter pustaka menurut sumber All, Local, Global, dan Vault. Sampul pada layar berasal dari koleksi pribadi pengguna untuk dokumentasi.',
    'wb.note_vault': 'Unggah file ber-chunk dengan pause/resume, atur visibilitas (Private, Public stream, Public download), dan ubah metadata track.',
    'wb.note_settings': 'Kontrol bit-perfect, gapless, ReplayGain, skala UI, VU meter, pilihan tema Hi-Fi Dark atau Retro Sage, serta skema warna.',
    'wb.note_stats': 'Ringkasan pemutaran harian hingga tahunan dari riwayat server, artis teratas, dan perpindahan multi-akun dalam satu profil.',

    'storage.heading': 'Alur dan pemisahan penyimpanan',
    'storage.s1_title': 'Unggah ber-chunk',
    'storage.s1_desc': 'FLAC, ALAC, WAV, atau M4A diunggah bertahap ke Vault pribadi atau bucket BYO R2 tanpa mengubah file asli.',
    'storage.s2_title': 'Indeks metadata',
    'storage.s2_desc': 'SQLite FTS5 mencatat judul, artis, album, format audio, dan lirik LRC untuk pencarian cepat lintas klien.',
    'storage.s3_title': 'Stream HTTP Range',
    'storage.s3_desc': 'File dialirkan per chunk (206 Partial Content) bertanda tangan HMAC langsung dari R2 tanpa transcode.',
    'storage.th_space': 'Ruang',
    'storage.th_location': 'Lokasi',
    'storage.th_quota': 'Kuota stream',
    'storage.th_addon': 'Addon :8081',
    'storage.r1_space': 'Global',
    'storage.r1_loc': 'R2 server utama',
    'storage.r1_quota': 'Ikut kuota akun',
    'storage.r1_addon': 'Ya',
    'storage.r2_space': 'Vault Pribadi',
    'storage.r2_loc': 'R2 server (privat)',
    'storage.r2_quota': 'Bebas kuota global',
    'storage.r2_addon': 'Tidak',
    'storage.r3_space': 'BYO R2',
    'storage.r3_loc': 'Bucket R2 pengguna',
    'storage.r3_quota': 'Direct presigned',
    'storage.r3_addon': 'Tidak',
    'storage.foot': 'Kredensial BYO R2 disimpan terenkripsi AES-256-GCM. Vault default bersifat privat; akses Public stream atau Public download hanya aktif atas pilihan pemilik file.',

    'clients.heading': 'Klien dan protokol',
    'clients.lead': 'Satu pustaka musik dapat diputar dari browser, aplikasi desktop, Android, maupun pemutar pihak ketiga.',
    'clients.web_dt': 'Web Console / PWA',
    'clients.web_dd': '/app/* dengan tema Hi-Fi Dark dan Retro Sage, pengelolaan Vault, lirik tersinkron, dan shell offline.',
    'clients.desk_dt': 'Desktop (Rust + GPUI)',
    'clients.desk_dd': 'Linux dan Windows dengan antarmuka akselerasi GPU, pemutaran lossless, cache lokal, statistik dengar, dan system tray.',
    'clients.mob_dt': 'Android (arm64-v8a)',
    'clients.mob_dd': 'USB-OTG Direct UAC1/UAC2 bit-perfect, 10-band GEQ, PEQ, AutoEQ, dan ekspor offline MediaStore.',
    'clients.sub_dt': 'OpenSubsonic',
    'clients.sub_dd': 'Endpoint /rest/* memakai token terpisah untuk klien kompatibel.',
    'clients.addon_dt': 'Addon Eksternal',
    'clients.addon_dd': 'Listener port :8081 dengan kunci bks_live_* (katalog Global saja).',
    'clients.download_title': 'Unduh Banksal Player (beta)',
    'clients.download_desc': 'Player native untuk Linux dan Windows (x86_64) serta Android 8.0+ (arm64). macOS tidak didukung. Secara bawaan terhubung ke https://api.banksal.my.id, atau ke server self-host milik sendiri.',
    'clients.download_cta': 'Unduh dari GitHub Releases',
    'clients.download_src': 'Kode sumber Player',
    'clients.cap_home': 'Beranda',
    'clients.cap_player': 'Pemutar',
    'clients.cap_stats': 'Statistik',

    'selfhost.heading': 'Open source. Jalankan di server sendiri.',
    'selfhost.lead': 'BANKSAL memakai perangkat lunak yang sama di bawah lisensi GPL-3.0-or-later dan gratis untuk di-self-host. Paket berbayar hanya mencakup layanan terkelola (pemeliharaan server, penyimpanan, dan operasional).',
    'selfhost.link_repo': 'github.com/efzynx/BANKSAL',
    'selfhost.link_readme': 'README',
    'selfhost.link_deploy': 'Panduan deploy (docs/DEPLOY.md)',
    'selfhost.req_title': 'Kebutuhan self-host',
    'selfhost.r1_title': 'VPS',
    'selfhost.r1_desc': 'Server Linux untuk menjalankan biner Go tunggal (console, API, dan listener addon).',
    'selfhost.r2_title': 'Bucket Cloudflare R2',
    'selfhost.r2_desc': 'Bucket kompatibel S3 beserta kredensial untuk penyimpanan audio dan Stream Worker opsional.',
    'selfhost.r3_title': 'Domain dan HTTPS',
    'selfhost.r3_desc': 'Domain publik dengan TLS untuk web console, API, dan klien native.',

    'pricing.heading': 'Paket dan harga',
    'pricing.sub': 'Daftar paket, tarif Rupiah, dan kuota terkini, selalu mengikuti konfigurasi server.',
    'pricing.compare': 'Lihat perbandingan lengkap',
    'pricing.selfhost_note_lead': 'Self-host perangkat lunak GPL-3.0-or-later yang sama di server sendiri bersifat gratis.',
    'pricing.selfhost_note_link': 'Lihat kebutuhan self-host',
    'pricing.monthly': 'Bulanan',
    'pricing.yearly': 'Tahunan',
    'pricing.per_month': 'per bulan (30 hari)',
    'pricing.per_year': 'per tahun (365 hari)',
    'pricing.free_forever': 'gratis selamanya · tier bawaan',
    'pricing.yearly_save': 'Hemat {amount} dibanding bayar bulanan',
    'pricing.unavailable': 'Belum tersedia',
    'pricing.disabled_btn': 'Pembayaran Belum Aktif',
    'pricing.disabled_notice': 'Pembayaran belum diaktifkan pada server ini. Daftar paket tetap ditampilkan sesuai konfigurasi admin.',
    'pricing.empty': 'Belum ada paket berbayar yang diaktifkan pada server saat ini.',
    'pricing.error': 'Daftar paket tidak dapat dimuat saat ini. Muat ulang halaman atau buka /app/plans setelah masuk.',
    'pricing.select': 'Pilih',
    'pricing.vault_unlimited': 'Vault Unlimited',
    'pricing.vault_gb': 'Vault {n} GB',
    'pricing.vault_none': 'Tanpa kuota Vault server',
    'pricing.stream_exempt': 'Katalog Global: bebas kuota stream harian',
    'pricing.stream_quota': 'Katalog Global: kuota stream {n} track/hari',
    'pricing.stream_on': 'Katalog Global: stream aktif',
    'pricing.stream_off': 'Katalog Global: stream nonaktif',
    'pricing.dl_on': 'Katalog Global: unduh offline aktif',
    'pricing.dl_off': 'Katalog Global: unduh offline nonaktif (Vault sendiri tetap bisa)',
    'pricing.byo_on': 'BYO R2 aktif',
    'pricing.byo_off': 'BYO R2 terkunci',
    'pricing.byo_addon_hint': 'BYO R2 tersedia via add-on sekali bayar',
    'pricing.byo_badge': 'Add-On Sekali Bayar · BYO R2',
    'pricing.byo_once': 'bayar sekali · aktif seumur hidup (tanpa perpanjangan)',
    'pricing.byo_desc': 'Hubungkan bucket Cloudflare R2 milik sendiri secara permanen di tier apa pun, terpisah dari langganan bulanan atau tahunan. Akses BYO R2 bawaan paket hanya berlaku selama paket yang menyertakannya masih aktif.',
    'pricing.byo_desc_with_tier': 'Untuk akun tanpa BYO R2 bawaan dan setelah langganan berakhir: {tiers} sudah termasuk BYO R2 selama aktif. Add-on sekali bayar ini menghubungkan bucket Cloudflare R2 milik sendiri secara permanen, di tier apa pun.',
    'pricing.byo_desc_with_tiers': 'Untuk akun tanpa BYO R2 bawaan dan setelah langganan berakhir: {tiers} sudah termasuk BYO R2 selama aktif. Add-on sekali bayar ini menghubungkan bucket Cloudflare R2 milik sendiri secara permanen, di tier apa pun.',
    'pricing.byo_f1': 'Memakai bucket Cloudflare R2 Anda sendiri (tanpa mengurangi kuota server)',
    'pricing.byo_f2': 'Kredensial terenkripsi AES-256-GCM di Web, Desktop, Android & OpenSubsonic',
    'pricing.byo_f3': 'Tetap aktif permanen terpisah dari langganan bulanan atau tahunan',
    'pricing.byo_cta': 'Buka BYO R2',
    'pricing.pay_title': 'Pembayaran dan checkout',
    'pricing.pay_channels_default': 'Metode pembayaran mengikuti channel yang diaktifkan admin pada server (seperti QRIS Direct atau Mayar V2).',
    'pricing.pay_channels_active': 'Channel aktif saat ini: {list}.',
    'pricing.pay_channels_none': 'Belum ada channel pembayaran yang diaktifkan oleh admin.',
    'pricing.pay_channels_app': 'Channel pembayaran aktif akan tampil saat checkout di /app/plans.',
    'pricing.pay_note': 'Halaman /pricing ini bersifat publik untuk meninjau paket. Pembuatan pesanan, upgrade, perpanjangan, pembatalan pesanan pending, riwayat order, dan cetak struk dilakukan di /app/plans setelah masuk.',
    'pricing.don_title': 'Donasi sukarela',
    'pricing.don_default': 'Donasi bersifat opsional untuk membantu biaya operasional server dan penyimpanan R2 (tidak mengubah tier akun).',
    'pricing.don_range': 'Nominal donasi sukarela: {min} sampai {max} (tidak mengubah tier akun).',
    'pricing.don_links': 'Dokumen terkait:',

    'footer.disclaimer': 'Perangkat lunak penyimpanan dan pemutar musik pribadi untuk file milik pengguna sendiri, bukan layanan streaming katalog musik berlisensi.',
    'footer.nav_title': 'Navigasi',
    'footer.legal_title': 'Dokumen dan kontak',
    'footer.terms': 'Syarat Layanan',
    'footer.privacy': 'Kebijakan Privasi',
    'footer.refund': 'Kebijakan Refund',
    'footer.operator': 'Dikelola oleh efzyn (Ahmad Fauzan Adiman) · Indonesia',

    'legal.toc': 'Daftar isi',
    'legal.related': 'Dokumen lain',
    'legal.effective': 'Berlaku sejak: 1 Januari 2027 · Pengelola: efzyn (Ahmad Fauzan Adiman) · Domisili: Indonesia',

    'terms.title': 'Syarat Layanan',
    'terms.t1': '1. Model layanan',
    'terms.p1': 'BANKSAL adalah perangkat lunak penyimpanan dan pemutar musik pribadi untuk file audio milik pengguna sendiri (seperti FLAC, ALAC, WAV, dan M4A). BANKSAL bukan layanan streaming katalog musik berlisensi dan tidak menjual atau mendistribusikan katalog musik komersial.',
    'terms.t2': '2. Hak cipta dan konten pengguna',
    'terms.p2': 'Pengguna bertanggung jawab penuh atas legalitas, izin, dan hak cipta seluruh file audio, sampul album, serta lirik yang diunggah ke penyimpanan server, Vault pribadi, maupun bucket BYO R2 milik sendiri. Pengelola berhak menghapus file atau menangguhkan akses apabila ditemukan pelanggaran hak cipta atau laporan sah dari pemegang hak melalui admin@banksal.my.id.',
    'terms.t3': '3. Pemisahan Vault dan BYO R2',
    'terms.p3': 'File di Vault pribadi dan BYO R2 dipisahkan per akun dan secara bawaan bersifat privat. Pengubahan visibilitas ke Public stream atau Public download menjadi tanggung jawab pemilik akun. Kredensial BYO R2 disimpan terenkripsi menggunakan AES-256-GCM.',
    'terms.t4': '4. Pembayaran, perpanjangan, dan pembatalan',
    'terms.l4a': 'Tarif paket dalam Rupiah mengikuti konfigurasi aktif pada halaman /pricing dan /app/plans saat transaksi dibuat.',
    'terms.l4b': 'Langganan berlaku sesuai periode yang dipilih (30 hari untuk bulanan, 365 hari untuk tahunan) dan tidak diperpanjang otomatis tanpa pembayaran baru oleh pengguna.',
    'terms.l4c': 'Pesanan berstatus pending dapat dibatalkan kapan saja sebelum dibayar. Paket berbayar yang sudah aktif tidak dapat dibatalkan untuk diturunkan di tengah periode; pengguna dapat melakukan upgrade ke paket lebih tinggi sesuai aturan server.',
    'terms.l4d': 'Ketentuan pengembalian dana diatur secara terpisah di Kebijakan Refund.',
    'terms.t5': '5. Perubahan layanan dan kontak',
    'terms.p5': 'Ketentuan ini dapat diperbarui sewaktu-waktu dan tanggal berlaku di bagian atas halaman akan disesuaikan. Untuk pertanyaan layanan, laporan hak cipta, atau kendala akun, hubungi admin@banksal.my.id.',

    'privacy.title': 'Kebijakan Privasi',
    'privacy.t1': '1. Data yang dikumpulkan',
    'privacy.l1a': 'Informasi akun yang diberikan pengguna saat mendaftar (username, email, dan hash kata sandi).',
    'privacy.l1b': 'Metadata file audio yang diunggah (judul, artis, album, format, durasi, bitrate, sample rate, dan lirik) serta file yang disimpan di R2.',
    'privacy.l1c': 'Riwayat pemutaran, favorit, playlist, serta catatan transaksi pembayaran paket/donasi bila menggunakan fitur billing.',
    'privacy.l1d': 'Kredensial bucket BYO R2 yang diinputkan pengguna secara sukarela (disimpan terenkripsi AES-256-GCM).',
    'privacy.t2': '2. Penggunaan data',
    'privacy.p2': 'Data digunakan untuk menjalankan autentikasi, mengindeks pustaka pribadi, menghitung kuota dan statistik dengar pengguna sendiri, mengamankan streaming bertanda tangan, serta memproses verifikasi pembayaran. BANKSAL tidak menjual data pribadi pengguna kepada pihak ketiga.',
    'privacy.t3': '3. Isolasi dan keamanan',
    'privacy.p3': 'File di Vault pribadi dan BYO R2 diisolasi per pemilik akun dan tidak terekspos ke listener addon eksternal (:8081). URL stream Worker memakai tanda tangan HMAC dengan masa berlaku terbatas.',
    'privacy.t4': '4. Penghapusan data dan kontak',
    'privacy.p4': 'Pengguna dapat menghapus file Vault langsung dari aplikasi atau meminta penghapusan akun dan data terkait melalui email ke admin@banksal.my.id.',

    'refund.title': 'Kebijakan Refund dan Pembatalan',
    'refund.t1': '1. Pembatalan pesanan',
    'refund.l1a': 'Pesanan yang masih berstatus pending (belum dibayar) dapat dibatalkan kapan saja dari halaman /app/plans tanpa biaya.',
    'refund.l1b': 'Setelah pembayaran lunas dan paket aktif, paket tidak dapat dibatalkan sepihak untuk dikembalikan secara prorata; pengguna tetap dapat menikmati layanan hingga akhir periode atau melakukan upgrade ke paket yang lebih tinggi.',
    'refund.t2': '2. Kondisi yang memenuhi syarat refund',
    'refund.l2a': 'Pembayaran ganda (double charge) untuk pesanan yang sama.',
    'refund.l2b': 'Pembayaran sudah berhasil terpotong, tetapi paket tidak aktif atau layanan tidak dapat diakses akibat gangguan sistem dari sisi server yang gagal diselesaikan.',
    'refund.l2c': 'Pengajuan dilakukan maksimal 7 hari kalender setelah tanggal transaksi dengan menyertakan ID order dan bukti pembayaran.',
    'refund.t3': '3. Transaksi yang tidak dapat di-refund',
    'refund.l3a': 'Perubahan pikiran setelah paket diaktifkan dan telah digunakan.',
    'refund.l3b': 'Donasi sukarela, kecuali terjadi kesalahan teknis seperti pendebetan ganda.',
    'refund.l3c': 'Penangguhan akun akibat pelanggaran Syarat Layanan atau hak cipta.',
    'refund.t4': '4. Prosedur pengajuan',
    'refund.p4': 'Kirim permohonan refund ke admin@banksal.my.id dengan subjek "Refund Order [ID_ORDER]" serta lampirkan bukti pembayaran. Permohonan yang memenuhi syarat diverifikasi secara manual dan diproses kembali ke metode/rekening asal dalam estimasi 3 hingga 7 hari kerja.',
  },
};

let currentLang: Lang = 'en';

export function safeGetStorage(key: string): string | null {
  try {
    return window.localStorage.getItem(key);
  } catch {
    return null;
  }
}

export function safeSetStorage(key: string, value: string): void {
  try {
    window.localStorage.setItem(key, value);
  } catch {
    // Ignore storage access failures in private browsing or restricted contexts.
  }
}

export function getLang(): Lang {
  return currentLang;
}

export function t(key: string, lang: Lang = getLang(), vars?: Record<string, string | number>): string {
  let out = DICT[lang][key] ?? DICT.en[key] ?? key;
  if (vars) {
    for (const [k, v] of Object.entries(vars)) {
      out = out.replaceAll(`{${k}}`, String(v));
    }
  }
  return out;
}

export function applyLang(lang: Lang) {
  currentLang = lang;
  document.documentElement.lang = lang;
  const pageKey = document.body.dataset.pageTitle;
  if (pageKey) {
    document.title = t(pageKey, lang);
  }
  for (const el of document.querySelectorAll<HTMLElement>('[data-i18n]')) {
    const key = el.dataset.i18n;
    if (key) el.textContent = t(key, lang);
  }
  for (const el of document.querySelectorAll<HTMLElement>('[data-i18n-label]')) {
    const key = el.dataset.i18nLabel;
    if (key) el.dataset.label = t(key, lang);
  }
  for (const btn of document.querySelectorAll<HTMLButtonElement>('[data-set-lang]')) {
    const active = btn.dataset.setLang === lang;
    btn.classList.toggle('is-active', active);
    btn.setAttribute('aria-pressed', String(active));
  }
  window.dispatchEvent(new CustomEvent('banksal:lang', { detail: lang }));
}

export function initLang() {
  const params = new URLSearchParams(window.location.search);
  const qp = params.get('lang');
  if (qp === 'id' || qp === 'en') {
    currentLang = qp;
    safeSetStorage(LANG_KEY, qp);
  } else {
    currentLang = safeGetStorage(LANG_KEY) === 'id' ? 'id' : 'en';
  }
  applyLang(currentLang);
  for (const btn of document.querySelectorAll<HTMLButtonElement>('[data-set-lang]')) {
    btn.addEventListener('click', () => {
      const next: Lang = btn.dataset.setLang === 'id' ? 'id' : 'en';
      if (currentLang === next) return;
      safeSetStorage(LANG_KEY, next);
      applyLang(next);
    });
  }
}
