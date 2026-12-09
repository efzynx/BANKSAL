"""Build the BD Addon FigCraft design file.

Metering mirrors the original addon: a key is a ticket (no per-key quota); the
limits are per-IP daily tracks (fairness) and a server-wide daily byte budget
(bill cap), both resetting at 00:00 WIB.
"""
import json, os, subprocess, sys, zipfile
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from lib import *  # noqa

HERE = os.path.dirname(os.path.abspath(__file__))
FIG = os.environ.get("BD_FIG") or os.path.join(HERE, "bd-addon-ui.figcraft")
CLI = ["flatpak", "run", "--command=figcraft-cli", "ai.storyteller.figcraft"]

KEY = "bd_live_am94f82c10e7b3d5a91284"
PASSWORD = "••••••••••••"
PER_IP = 120          # track per alamat per hari (fairness)
BUDGET_GB = 20        # batas byte server per hari (bill cap)
MAX_DAYS = 30         # durasi maksimal key (hari)
PER_KEY_MAX = 60      # batas atas kuota harian satu key (track)
SLOTS = 3             # stream bersamaan per IP
KEY_RATE = 5          # pembuatan key per jam per IP


# ── shared pieces ──────────────────────────────────────────────────────────
def copy_row(label, value, note=None):
    head = [T(label, "label_sm", INK_SOFT)]
    if note:
        head.append(T(note, "label_sm", SUCCESS))
    return V("Credential", {"gap": 8}, [
        H("Credential Head", {"mainAlign": "spaceBetween", "gap": 8}, head),
        H("Credential Row", {
            "mainAlign": "spaceBetween", "crossAlign": "center", "gap": 8,
            "padding": [10, 16, 10, 16], "fill": C_LOW, "cornerRadius": 12,
            "stroke": OUTLINE_V_80, "strokeWeight": 1, "strokeAlign": "inside",
        }, [T(value, "mono_md", INK), icon_button("content_copy", 36)]),
    ])


def key_panel(compact=False):
    note = ("Key hanya tampil sekali — salin sekarang. Untuk mencabut nanti "
            "kamu perlu Password Key yang kamu isi tadi."
            if not compact else
            "Tampil sekali. Cabut nanti pakai Password Key.")
    return F("Issued Credentials", {
        "gap": 12, "padding": 16, "cornerRadius": 18, "fill": C_LOWEST_80,
        "stroke": OUTLINE_V, "strokeWeight": 1, "strokeAlign": "inside",
        "sizingH": "fill", "sizingV": "hug", "layout": "vertical",
    }, [
        H("Panel Head", {"mainAlign": "spaceBetween", "gap": 8}, [
            T("Kredensial baru", "label_sm", INK_SOFT),
            T("Tampil sekali", "label_sm", SUCCESS),
        ]),
        copy_row("API Key", KEY),
        H("Panel Note", {"gap": 6, "crossAlign": "min"}, [
            ICON("warning", 13, WARNING),
            T(note, "label_sm", INK_SOFT, fill_w=True),
        ]),
    ])


def info_line(text, icon="monitoring", color=TERT):
    return H("Info Line", {"gap": 6, "crossAlign": "min"}, [
        ICON(icon, 13, color),
        T(text, "label_sm", INK_SOFT, fill_w=True),
    ])


def note_box(text, icon="monitoring"):
    return F("Kuota Note", {
        "gap": 8, "padding": 12, "cornerRadius": 12, "fill": C_LOW_80,
        "stroke": OUTLINE_V, "strokeWeight": 1, "strokeAlign": "inside",
        "sizingH": "fill", "sizingV": "hug", "layout": "vertical",
    }, [info_line(text, icon)])



def number_box(value, unit, width=None):
    p = {"layout": "horizontal", "mainAlign": "spaceBetween", "crossAlign": "center",
         "gap": 8, "height": 44, "sizingV": "fixed", "fill": C_LOW_90,
         "cornerRadius": 12, "stroke": OUTLINE_V, "strokeWeight": 1,
         "strokeAlign": "inside", "padding": [0, 14, 0, 14]}
    if width:
        p["width"] = width
        p["sizingH"] = "fixed"
    else:
        p["sizingH"] = "fill"
    return F("Input / Number", p, [T(str(value), "mono_md", INK),
                                   T(unit, "label_sm", INK_SOFT)])


def setting_row(label, help_text, box):
    return V("Setting", {"gap": 6}, [
        T(label, "title_md", INK),
        box,
        T(help_text, "label_sm", INK_SOFT, fill_w=True),
    ])


def setting_card(title, subtitle, icon, tint_bg, tint_fg, rows, width=None):
    kids = [H("Setting Head", {"mainAlign": "spaceBetween", "crossAlign": "center",
                                "gap": 8}, [
        V("Head Text", {"gap": 2}, [T(title, "title_lg"),
                                    T(subtitle, "label_sm", INK_SOFT, fill_w=True)]),
        icon_tile(icon, 36, tint_bg, tint_fg, None, 18),
    ])]
    kids.append(V("Setting Rows", {"gap": 16}, rows))
    return glass("Card / Settings — " + title, width or COL[7], pad=24, gap=20,
                 children=kids)


def admin_subnav(active="ringkasan"):
    items = []
    for key, label, icon in [("ringkasan", "Ringkasan", "monitoring"),
                             ("keys", "API Key", "vpn_key"),
                             ("pengaturan", "Pengaturan", "shield_lock")]:
        on = key == active
        p = {"gap": 4, "padding": [6, 14, 6, 14], "cornerRadius": 999,
             "crossAlign": "center"}
        if on:
            p["fill"] = C_HIGHEST
        items.append(H("Subnav Item/" + key, p, [
            ICON(icon, 15, ACCENT if on else INK_SOFT, filled=on),
            T(label, "label_lg", INK if on else INK_SOFT),
        ], sizing_h="hug"))
    return H("Admin Subnav", {"gap": 0, "padding": 4, "fill": C_LOW_80,
                              "cornerRadius": 999, "stroke": OUTLINE_V_80,
                              "strokeWeight": 1, "strokeAlign": "inside",
                              "sizingH": "hug"}, items, sizing_h="hug")


# ── desktop · portal ───────────────────────────────────────────────────────
def limits_info(width=None):
    """Read-only: what limits the new key will live under."""
    rows = [("Masa berlaku", f"{MAX_DAYS} hari", "key_outline"),
            ("Kuota per IP", f"{PER_IP} track / hari", "monitoring"),
            ("Budget server", f"{BUDGET_GB} GB / hari", "speed")]
    icons = {"key_outline": "key", "monitoring": "monitoring", "speed": "speed"}
    kids = [T("Batas yang berlaku", "label_sm", INK_SOFT)]
    for label, value, icon in rows:
        kids.append(H("Limit Row", {"mainAlign": "spaceBetween", "crossAlign": "center",
                                    "gap": 8, "padding": [8, 0, 8, 0]}, [
            H("Limit Label", {"gap": 6, "crossAlign": "center", "sizingH": "hug"}, [
                ICON(icons[icon], 13, INK_SOFT),
                T(label, "body_md", INK_SOFT),
            ], sizing_h="hug"),
            T(value, "mono_sm", INK),
        ]))
    kids.append(H("Limit Note", {"gap": 6, "crossAlign": "center",
                                 "padding": [6, 0, 0, 0]}, [
        T("Reset 00:00 WIB. Diatur admin di menu Pengaturan.", "label_sm",
          INK_SOFT, fill_w=True),
    ]))
    p = {"gap": 0, "padding": 16, "cornerRadius": 18, "fill": C_LOW_80,
         "stroke": OUTLINE_V, "strokeWeight": 1, "strokeAlign": "inside",
         "layout": "vertical", "sizingH": "fill", "sizingV": "hug"}
    if width:
        p["width"] = width
        p["sizingH"] = "fixed"
    return F("Limits Info", p, kids)


def card_create(width=713, pad=32):
    inner = width - pad * 2 - 6
    return glass("Card / Create API Key", width, pad=pad, gap=24, children=[
        H("Card Head", {"mainAlign": "spaceBetween", "crossAlign": "min", "gap": 16}, [
            H("Head Group", {"gap": 16, "crossAlign": "min"}, [
                icon_tile("add_circle", 48, ACCENT_15, ACCENT, ACCENT_30, 22),
                V("Head Text", {"gap": 4, "width": min(inner - 64, 400)}, [
                    T("Buat API Key Baru", "headline_md"),
                    T("Terbitkan key untuk satu addon. Kuota berlaku untuk semua key.",
                      "body_md", INK_SOFT, width=min(inner - 64, 400)),
                ]),
            ], sizing_h="hug"),
            badge("Instan", "success"),
        ]),
        V("Form", {"gap": 16}, [
            V("Field / Nama Addon", {"gap": 4}, [
                field_label("Nama Addon / Proyek"),
                input_box("Contoh: BeatSync Spatial Audio"),
                T("Label ini tampil di admin panel untuk pelacakan pemakaian.",
                  "label_sm", INK_SOFT),
            ]),
            V("Field / Password Key", {"gap": 4}, [
                field_label("Password Key"),
                password_box("••••••••••", muted=True),
                T("Dipakai untuk mencabut key ini. Minimal 8 karakter — jangan "
                  "sampai lupa.", "label_sm", INK_SOFT),
            ]),
            limits_info(),
            key_panel(),
            H("Form Footer", {"mainAlign": "spaceBetween", "crossAlign": "center",
                              "gap": 16}, [
                T("Key disimpan sebagai SHA-256, bukan teks asli.", "label_sm", INK_SOFT),
                button_primary("Buat API Key"),
            ]),
        ]),
    ])


def card_check(width=503):
    inner = width - 48
    return glass("Card / Check API Key", width, pad=24, gap=16, children=[
        H("Card Head", {"gap": 16, "crossAlign": "min"}, [
            icon_tile("verified_user", 44, TERT_40, TERT, TERT_30, 18),
            V("Head Text", {"gap": 4, "width": inner - 64}, [
                T("Pengecekan API Key", "title_lg"),
                T("Cek status key dan sisa kuota hari ini.", "body_md", INK_SOFT,
                  width=inner - 64),
            ]),
        ]),
        V("Form", {"gap": 16}, [
            V("Field / Key", {"gap": 4}, [
                field_label("API Key yang Diperiksa"),
                input_box(KEY, icon="search", mono=True),
            ]),
            V("Check Result", {"gap": 10, "padding": 16, "cornerRadius": 18,
                               "fill": C_LOWEST_75, "stroke": OUTLINE_V_80,
                               "strokeWeight": 1, "strokeAlign": "inside"}, [
                H("Result Head", {"mainAlign": "spaceBetween", "gap": 8}, [
                    V("Result Title", {"gap": 2, "width": inner - 120}, [
                        T("AudioBridge Pro", "title_md"),
                        T("Berlaku sampai 4 Jan 2027 · sisa 26 hari", "label_sm", INK_SOFT,
                          width=inner - 120),
                    ]),
                    badge("Aktif", "success"),
                ]),
                meter("Track hari ini (IP Anda)", f"14 / {PER_IP}", 0.12, SUCCESS,
                      inner - 32, h=6),
                meter("Budget server hari ini", f"8,4 / {BUDGET_GB} GB", 0.42, TERT,
                      inner - 32, h=6),
                H("Result Foot", {"mainAlign": "spaceBetween"}, [
                    T("Pulih 00:00 WIB", "label_sm", INK_SOFT),
                    T("Sisa budget 11,6 GB", "label_sm", INK_SOFT),
                ]),
            ]),
            H("Form Footer", {"mainAlign": "max"}, [button_secondary("Periksa Status Key")]),
        ]),
    ])


def card_delete(width=503):
    inner = width - 48
    return glass("Card / Revoke API Key", width, pad=24, gap=16, children=[
        H("Card Head", {"gap": 16, "crossAlign": "min"}, [
            icon_tile("delete_forever", 44, ERROR_C, ON_ERROR, None, 18),
            V("Head Text", {"gap": 4, "width": inner - 64}, [
                T("Hapus API Key", "title_lg"),
                T("Masukkan key dan Password Key yang kamu buat saat menerbitkannya.",
                  "body_md", INK_SOFT, width=inner - 64),
            ]),
        ]),
        V("Form", {"gap": 12}, [
            V("Field / Key", {"gap": 4}, [
                field_label("API Key"),
                input_box("bd_live_...", icon="key_off", mono=True),
            ]),
            V("Field / Password", {"gap": 4}, [
                field_label("Password Key"),
                password_box("••••••••••", muted=True),
            ]),
            H("Form Footer", {"mainAlign": "spaceBetween", "crossAlign": "center",
                              "gap": 8}, [
                T("Tidak bisa dibatalkan.", "label_sm", INK_SOFT),
                button_destructive("Hapus API Key"),
            ]),
        ]),
    ])


def page_header_portal():
    return H("Page Header", {"mainAlign": "spaceBetween", "crossAlign": "max",
                             "gap": 16}, [
        V("Head Text", {"gap": 4, "width": 580}, [
            T("Portal API Key Addon", "display_lg"),
            T("Buat key untuk addon Anda, periksa sisa kuota hari ini, atau cabut "
              "akses yang sudah tidak dipakai.", "body_lg", INK_SOFT, width=580),
        ]),
        button_ghost("Lihat Statistik Admin"),
    ])


def screen_portal_desktop():
    return F("01 · Desktop — Portal API Key", {
        "layout": "vertical", "gap": 32, "padding": [16, PAD_X, 0, PAD_X],
        "width": PAGE_W, "sizingH": "fixed", "sizingV": "hug", "fill": BG,
    }, ambient_glows(PAGE_W, 1200) + [
        header_desktop("portal"),
        V("Main", {"gap": 32}, [
            page_header_portal(),
            H("Portal Grid", {"gap": 24, "crossAlign": "min"}, [
                card_create(COL[7]),
                V("Right Column", {"gap": 24, "width": COL[5]},
                  [card_check(COL[5]), card_delete(COL[5])]),
            ]),
        ]),
        page_footer(),
    ])


# ── desktop · admin ────────────────────────────────────────────────────────
def kpi_card(title, value, sub, icon, tint_bg, tint_fg, meter_ratio=None,
             meter_color=TERT):
    body = [T(value, "display_lg")]
    if meter_ratio is not None:
        body.append(progress(KPI_W - 52, meter_ratio, meter_color, h=6))
    body.append(H("KPI Delta", {"gap": 4}, sub, sizing_h="hug"))
    return glass("Card / KPI — " + title, KPI_W, pad=24, gap=16,
                 props={"height": 196, "sizingV": "fixed", "mainAlign": "spaceBetween"},
                 children=[
                     H("KPI Head", {"mainAlign": "spaceBetween", "crossAlign": "center",
                                    "gap": 8}, [
                         T(title, "title_md", INK_SOFT),
                         icon_tile(icon, 36, tint_bg, tint_fg, None, 18),
                     ]),
                     V("KPI Value", {"gap": 6}, body),
                 ])


def bar_column(value_label, bar_h, color, day_label, label_color=INK_SOFT,
               glow=False):
    bar_props = {"cornerRadius": [18, 18, 0, 0]}
    if glow:
        bar_props["effects"] = accent_glow()
    return V("Bar Column", {"gap": 4, "crossAlign": "center", "mainAlign": "max",
                            "width": 81, "height": 216, "sizingH": "fixed",
                            "sizingV": "fixed"}, [
        T(value_label, "mono_sm", INK_SOFT),
        R("Bar", 40, bar_h, color, [18, 18, 0, 0], props=bar_props),
        T(day_label, "label_sm", label_color),
    ])


def card_chart(width=713):
    cols = [
        ("3.4k", 92, C_HIGHEST, "Sen"), ("3.9k", 104, C_HIGHEST, "Sel"),
        ("4.4k", 118, ACCENT_45, "Rab"), ("4.1k", 108, C_HIGHEST, "Kam"),
        ("5.6k", 160, ACCENT_80, "Jum"), ("4.5k", 122, ACCENT_55, "Sab"),
    ]
    children = [bar_column(v, h, c, d) for v, h, c, d in cols]
    children.append(bar_column("4.8k", 132, ACCENT, "Hari Ini",
                               label_color=ERROR, glow=True))
    return glass("Card / Chart — Daily Tracks", width, pad=24, gap=24, children=[
        H("Chart Head", {"mainAlign": "spaceBetween", "crossAlign": "max", "gap": 12}, [
            V("Head Text", {"gap": 4, "width": 420}, [
                T("Tren Track Harian", "title_lg"),
                T("Track yang diputar seluruh addon dalam 7 hari terakhir.", "body_md",
                  INK_SOFT, width=420),
            ]),
            H("Peak Pill", {"gap": 4, "padding": [4, 12, 4, 12], "fill": C_LOW,
                            "cornerRadius": 999, "stroke": OUTLINE_V,
                            "strokeWeight": 1, "strokeAlign": "inside",
                            "crossAlign": "center"}, [
                T("Puncak: 5.640 track", "label_sm", INK_SOFT),
            ], sizing_h="hug"),
        ]),
        H("Bar Chart", {"gap": 16, "mainAlign": "spaceBetween", "crossAlign": "min",
                        "padding": [16, 0, 0, 0], "height": 216,
                        "sizingV": "fixed", "sizingH": "hug"}, children),
    ])


def card_top_ips(width=503):
    inner = width - 48
    rows = [("103.94.12.7", "118 / 120", 0.98, WARNING),
            ("36.72.190.14", "92 / 120", 0.77, ACCENT),
            ("114.122.8.55", "61 / 120", 0.51, TERT),
            ("202.80.7.19", "12 / 120", 0.10, SUCCESS)]
    items = []
    for ip, usage, ratio, color in rows:
        items.append(V("IP Usage", {"gap": 4}, [
            H("IP Head", {"mainAlign": "spaceBetween", "gap": 8}, [
                T(ip, "mono_md", INK),
                T(usage, "mono_sm", INK_SOFT),
            ]),
            progress(inner - 2, ratio, color),
        ]))
    return glass("Card / Top IP", width, pad=24, gap=16, children=[
        H("Card Head", {"mainAlign": "spaceBetween", "crossAlign": "center", "gap": 8}, [
            V("Head Text", {"gap": 4, "width": inner - 40}, [
                T("IP Paling Aktif Hari Ini", "title_lg"),
                T(f"Batas {PER_IP} track per alamat per hari.", "body_md", INK_SOFT,
                  width=inner - 40),
            ]),
            ICON("monitoring", 18, ACCENT),
        ]),
        V("IP List", {"gap": 16, "padding": [4, 0, 0, 0]}, items),
    ])


ROWS = [
    ("LyricFlow Extension", "bd_live_71c9d2e4a8f103b4", "Aktif", "4 Jan 2027"),
    ("AudioBridge Pro", "bd_live_am94f82c10e7b3d5", "Aktif", "9 Jan 2027"),
    ("BeatSync Spatial", "bd_live_39e2b7a109c441f8", "Tanpa Kuota", "22 Des 2026"),
    ("Waveform Mini Player", "bd_live_84b1c5d923a670e2", "Aktif", "30 Des 2026"),
    ("Legacy Equalizer v1", "bd_live_10f4a8c291d733e9", "Dicabut", "15 Des 2026"),
]
COLS = [("Nama Addon", 300), ("API Key", 250), ("Status", 170), ("Kedaluwarsa", 190)]


def table_row(name, key, status, expiry, header=False):
    kind = {"Aktif": "success", "Tanpa Kuota": "neutral", "Dicabut": "error",
            "Kedaluwarsa": "warning"}
    cells = []
    for label, w in COLS:
        if header:
            content = T(label, "label_sm", INK_SOFT)
        elif label == "Nama Addon":
            content = T(name, "title_md")
        elif label == "API Key":
            content = T(key, "mono_md", INK_SOFT)
        elif label == "Status":
            content = badge(status, kind[status])
        else:
            content = T(expiry, "body_md", INK)
        cells.append(F("Cell / " + label, {
            "layout": "horizontal", "crossAlign": "center", "width": w,
            "sizingH": "fixed", "sizingV": "hug",
        }, [content]))
    if header:
        cells.append(F("Cell / Aksi CRUD", {
            "layout": "horizontal", "mainAlign": "max", "crossAlign": "center",
            "sizingH": "fill", "sizingV": "hug"}, [T("Aksi", "label_sm", INK)]))
    else:
        cells.append(H("Cell / Aksi CRUD", {"mainAlign": "max", "crossAlign": "center",
                                            "gap": 4}, [
            icon_button("content_copy", 32, "#00000000", INK_SOFT),
            icon_button("edit", 32, "#00000000", INK_SOFT),
            icon_button("delete", 32, ERROR_C, ERROR),
        ]))
    return H("Table Header" if header else "Table Row", {
        "gap": 0, "crossAlign": "center", "padding": [14, 24, 14, 24] if header
        else [16, 24, 16, 24],
        "fill": C_LOWEST_60 if header else "#00000000",
    }, cells)


def table_card(width=CONTENT):
    kids = [
        H("Table Toolbar", {"mainAlign": "spaceBetween", "crossAlign": "center",
                            "gap": 16, "padding": [20, 24, 20, 24]}, [
            input_box("Cari nama addon atau key...", icon="search", w=380, height=38),
            H("Toolbar Tools", {"gap": 8, "sizingH": "hug"}, [
                select_box("Semua Status", w=170, height=38),
                select_box("Urut: terbaru", w=160, height=38),
            ], sizing_h="hug"),
        ]),
        divider("Toolbar Rule"),
        table_row("", "", "Aktif", "", header=True),
        divider("Rule 1"),
        table_row(*ROWS[0]), divider("Rule 2"),
        table_row(*ROWS[1]), divider("Rule 3"),
        table_row(*ROWS[2]), divider("Rule 4"),
        table_row(*ROWS[3]), divider("Rule 5"),
        table_row(*ROWS[4]),
        divider("Footer Rule"),
        H("Table Footer", {"mainAlign": "spaceBetween", "crossAlign": "center",
                           "gap": 8, "padding": [12, 24, 12, 24]}, [
            T("Menampilkan 5 dari 5 key", "label_sm", INK_SOFT),
            H("Pager", {"gap": 4, "sizingH": "hug"}, [
                H("Page Pill", {"padding": [6, 12, 6, 12], "cornerRadius": 999,
                                "fill": C_LOW, "crossAlign": "center"}, [
                    T("Sebelumnya", "label_sm", INK)], sizing_h="hug"),
                H("Page Pill", {"padding": [6, 12, 6, 12], "cornerRadius": 999,
                                "fill": C_LOW, "crossAlign": "center"}, [
                    T("Berikutnya", "label_sm", INK)], sizing_h="hug"),
            ], sizing_h="hug"),
        ]),
    ]
    return glass("Table / CRUD API Key", width, pad=0, gap=0,
                 props={"clip": True}, children=kids)


def page_header_admin():
    return H("Page Header", {"mainAlign": "spaceBetween", "crossAlign": "max",
                             "gap": 16}, [
        V("Head Text", {"gap": 4, "width": 620}, [
            T("Ringkasan Admin & Penggunaan", "display_lg"),
            T("Pantau key aktif, pemakaian per alamat IP, dan budget server hari ini.",
              "body_lg", INK_SOFT, width=620),
        ]),
        button_primary("Tambah API Key", icon="add", pad=(10, 24)),
    ])


def screen_admin_desktop():
    return F("02 · Desktop — Admin Ringkasan", {
        "layout": "vertical", "gap": 32, "padding": [16, PAD_X, 0, PAD_X],
        "width": PAGE_W, "sizingH": "fixed", "sizingV": "hug", "fill": BG,
    }, ambient_glows(PAGE_W, 1600) + [
        header_desktop("admin"),
        V("Main", {"gap": 32}, [
            page_header_admin(),
            admin_subnav("ringkasan"),
            H("KPI Row", {"gap": 24, "crossAlign": "min"}, [
                kpi_card("Total API Key", "1.284", [
                    T("942 aktif", "body_md", SUCCESS, fontWeight=500),
                    T("· 342 dicabut", "body_md", INK_SOFT),
                ], "vpn_key", ACCENT_15, ACCENT),
                kpi_card("Track Hari Ini", "4.812", [
                    T("96 alamat IP unik", "body_md", INK_SOFT),
                ], "query_stats", TERT_40, TERT),
                kpi_card("Budget Hari Ini", f"8,4 / {BUDGET_GB} GB", [
                    T("42% terpakai", "body_md", TERT),
                    T("· pulih 00:00 WIB", "body_md", INK_SOFT),
                ], "speed", SUCCESS_C, ON_SUCCESS, meter_ratio=0.42),
            ]),
            H("Analytics Row", {"gap": 24, "crossAlign": "min"}, [
                card_chart(COL[7]), card_top_ips(COL[5]),
            ]),
        ]),
        page_footer(),
    ])



def page_header_keys():
    return H("Page Header", {"mainAlign": "spaceBetween", "crossAlign": "max",
                             "gap": 16}, [
        V("Head Text", {"gap": 4, "width": 620}, [
            T("API Key", "display_lg"),
            T("Terbitkan key baru, ubah status, salin, atau cabut akses tanpa "
              "mengganggu key lain.", "body_lg", INK_SOFT, width=620),
        ]),
        button_primary("Tambah API Key", icon="add", pad=(10, 24)),
    ])


def screen_keys_desktop():
    return F("03 · Desktop — Admin API Key", {
        "layout": "vertical", "gap": 32, "padding": [16, PAD_X, 0, PAD_X],
        "width": PAGE_W, "sizingH": "fixed", "sizingV": "hug", "fill": BG,
    }, ambient_glows(PAGE_W, 1200) + [
        header_desktop("admin"),
        V("Main", {"gap": 32}, [
            page_header_keys(),
            admin_subnav("keys"),
            table_card(CONTENT),
        ]),
        page_footer(),
    ])


def page_header_settings():
    return H("Page Header", {"mainAlign": "spaceBetween", "crossAlign": "max",
                             "gap": 16}, [
        V("Head Text", {"gap": 4, "width": 620}, [
            T("Pengaturan", "display_lg"),
            T("Batas yang berlaku untuk semua key. Perubahan dipakai request "
              "berikutnya, bukan mengubah key yang sudah terbit.", "body_lg",
              INK_SOFT, width=620),
        ]),
        button_primary("Simpan Perubahan", icon="check", pad=(10, 24)),
    ])


def setting_meter_today(width, ratio, label_left, label_right, color=TERT):
    return V("Setting Meter", {"gap": 6}, [
        H("Meter Head", {"mainAlign": "spaceBetween", "gap": 8}, [
            T(label_left, "label_sm", INK_SOFT), T(label_right, "mono_sm", INK)]),
        progress(width, ratio, color, h=6),
    ])


def screen_settings_desktop():
    col = COL[7] - 48
    left = V("Settings Column A", {"gap": 24, "width": COL[7]}, [
        setting_card("Masa Berlaku Key", "Batas atas umur key baru", "key",
                     ACCENT_15, ACCENT, width=COL[7], rows=[
                         setting_row("Durasi maksimal", f"Key baru kedaluwarsa "
                                     f"otomatis setelah {MAX_DAYS} hari.",
                                     number_box(MAX_DAYS, "hari")),
                     ]),
        setting_card("Kuota Harian", "Track per alamat IP dan batas atas per key",
                     "monitoring", TERT_40, TERT, width=COL[7], rows=[
                         setting_row("Kuota per IP", "Fairness: satu alamat tidak "
                                     "bisa menghabiskan katalog.",
                                     number_box(PER_IP, "track / hari")),
                         setting_row("Kuota maksimal per key", "Batas atas kalau "
                                     "admin memberi kuota khusus ke satu key.",
                                     number_box(PER_KEY_MAX, "track / hari")),
                     ]),
    ])
    right = V("Settings Column B", {"gap": 24, "width": COL[5]}, [
        setting_card("Budget Server", "Batas total byte yang boleh dikirim per hari",
                     "speed", SUCCESS_C, ON_SUCCESS, width=COL[5], rows=[
                         setting_row("Budget harian", "Kalau habis, request baru "
                                     "ditolak 403 sampai 00:00 WIB.",
                                     number_box(BUDGET_GB, "GB")),
                         setting_meter_today(COL[5] - 52, 0.42, "Terpakai hari ini",
                                             f"8,4 / {BUDGET_GB} GB"),
                     ]),
        setting_card("Batasan Teknis", "Perlindungan dasar di lapisan HTTP",
                     "shield_lock", ACCENT_15, ACCENT, width=COL[5], rows=[
                         setting_row("Stream bersamaan", "Per alamat IP, dihitung "
                                     "per track.", number_box(SLOTS, "stream")),
                         setting_row("Pembuatan key", "Per alamat IP, mencegah "
                                     "spam key.", number_box(KEY_RATE, "per jam")),
                     ]),
    ])
    return F("04 · Desktop — Pengaturan", {
        "layout": "vertical", "gap": 32, "padding": [16, PAD_X, 0, PAD_X],
        "width": PAGE_W, "sizingH": "fixed", "sizingV": "hug", "fill": BG,
    }, ambient_glows(PAGE_W, 1400) + [
        header_desktop("admin"),
        V("Main", {"gap": 32}, [
            page_header_settings(),
            admin_subnav("pengaturan"),
            alert("Menyimpan perubahan mencatat satu event audit. Key yang sudah "
                  "terbit tetap memakai durasi saat diterbitkan.", kind="info"),
            H("Settings Grid", {"gap": 24, "crossAlign": "min"}, [left, right]),
        ]),
        page_footer(),
    ])


def screen_settings_mobile():
    cards = [
        setting_card("Masa Berlaku Key", "Batas atas umur key baru", "key",
                     ACCENT_15, ACCENT, rows=[
                         setting_row("Durasi maksimal", f"Otomatis {MAX_DAYS} hari.",
                                     number_box(MAX_DAYS, "hari")),
                     ], width=MOB_IN),
        setting_card("Kuota Harian", "Per IP dan batas atas per key", "monitoring",
                     TERT_40, TERT, [
                         setting_row("Kuota per IP", "Track/hari per alamat.",
                                     number_box(PER_IP, "track/hari")),
                         setting_row("Maks per key", "Batas override satu key.",
                                     number_box(PER_KEY_MAX, "track/hari")),
                     ], width=MOB_IN),
        setting_card("Budget Server", "Batas byte per hari", "speed",
                     SUCCESS_C, ON_SUCCESS, [
                         setting_row("Budget harian", "Reset 00:00 WIB.",
                                     number_box(BUDGET_GB, "GB")),
                     ], width=MOB_IN),
        setting_card("Batasan Teknis", "Perlindungan HTTP", "shield_lock",
                     ACCENT_15, ACCENT, [
                         setting_row("Stream bersamaan", "Per IP.",
                                     number_box(SLOTS, "stream")),
                         setting_row("Pembuatan key", "Per IP per jam.",
                                     number_box(KEY_RATE, "per jam")),
                     ], width=MOB_IN),
    ]
    return F("08 · Mobile — Pengaturan", {
        "layout": "vertical", "gap": 16, "padding": [8, 16, 104, 16],
        "width": MOB_W, "sizingH": "fixed", "sizingV": "hug", "fill": BG,
    }, ambient_glows(MOB_W, 1200, mobile=True) + [
        header_mobile(True),
        V("Main", {"gap": 16}, [
            V("Head", {"gap": 4}, [
                T("Pengaturan", "display_md"),
                T("Batas untuk semua key. Berlaku untuk request berikutnya.",
                  "body_md", INK_SOFT, fill_w=True),
            ]),
            admin_subnav("pengaturan"),
        ] + cards + [
            H("Button / Primary Wide", {"mainAlign": "center", "crossAlign": "center",
                                        "gap": 4, "padding": [12, 0, 12, 0],
                                        "fill": PRIMARY, "cornerRadius": 999,
                                        "effects": accent_glow()}, [
                ICON("check", 15, WHITE), T("Simpan Perubahan", "label_lg", WHITE)]),
        ]),
    ])


# ── mobile ─────────────────────────────────────────────────────────────────
def limits_info_mobile(width=None):
    rows = [("Masa berlaku", f"{MAX_DAYS} hari"),
            ("Kuota per IP", f"{PER_IP} track/hari"),
            ("Budget server", f"{BUDGET_GB} GB/hari")]
    kids = [T("Batas yang berlaku", "label_sm", INK_SOFT)]
    for label, value in rows:
        kids.append(H("Limit Row", {"mainAlign": "spaceBetween", "crossAlign": "center",
                                    "padding": [6, 0, 6, 0]}, [
            T(label, "label_sm", INK_SOFT), T(value, "mono_sm", INK)]))
    kids.append(T("Reset 00:00 WIB · diatur admin", "label_sm", OUTLINE,
                  name="Limit Note"))
    p = {"gap": 0, "padding": 12, "cornerRadius": 12, "fill": C_LOW_80,
         "stroke": OUTLINE_V, "strokeWeight": 1, "strokeAlign": "inside",
         "layout": "vertical", "sizingH": "fill", "sizingV": "hug"}
    if width:
        p["width"] = width
        p["sizingH"] = "fixed"
    return F("Limits Info", p, kids)


def card_create_mobile(width=MOB_IN):
    return glass("Card / Create API Key", width, pad=16, gap=16, children=[
        H("Card Head", {"mainAlign": "spaceBetween", "crossAlign": "min", "gap": 8}, [
            H("Head Group", {"gap": 8, "crossAlign": "min"}, [
                icon_tile("add_circle", 40, ACCENT_15, ACCENT, ACCENT_30, 18),
                V("Head Text", {"gap": 2, "width": 190}, [
                    T("Buat API Key Baru", "title_lg"),
                    T("Kuota berlaku untuk semua key", "label_sm", INK_SOFT,
                      width=190),
                ]),
            ], sizing_h="hug"),
            badge("Instan", "success", "sm"),
        ]),
        V("Form", {"gap": 16}, [
            V("Field / Nama", {"gap": 4}, [
                field_label("Nama Addon / Proyek"),
                input_box("Contoh: BeatSync Spatial", height=40),
            ]),
            V("Field / Password", {"gap": 4}, [
                T("Password Key", "label_sm", INK),
                password_box("••••••••", height=40, muted=True),
            ]),
            limits_info_mobile(),
            key_panel(compact=True),
            H("Button / Primary Wide", {"mainAlign": "center", "crossAlign": "center",
                                        "gap": 4, "padding": [12, 0, 12, 0],
                                        "fill": PRIMARY, "cornerRadius": 999,
                                        "effects": accent_glow()}, [
                ICON("key", 15, WHITE), T("Buat API Key", "label_lg", WHITE),
            ]),
        ]),
    ])


def card_check_mobile(width=MOB_IN):
    inner = width - 32
    return glass("Card / Check API Key", width, pad=16, gap=16, children=[
        H("Card Head", {"gap": 8, "crossAlign": "min"}, [
            icon_tile("verified_user", 40, TERT_40, TERT, TERT_30, 18),
            V("Head Text", {"gap": 2, "width": 240}, [
                T("Pengecekan API Key", "title_lg"),
                T("Status key & sisa kuota hari ini", "label_sm", INK_SOFT),
            ]),
        ]),
        V("Form", {"gap": 16}, [
            input_box(KEY, icon="search", mono=True, height=40),
            V("Check Result", {"gap": 8, "padding": 12, "cornerRadius": 18,
                               "fill": C_LOWEST_75, "stroke": OUTLINE_V_80,
                               "strokeWeight": 1, "strokeAlign": "inside"}, [
                H("Result Head", {"mainAlign": "spaceBetween", "gap": 8}, [
                    T("AudioBridge Pro", "title_md"), badge("Aktif", "success", "sm")]),
                meter("Track hari ini (IP Anda)", f"14 / {PER_IP}", 0.12, SUCCESS,
                      inner - 26, h=6),
                meter("Budget server", f"8,4 / {BUDGET_GB} GB", 0.42, TERT,
                      inner - 26, h=6),
                T("Pulih 00:00 WIB", "label_sm", INK_SOFT),
            ]),
            H("Button / Secondary Wide", {"mainAlign": "center", "crossAlign": "center",
                                          "padding": [10, 0, 10, 0], "fill": C_HIGH,
                                          "cornerRadius": 999, "stroke": OUTLINE_V,
                                          "strokeWeight": 1, "strokeAlign": "inside"}, [
                T("Periksa Status Key", "label_lg", INK)]),
        ]),
    ])


def card_delete_mobile(width=MOB_IN):
    return glass("Card / Revoke API Key", width, pad=16, gap=16, children=[
        H("Card Head", {"gap": 8, "crossAlign": "min"}, [
            icon_tile("delete_forever", 40, ERROR_C, ON_ERROR, None, 18),
            V("Head Text", {"gap": 2, "width": 240}, [
                T("Hapus API Key", "title_lg"),
                T("Butuh Password Key", "label_sm", INK_SOFT),
            ]),
        ]),
        V("Form", {"gap": 12}, [
            input_box("bd_live_...", icon="key_off", mono=True, height=40),
            password_box("••••••••", height=40, muted=True),
            H("Button / Destructive Wide", {"mainAlign": "center", "crossAlign": "center",
                                            "padding": [10, 0, 10, 0],
                                            "fill": ERROR_C, "cornerRadius": 999,
                                            "stroke": ERROR_30, "strokeWeight": 1,
                                            "strokeAlign": "inside"}, [
                T("Hapus API Key", "label_lg", ON_ERROR)]),
        ]),
    ])


def mobile_screen(name, main_children, admin=False):
    return F(name, {
        "layout": "vertical", "gap": 16, "padding": [8, 16, 104, 16],
        "width": MOB_W, "sizingH": "fixed", "sizingV": "hug", "fill": BG,
    }, ambient_glows(MOB_W, 1200, mobile=True) + [
        header_mobile(admin), V("Main", {"gap": 24}, main_children)])


def screen_portal_mobile():
    return mobile_screen("05 · Mobile — Portal API Key", [
        V("Hero", {"gap": 4}, [
            T("Portal API Key Addon", "display_md"),
            T("Buat key, cek sisa kuota hari ini, atau cabut akses.", "body_md",
              INK_SOFT, fill_w=True),
        ]),
        card_create_mobile(), card_check_mobile(), card_delete_mobile(),
    ])


def mini_kpi(label, value, delta, delta_color, ratio=None, bar_color=None):
    kids = [T(label, "label_sm", INK_SOFT), T(value, "headline_lg")]
    if ratio is not None:
        kids.append(progress(143, ratio, bar_color, h=5))
    kids.append(T(delta, "label_sm", delta_color))
    return glass("Card / KPI Mini", 175, pad=16, gap=4, children=kids)


def card_chart_mobile(width=MOB_IN):
    bars = [(56, C_HIGHEST, "S"), (64, C_HIGHEST, "S"), (72, ACCENT_45, "R"),
            (66, C_HIGHEST, "K"), (96, ACCENT_80, "J"), (74, ACCENT_55, "S")]
    cols = []
    for h, c, d in bars:
        cols.append(V("Bar Column", {"gap": 4, "crossAlign": "center",
                                     "mainAlign": "max", "width": 39, "height": 128,
                                     "sizingH": "fixed", "sizingV": "fixed"}, [
            R("Bar", 39, h, c, [8, 8, 0, 0]), T(d, "label_sm", INK_SOFT)]))
    cols.append(V("Bar Column", {"gap": 4, "crossAlign": "center", "mainAlign": "max",
                                 "width": 39, "height": 128, "sizingH": "fixed",
                                 "sizingV": "fixed"}, [
        R("Bar", 39, 80, ACCENT, [8, 8, 0, 0], props={"effects": accent_glow()}),
        T("Ini", "label_sm", ERROR)]))
    return glass("Card / Chart — Mobile", width, pad=16, gap=16, children=[
        H("Chart Head", {"mainAlign": "spaceBetween", "crossAlign": "center"}, [
            T("Tren Track Harian", "title_md"),
            T("7 Hari", "label_sm", INK_SOFT),
        ]),
        H("Bar Chart", {"gap": 8, "mainAlign": "spaceBetween", "crossAlign": "min",
                        "padding": [8, 0, 0, 0], "height": 128,
                        "sizingV": "fixed", "sizingH": "hug"}, cols),
    ])


def card_top_ips_mobile(width=MOB_IN):
    inner = width - 32
    rows = [("103.94.12.7", "118 / 120", 0.98, WARNING),
            ("36.72.190.14", "92 / 120", 0.77, ACCENT)]
    kids = []
    for ip, usage, ratio, color in rows:
        kids.append(V("IP Usage", {"gap": 4}, [
            H("IP Head", {"mainAlign": "spaceBetween"}, [
                T(ip, "mono_sm", INK), T(usage, "mono_sm", INK_SOFT)]),
            progress(inner - 2, ratio, color, h=5),
        ]))
    return glass("Card / Top IP", width, pad=16, gap=16, children=[
        H("Card Head", {"mainAlign": "spaceBetween", "crossAlign": "center"}, [
            T("IP Paling Aktif", "title_md"),
            T(f"cap {PER_IP}/hari", "label_sm", INK_SOFT)]),
        V("IP List", {"gap": 12}, kids),
    ])


def mini_key_card(name, key, status, expiry, kind):
    return glass("Card / Key Row", MOB_IN, pad=16, gap=8, children=[
        H("Row Head", {"mainAlign": "spaceBetween", "gap": 8}, [
            T(name, "title_md"), badge(status, kind, "sm")]),
        T(key, "mono_sm", INK_SOFT),
        H("Row Foot", {"mainAlign": "spaceBetween", "crossAlign": "center"}, [
            T(expiry, "label_sm", INK),
            H("Row Actions", {"gap": 4, "sizingH": "hug"}, [
                icon_button("edit", 28, C_HIGH, INK_SOFT, 15),
                icon_button("delete", 28, ERROR_C, ERROR, 15),
            ], sizing_h="hug"),
        ]),
    ])


def screen_admin_mobile():
    return mobile_screen("06 · Mobile — Admin Ringkasan", admin=True, main_children=[
        H("Head Row", {"mainAlign": "spaceBetween", "crossAlign": "min", "gap": 8}, [
            V("Head Text", {"gap": 4, "width": 250}, [
                T("Admin Panel", "display_md"),
                T("Key, pemakaian IP & budget.", "body_md", INK_SOFT, width=250),
            ]),
        ]),
        admin_subnav("ringkasan"),
        H("KPI Grid", {"gap": 8}, [
            mini_kpi("Total Key", "1.284", "942 aktif", SUCCESS),
            mini_kpi("Budget Hari Ini", "8,4 GB", "42% dari 20 GB", TERT, 0.42, TERT),
        ]),
        card_chart_mobile(),
        card_top_ips_mobile(),
    ])


def screen_keys_mobile():
    return mobile_screen("07 · Mobile — Admin API Key", admin=True, main_children=[
        H("Head Row", {"mainAlign": "spaceBetween", "crossAlign": "min", "gap": 8}, [
            V("Head Text", {"gap": 4, "width": 230}, [
                T("API Key", "display_md"),
                T("Kelola key yang terbit.", "body_md", INK_SOFT, width=230),
            ]),
            H("Button / Primary Compact", {"gap": 4, "padding": [8, 14, 8, 14],
                                           "fill": PRIMARY, "cornerRadius": 999,
                                           "crossAlign": "center",
                                           "effects": accent_glow()}, [
                ICON("add", 15, WHITE), T("Tambah", "label_lg", WHITE)],
              sizing_h="hug"),
        ]),
        admin_subnav("keys"),
        input_box("Cari addon atau key...", icon="search", height=36),
        V("Key List Section", {"gap": 12}, [
            H("List Head", {"mainAlign": "spaceBetween", "crossAlign": "center"}, [
                T("Semua key", "title_md"),
                T("4 key", "label_sm", INK_SOFT)]),
            mini_key_card("LyricFlow Extension", "bd_live_71c9d2e4a8f1",
                          "Aktif", "sisa 26 hari", "success"),
            mini_key_card("AudioBridge Pro", "bd_live_am94f82c10e7",
                          "Aktif", "sisa 31 hari", "success"),
            mini_key_card("BeatSync Spatial", "bd_live_39e2b7a109c4",
                          "Tanpa Kuota", "sisa 13 hari", "neutral"),
            mini_key_card("Legacy Equalizer v1", "bd_live_10f4a8c291d7",
                          "Dicabut", "sisa 6 hari", "error"),
        ]),
    ])


# ── admin: dialog tambah key ───────────────────────────────────────────────
def admin_key_form(width=520, unlimited=False, issued=False, mobile=False):
    inner = width - 64
    if issued:
        body = [
            V("Issued Body", {"gap": 16}, [
                alert("Key terbit. Salin sekarang — API key tidak bisa dilihat lagi.",
                      kind="success"),
                copy_row("API Key", "bd_live_39e2b7a109c441f8"),
                H("Issued Meta", {"mainAlign": "spaceBetween", "gap": 8}, [
                    T("BeatSync Spatial", "label_sm", INK),
                    T(f"Berlaku {MAX_DAYS} hari", "label_sm", INK_SOFT)]),
                T("Simpan sekarang. Key tidak bisa dilihat lagi setelah dialog "
                  "ini ditutup.", "label_sm", INK_SOFT, fill_w=True),
            ]),
        ]
        footer = [H("Modal Footer", {"mainAlign": "max", "gap": 8}, [
            button_secondary("Tutup", pad=(10, 24)),
            button_primary("Salin Key", icon="content_copy", pad=(10, 24)),
        ])]
        head = [H("Modal Head", {"gap": 16, "crossAlign": "min"}, [
            icon_tile("check_circle", 44, SUCCESS_C, ON_SUCCESS, None, 18),
            V("Head Text", {"gap": 4, "width": inner - 62}, [
                T("API Key Terbit", "title_lg"),
                T("Satu key baru aktif dan siap dipakai addon.", "body_md", INK_SOFT,
                  width=inner - 60),
            ]),
        ])]
    else:
        rows = [
            H("Limit Row", {"gap": 12}, [
                V("Field / Track", {"gap": 4}, [
                    T("Track/hari" if mobile else "Kuota harian (track)",
                      "label_sm", INK),
                    number_box("" if unlimited else "40",
                               "track/hari" if not unlimited else "tak terbatas"),
                ]),
                V("Field / Data", {"gap": 4}, [
                    T("Data/hari" if mobile else "Batas data harian",
                      "label_sm", INK),
                    number_box("" if unlimited else "2",
                               "GB/hari" if not unlimited else "tak terbatas"),
                ]),
            ]),
            F("Unlimited Row", {
                "layout": "horizontal", "mainAlign": "spaceBetween",
                "crossAlign": "center", "gap": 12, "padding": [10, 14, 10, 14],
                "fill": ACCENT_15 if unlimited else C_LOW_80,
                "stroke": ACCENT_30 if unlimited else OUTLINE_V,
                "strokeWeight": 1, "strokeAlign": "inside", "cornerRadius": 12,
                "sizingH": "fill", "sizingV": "hug",
            }, [
                V("Unlimited Text", {"gap": 2, "sizingH": "fill"}, [
                    T("Tanpa batas (unlimited)", "title_md", INK),
                    T("Melewati kuota per IP dan budget server." if not unlimited
                      else "Key ini tidak dihitung ke kuota per IP maupun budget.",
                      "label_sm", INK_SOFT, fill_w=True),
                ]),
                switch(unlimited),
            ]),
            T("Kosongkan angka untuk ikut batas global. Maksimal per key mengikuti "
              "Pengaturan.", "label_sm", INK_SOFT, fill_w=True),
            H("Admin Key Note", {"gap": 6, "crossAlign": "min"}, [
                ICON("shield_lock", 13, OUTLINE),
                T("Key buatan admin tidak memakai Password Key — pencabutan dilakukan "
                  "dari tabel, tanpa kata sandi.", "label_sm", INK_SOFT, fill_w=True),
            ]),
        ]
        head = [H("Modal Head", {"gap": 16, "crossAlign": "min"}, [
            icon_tile("vpn_key", 44, ACCENT_15, ACCENT, ACCENT_30, 18),
            V("Head Text", {"gap": 4, "width": inner - 62}, [
                T("Tambah API Key", "title_lg"),
                T("Atur batas khusus untuk key ini, atau biarkan ikut global.",
                  "body_md", INK_SOFT, width=inner - 60),
            ]),
        ])]
        body = [
            V("Field / Nama", {"gap": 4}, [
                T("Nama Addon", "label_sm", INK),
                input_box("Contoh: StudioEQ Addon", height=42),
            ]),
            V("Limit Body", {"gap": 16}, rows),
            H("Valid Row", {"gap": 6, "crossAlign": "center"}, [
                ICON("shield_lock", 13, OUTLINE),
                T(f"Masa berlaku {MAX_DAYS} hari, mengikuti Pengaturan.",
                  "label_sm", INK_SOFT, fill_w=True),
            ]),
        ]
        footer = [H("Modal Footer", {"mainAlign": "max", "gap": 8}, [
            button_secondary("Batal", pad=(10, 24)),
            button_primary("Terbitkan Key", icon="check", pad=(10, 24)),
        ])]

    return glass("Dialog / Tambah API Key", width, pad=32 if not mobile else 24,
                 gap=24, children=head + [V("Dialog Body", {"gap": 16}, body)] + footer,
                 props={"fill": C_LOWEST_90})


def status_switch(active=True):
    """Segmented Aktif / Dicabut — the reversible state (delete is separate)."""
    active_pill = H("Status Pill / Aktif", {
        "gap": 4, "padding": [7, 14, 7, 14], "cornerRadius": 999,
        "crossAlign": "center", "fill": SUCCESS_C if active else "#00000000"},
        [ICON("check", 13, ON_SUCCESS if active else INK_SOFT),
         T("Aktif", "label_sm", ON_SUCCESS if active else INK_SOFT)], sizing_h="hug")
    revoked_pill = H("Status Pill / Dicabut", {
        "gap": 4, "padding": [7, 14, 7, 14], "cornerRadius": 999,
        "crossAlign": "center", "fill": ERROR_C if not active else "#00000000"},
        [ICON("close", 13, ON_ERROR if not active else INK_SOFT),
         T("Dicabut", "label_sm", ON_ERROR if not active else INK_SOFT)],
        sizing_h="hug")
    return H("Status Switch", {"gap": 2, "padding": 3, "fill": C_LOW_80,
                               "cornerRadius": 999, "stroke": OUTLINE_V_80,
                               "strokeWeight": 1, "strokeAlign": "inside",
                               "sizingH": "hug"}, [active_pill, revoked_pill],
             sizing_h="hug")


def admin_key_edit(width=560, unlimited=False, mobile=False):
    """Edit dialog: every limit, the status, and the lifetime — all admin-editable."""
    inner = width - 64
    field_row = [
        V("Field / Track", {"gap": 4}, [
            T("Track/hari" if mobile else "Kuota harian (track)", "label_sm", INK),
            number_box("" if unlimited else "40",
                       "tak terbatas" if unlimited else "track/hari"),
        ]),
        V("Field / Data", {"gap": 4}, [
            T("Data/hari" if mobile else "Batas data harian", "label_sm", INK),
            number_box("" if unlimited else "2",
                       "tak terbatas" if unlimited else "GB/hari"),
        ]),
    ]
    key_row = H("Key Readonly", {
        "mainAlign": "spaceBetween", "crossAlign": "center", "gap": 8,
        "padding": [10, 12, 10, 12], "fill": C_LOWEST_80, "cornerRadius": 12,
        "stroke": OUTLINE_V_60, "strokeWeight": 1, "strokeAlign": "inside",
    }, [T("bd_live_am94f82c10e7…", "mono_md", INK_SOFT),
        icon_button("content_copy", 32, C_HIGH, INK_SOFT, 15)])
    return glass("Dialog / Edit API Key", width, pad=32 if not mobile else 24,
                 gap=20, props={"fill": C_LOWEST_90}, children=[
        H("Modal Head", {"gap": 16, "crossAlign": "min"}, [
            icon_tile("edit", 44, ACCENT_15, ACCENT, ACCENT_30, 18),
            V("Head Text", {"gap": 4, "width": inner - 62}, [
                T("Edit API Key", "title_lg"),
                T("Semua batasan, status, dan masa berlaku bisa diubah admin.",
                  "body_md", INK_SOFT, width=inner - 62),
            ]),
        ]),
        V("Dialog Body", {"gap": 14}, [
            V("Field / Nama", {"gap": 4}, [
                T("Nama Addon", "label_sm", INK),
                input_box("BeatSync Spatial", height=42),
            ]),
            V("Field / Key", {"gap": 4}, [
                T("API Key", "label_sm", INK),
                key_row,
            ]),
            H("Status Row", {"mainAlign": "spaceBetween", "crossAlign": "center",
                             "gap": 12}, [
                V("Status Text", {"gap": 2, "sizingH": "fill"}, [
                    T("Status", "title_md", INK),
                    T("Dicabut bisa dipulihkan; hapus tidak.", "label_sm", INK_SOFT,
                      fill_w=True),
                ]),
                status_switch(True),
            ]),
            H("Lifetime Row", {"gap": 12}, [
                V("Field / Durasi", {"gap": 4}, [
                    T("Masa berlaku", "label_sm", INK),
                    number_box(MAX_DAYS, "hari"),
                ]),
                V("Field / Slots", {"gap": 4}, [
                    T("Stream bersamaan" if not mobile else "Stream", "label_sm", INK),
                    number_box("", "per IP"),
                ]),
            ]),
            T(f"Maksimal {MAX_DAYS} hari, mengikuti Pengaturan — berlaku s/d "
              f"8 Jan 2027.", "label_sm", INK_SOFT, fill_w=True),
            H("Limit Row", {"gap": 12}, field_row),
            F("Unlimited Row", {
                "layout": "horizontal", "mainAlign": "spaceBetween",
                "crossAlign": "center", "gap": 12, "padding": [10, 14, 10, 14],
                "fill": ACCENT_15 if unlimited else C_LOW_80,
                "stroke": ACCENT_30 if unlimited else OUTLINE_V, "strokeWeight": 1,
                "strokeAlign": "inside", "cornerRadius": 12, "sizingH": "fill",
                "sizingV": "hug",
            }, [
                V("Unlimited Text", {"gap": 2, "sizingH": "fill"}, [
                    T("Tanpa batas (unlimited)", "title_md", INK),
                    T("Melewati kuota per IP dan budget server." if not unlimited
                      else "Key ini tidak dihitung ke kuota per IP maupun budget.",
                      "label_sm", INK_SOFT, fill_w=True),
                ]),
                switch(unlimited),
            ]),
            H("Admin Key Note", {"gap": 6, "crossAlign": "min"}, [
                ICON("shield_lock", 13, OUTLINE),
                T("Key buatan admin tanpa Password Key — pencabutan dari tabel, "
                  "tanpa kata sandi.", "label_sm", INK_SOFT, fill_w=True),
            ]),
        ]),
        H("Modal Footer", {"mainAlign": "max", "gap": 8}, [
            button_secondary("Batal", pad=(10, 24)),
            button_primary("Simpan Perubahan", icon="check", pad=(10, 24)),
        ]),
    ])


def delete_modal(width=440):
    return glass("Dialog / Hapus API Key", width, pad=32, gap=24,
                 props={"fill": C_LOWEST_90}, children=[
        H("Modal Head", {"gap": 16, "crossAlign": "min"}, [
            icon_tile("delete_forever", 44, ERROR_C, ON_ERROR, None, 18),
            V("Head Text", {"gap": 4, "width": width - 130}, [
                T("Hapus API Key Permanen?", "title_lg"),
                T("Addon yang memakai key ini langsung kehilangan akses.",
                  "body_md", INK_SOFT, width=width - 130),
            ]),
        ]),
        V("Modal Detail", {"gap": 8, "padding": 16, "cornerRadius": 18,
                           "fill": C_LOWEST_90, "stroke": ERROR_40,
                           "strokeWeight": 1, "strokeAlign": "inside"}, [
            H("Detail Row", {"mainAlign": "spaceBetween"}, [
                T("Nama Addon", "label_sm", INK_SOFT),
                T("BeatSync Spatial Audio", "title_md")]),
            H("Detail Row", {"mainAlign": "spaceBetween"}, [
                T("API Key", "label_sm", INK_SOFT),
                T("bd_live_39e2…41f8", "mono_sm", ERROR)]),
        ]),
        H("Delete Note", {"gap": 6, "crossAlign": "min"}, [
            ICON("warning", 13, ERROR),
            T("Admin tidak perlu Password Key. Cukup konfirmasi — ini satu-satunya "
              "pengaman.", "label_sm", INK_SOFT, fill_w=True),
        ]),
        H("Modal Footer", {"mainAlign": "max", "gap": 8}, [
            button_secondary("Batal", pad=(10, 24)),
            button_destructive("Ya, Hapus", pad=(10, 24)),
        ]),
    ])


def delete_dialog(width, unlimited=False, mobile=False):
    return delete_modal(width)


def issued_dialog(width, unlimited=False, mobile=False):
    return admin_key_form(width, False, True, mobile)


def dialog_screen(base_fn, name, width, modal_width, unlimited=False, issued=False,
                  mobile=False, modal_fn=None):
    frame = base_fn()
    frame["name"] = name
    props = frame.setdefault("props", {})
    props.update({"height": 900 if not mobile else 844, "sizingV": "fixed",
                  "clip": True})
    if modal_fn is None:
        modal = admin_key_form(modal_width, unlimited, issued, mobile)
    else:
        modal = modal_fn(modal_width, unlimited, mobile)
    layer = F("Dialog Layer", {
        "absolute": True, "x": 0, "y": 0, "width": width,
        "height": 900 if not mobile else 844, "sizingH": "fixed",
        "sizingV": "fixed", "layout": "vertical", "mainAlign": "center",
        "crossAlign": "center", "clip": False,
    }, [modal])
    scrim = F("Scrim", {
        "absolute": True, "x": 0, "y": 0, "width": width,
        "height": 900 if not mobile else 844, "sizingH": "fixed",
        "sizingV": "fixed", "fill": "#000000B3",
        "effects": [{"type": "backgroundBlur", "radius": 8, "visible": True}],
    })
    frame["children"] = frame.get("children", []) + [scrim, layer]
    return frame


# ── login ──────────────────────────────────────────────────────────────────
def login_card(width=420, error=False):
    inner = width - 64
    fields = [
        V("Field / Password", {"gap": 4}, [
            T("Kata Sandi Admin", "label_lg", INK),
            input_box("••••••••••••", icon="shield_lock", height=44),
        ]),
    ]
    if error:
        fields.append(alert("Kata sandi salah. Sisa 4 percobaan sebelum jeda 15 menit."))
    fields.append(H("Button / Primary Block", {
        "mainAlign": "center", "crossAlign": "center", "gap": 8,
        "padding": [12, 0, 12, 0], "fill": PRIMARY, "cornerRadius": 999,
        "effects": accent_glow(), "sizingH": "fill"}, [
        ICON("shield_lock", 15, WHITE), T("Masuk", "label_lg", WHITE)]))
    fields.append(H("Login Meta", {"mainAlign": "spaceBetween", "gap": 8,
                                   "sizingH": "fill"}, [
        T("Sesi berakhir 12 jam", "label_sm", INK_SOFT),
        T("Kembali ke portal", "label_sm", ACCENT),
    ]))
    return glass("Login Card", width, pad=32, gap=24, children=[
        V("Login Head", {"gap": 8, "crossAlign": "center"}, [
            brand_mark(40, 20, "title_lg"),
            T("Masuk ke Admin Panel", "headline_md"),
            T("Masuk dengan kata sandi operator addon.", "body_md", INK_SOFT,
              align="center", width=inner),
        ]),
        V("Login Form", {"gap": 16}, fields),
        H("Login Foot", {"gap": 6, "crossAlign": "min",
                         "padding": [12, 0, 0, 0]}, [
            ICON("shield_lock", 13, OUTLINE),
            T("Hanya untuk operator. Portal publik tidak butuh kata sandi.",
              "label_sm", INK_SOFT, fill_w=True),
        ]),
    ])


def screen_login_desktop(error=False):
    name = ("09b · Desktop — Login (salah sandi)" if error
            else "09 · Desktop — Login Admin")
    return F(name, {
        "layout": "vertical", "mainAlign": "center", "crossAlign": "center",
        "gap": 24, "padding": 24, "width": PAGE_W, "height": 900,
        "sizingH": "fixed", "sizingV": "fixed", "fill": BG,
    }, ambient_glows(PAGE_W, 900) + [
        login_card(420, error),
        T("BD Addon · BitChord Desktop Console", "label_sm", OUTLINE),
    ])


def screen_login_mobile(error=False):
    name = ("10b · Mobile — Login (salah sandi)" if error
            else "10 · Mobile — Login Admin")
    return F(name, {
        "layout": "vertical", "mainAlign": "center", "crossAlign": "center",
        "gap": 0, "padding": 16, "width": MOB_W, "height": 844,
        "sizingH": "fixed", "sizingV": "fixed", "fill": BG,
    }, ambient_glows(MOB_W, 844, mobile=True) + [
        login_card(MOB_IN, error),
    ])


# ── component library ──────────────────────────────────────────────────────
def comp_item(label, comp):
    return V("Item / " + label, {"gap": 10}, [T(label, "label_sm", OUTLINE), comp])


def component_column(name, width, items):
    return V(name, {"gap": 36, "width": width, "sizingH": "fixed"}, items)


def swatch(name, hexv):
    return V("Swatch / " + name, {"gap": 6, "width": 104, "sizingH": "fixed"}, [
        R("Chip", 104, 56, hexv, 12, props={"stroke": OUTLINE_V_60, "strokeWeight": 1,
                                            "strokeAlign": "inside"}),
        T(name, "label_sm", INK),
        T(hexv.upper(), "mono_sm", INK_SOFT, name=name + " hex"),
    ])


def type_row(label, style, sample):
    return H("Type / " + label, {"gap": 24, "crossAlign": "baseline"}, [
        F("Spec", {"layout": "horizontal", "width": 236, "sizingH": "fixed",
                   "sizingV": "hug"}, [T(label, "mono_sm", INK_SOFT)]),
        T(sample, style, INK),
    ])


def components_page():
    tokens = V("Group / Tokens", {"gap": 24}, [
        H("Color Row", {"gap": 16, "crossAlign": "min", "sizingH": "hug"}, [
            swatch("Canvas", BG), swatch("Glass", "#20222B"),
            swatch("Ink", INK), swatch("Soft", INK_SOFT),
            swatch("Accent", ACCENT), swatch("Primary", PRIMARY),
            swatch("Success", SUCCESS), swatch("Warning", WARNING),
            swatch("Error", ERROR),
        ], sizing_h="hug"),
        V("Type Column", {"gap": 12}, [
            type_row("display-lg · Alata 40/46", "display_lg", "Portal API Key Addon"),
            type_row("headline-md · Alata 22/28", "headline_md", "Buat API Key Baru"),
            type_row("title-lg · Instrument Sans 18/24", "title_lg", "Pengecekan API Key"),
            type_row("body-md · Instrument Sans 14/20", "body_md",
                     "Terbitkan key untuk satu addon. Kuota berlaku untuk semua key."),
            type_row("label-sm · Instrument Sans 12/16", "label_sm",
                     "Pulih 00:00 WIB · sisa budget 11,6 GB"),
            type_row("mono-md · Spline Sans Mono 13/18", "mono_md", KEY),
        ]),
    ])

    badges = V("Group / Badges", {"gap": 10}, [
        comp_item("Badge · Success", C("Badge/Success", {
            "layout": "horizontal", "gap": 6, "padding": [4, 10, 4, 10],
            "fill": SUCCESS_C, "cornerRadius": 999, "crossAlign": "center",
            "sizingH": "hug", "sizingV": "hug"},
            [E("dot", 6, 6, SUCCESS), T("Aktif", "label_sm", ON_SUCCESS)])),
        comp_item("Badge · Warning", C("Badge/Warning", {
            "layout": "horizontal", "gap": 6, "padding": [4, 10, 4, 10],
            "fill": WARNING_C, "cornerRadius": 999, "crossAlign": "center",
            "sizingH": "hug", "sizingV": "hug"},
            [E("dot", 6, 6, WARNING), T("Kedaluwarsa", "label_sm", ON_WARNING)])),
        comp_item("Badge · Error", C("Badge/Error", {
            "layout": "horizontal", "gap": 6, "padding": [4, 10, 4, 10],
            "fill": ERROR_C, "cornerRadius": 999, "crossAlign": "center",
            "sizingH": "hug", "sizingV": "hug"},
            [E("dot", 6, 6, ERROR), T("Dicabut", "label_sm", ON_ERROR)])),
        comp_item("Badge · Neutral", C("Badge/Neutral", {
            "layout": "horizontal", "gap": 6, "padding": [4, 10, 4, 10],
            "fill": C_HIGH, "cornerRadius": 999, "crossAlign": "center",
            "sizingH": "hug", "sizingV": "hug"},
            [E("dot", 6, 6, INK_SOFT), T("Tanpa Kuota", "label_sm", INK)])),
    ])
    buttons = V("Group / Buttons", {"gap": 10}, [
        comp_item("Button · Primary", C("Button/Primary", {
            "layout": "horizontal", "gap": 8, "padding": [12, 24, 12, 24],
            "fill": PRIMARY, "cornerRadius": 999, "crossAlign": "center",
            "effects": accent_glow(), "sizingH": "hug", "sizingV": "hug"},
            [ICON("key", 15, WHITE), T("Buat API Key", "label_lg", WHITE)])),
        comp_item("Button · Secondary", C("Button/Secondary", {
            "layout": "horizontal", "gap": 8, "padding": [10, 24, 10, 24],
            "fill": C_HIGH, "cornerRadius": 999, "stroke": OUTLINE_V,
            "strokeWeight": 1, "strokeAlign": "inside", "crossAlign": "center",
            "sizingH": "hug", "sizingV": "hug"},
            [T("Periksa Status Key", "label_lg", INK)])),
        comp_item("Button · Destructive", C("Button/Destructive", {
            "layout": "horizontal", "gap": 8, "padding": [10, 24, 10, 24],
            "fill": ERROR_C, "cornerRadius": 999, "stroke": ERROR_30,
            "strokeWeight": 1, "strokeAlign": "inside", "crossAlign": "center",
            "sizingH": "hug", "sizingV": "hug"},
            [T("Hapus API Key", "label_lg", ON_ERROR)])),
        comp_item("Button · Ghost Glass", C("Button/Ghost", {
            "layout": "horizontal", "gap": 4, "padding": [10, 16, 10, 16],
            "fill": GLASS_FILL, "cornerRadius": 999, "stroke": GLASS_STROKE,
            "strokeWeight": 1, "strokeAlign": "inside", "crossAlign": "center",
            "effects": glow_effects(), "sizingH": "hug", "sizingV": "hug"},
            [ICON("analytics", 15, ACCENT), T("Lihat Statistik Admin", "label_lg", INK)])),
        comp_item("Button · Icon", C("Button/Icon", {
            "layout": "horizontal", "mainAlign": "center", "crossAlign": "center",
            "width": 36, "height": 36, "fill": C_HIGH, "cornerRadius": 999,
            "sizingH": "fixed", "sizingV": "fixed"}, [ICON("content_copy", 15, INK)])),
    ])
    inputs = V("Group / Inputs", {"gap": 10}, [
        comp_item("Input · Text", C("Input/Text", {
            "layout": "vertical", "gap": 4, "width": 340, "sizingH": "fixed",
            "sizingV": "hug"}, [
            T("Nama Addon / Proyek", "label_lg", INK),
            input_box("Contoh: BeatSync Spatial Audio"),
            T("Tampil di admin panel.", "label_sm", INK_SOFT),
        ])),
        comp_item("Input · With Icon", C("Input/With Icon", {
            "layout": "vertical", "gap": 4, "width": 340, "sizingH": "fixed",
            "sizingV": "hug"}, [
            T("API Key", "label_lg", INK),
            input_box("bd_live_...", icon="search", mono=True),
        ])),
        comp_item("Input · Password Key", C("Input/Password", {
            "layout": "vertical", "gap": 4, "width": 340, "sizingH": "fixed",
            "sizingV": "hug"}, [
            T("Password Key", "label_lg", INK),
            password_box("••••••••••", muted=True),
            T("Dipakai untuk mencabut key ini.", "label_sm", INK_SOFT),
        ])),
        comp_item("Select", C("Select", {
            "layout": "vertical", "gap": 4, "width": 340, "sizingH": "fixed",
            "sizingV": "hug"}, [
            T("Filter status", "label_lg", INK),
            select_box("Semua Status"),
        ])),
        comp_item("Input · Read-only (masa berlaku)", C("Input/Readonly", {
            "layout": "vertical", "gap": 4, "width": 340, "sizingH": "fixed",
            "sizingV": "hug"}, [
            T("Masa Berlaku", "label_lg", INK),
            readonly_box("30 hari", hint="maks"),
            T("Default dan maksimal 30 hari.", "label_sm", INK_SOFT),
        ])),
        comp_item("Field · Number (dengan satuan)", C("Field/Number", {
            "layout": "vertical", "gap": 4, "width": 340, "sizingH": "fixed",
            "sizingV": "hug"}, [
            T("Kuota per IP", "label_lg", INK),
            number_box(PER_IP, "track / hari"),
            T("Fairness harian per alamat.", "label_sm", INK_SOFT),
        ])),
        comp_item("Meter · Per-IP", C("Meter/PerIP", {
            "layout": "vertical", "gap": 6, "width": 340, "sizingH": "fixed",
            "sizingV": "hug"}, [
            meter("Track hari ini (IP Anda)", f"14 / {PER_IP}", 0.12, SUCCESS, 340, h=6),
        ])),
        comp_item("Meter · Budget", C("Meter/Budget", {
            "layout": "vertical", "gap": 6, "width": 340, "sizingH": "fixed",
            "sizingV": "hug"}, [
            meter("Budget server hari ini", f"8,4 / {BUDGET_GB} GB", 0.42, TERT, 340,
                  h=6),
        ])),
    ])
    cards = V("Group / Cards", {"gap": 10}, [
        comp_item("Card · Action (form shell)", C("Card/Action", {
            "layout": "vertical", "gap": 24, "padding": 24, "width": 380,
            "fill": GLASS_FILL, "stroke": GLASS_STROKE, "strokeWeight": 1,
            "strokeAlign": "inside", "cornerRadius": 26, "effects": glow_effects(),
            "sizingH": "fixed", "sizingV": "hug"}, [
            H("Card Head", {"gap": 16, "crossAlign": "min"}, [
                icon_tile("verified_user", 44, TERT_40, TERT, TERT_30, 18),
                V("Head Text", {"gap": 4, "width": 220}, [
                    T("Pengecekan API Key", "title_lg"),
                    T("Cek status key dan sisa kuota hari ini.", "body_md",
                      INK_SOFT, width=220),
                ]),
            ]),
            input_box(KEY, icon="search", mono=True),
            button_secondary("Periksa Status Key"),
        ])),
        comp_item("Card · Settings", C("Card/Settings", {
            "layout": "vertical", "gap": 20, "padding": 24, "width": 380,
            "fill": GLASS_FILL, "stroke": GLASS_STROKE, "strokeWeight": 1,
            "strokeAlign": "inside", "cornerRadius": 26, "effects": glow_effects(),
            "sizingH": "fixed", "sizingV": "hug"}, [
            H("Setting Head", {"mainAlign": "spaceBetween", "crossAlign": "center",
                               "gap": 8}, [
                V("Head Text", {"gap": 2}, [
                    T("Masa Berlaku Key", "title_lg"),
                    T("Batas atas umur key baru", "label_sm", INK_SOFT, fill_w=True)]),
                icon_tile("key", 36, ACCENT_15, ACCENT, None, 18),
            ]),
            setting_row("Durasi maksimal", f"Key baru kedaluwarsa otomatis "
                        f"setelah {MAX_DAYS} hari.", number_box(MAX_DAYS, "hari")),
        ])),
        comp_item("Card · KPI", C("Card/KPI", {
            "layout": "vertical", "gap": 16, "padding": 24, "width": 340,
            "height": 196, "fill": GLASS_FILL, "stroke": GLASS_STROKE,
            "strokeWeight": 1, "strokeAlign": "inside", "cornerRadius": 26,
            "effects": glow_effects(), "sizingH": "fixed", "sizingV": "fixed",
            "mainAlign": "spaceBetween"}, [
            H("KPI Head", {"mainAlign": "spaceBetween", "crossAlign": "center"}, [
                T("Budget Hari Ini", "title_md", INK_SOFT),
                icon_tile("speed", 36, SUCCESS_C, ON_SUCCESS, None, 18),
            ]),
            V("KPI Value", {"gap": 6}, [
                T(f"8,4 / {BUDGET_GB} GB", "display_lg"),
                progress(292, 0.42, TERT, h=6),
                T("42% terpakai · pulih 00:00 WIB", "body_md", INK_SOFT),
            ]),
        ])),
    ])
    feedback = V("Group / Feedback", {"gap": 10}, [
        comp_item("Alert · Error", C("Alert/Error", {
            "layout": "horizontal", "gap": 8, "padding": [10, 12, 10, 12],
            "fill": ERROR_C, "cornerRadius": 12, "stroke": ERROR_30,
            "strokeWeight": 1, "strokeAlign": "inside", "crossAlign": "center",
            "width": 340, "sizingH": "fixed", "sizingV": "hug"},
            [ICON("error", 15, ON_ERROR),
             T("Kata sandi salah. Sisa 4 percobaan.", "label_sm", ON_ERROR,
               fill_w=True)])),
        comp_item("Alert · Info", C("Alert/Info", {
            "layout": "horizontal", "gap": 8, "padding": [10, 12, 10, 12],
            "fill": TERT_C, "cornerRadius": 12, "stroke": TERT_30,
            "strokeWeight": 1, "strokeAlign": "inside", "crossAlign": "center",
            "width": 340, "sizingH": "fixed", "sizingV": "hug"},
            [ICON("monitoring", 15, "#DBEAFE"),
             T("Kuota per IP dan budget server, bukan per key.", "label_sm",
               "#DBEAFE", fill_w=True)])),
        comp_item("Switch · Off", C("Switch/Off", {
            "layout": "horizontal", "mainAlign": "min", "crossAlign": "center",
            "width": 52, "height": 30, "fill": C_HIGH, "cornerRadius": 999,
            "stroke": OUTLINE_V, "strokeWeight": 1, "strokeAlign": "inside",
            "padding": 4, "sizingH": "fixed", "sizingV": "fixed"},
            [E("Knob", 22, 22, INK_SOFT)])),
        comp_item("Switch · On", C("Switch/On", {
            "layout": "horizontal", "mainAlign": "max", "crossAlign": "center",
            "width": 52, "height": 30, "fill": ACCENT, "cornerRadius": 999,
            "padding": 4, "sizingH": "fixed", "sizingV": "fixed"},
            [E("Knob", 22, 22, WHITE)])),
        comp_item("Toast", C("Toast", {
            "layout": "horizontal", "gap": 8, "padding": [12, 24, 12, 24],
            "fill": C_HIGH_95, "cornerRadius": 999, "stroke": GLASS_STROKE,
            "strokeWeight": 1, "strokeAlign": "inside", "crossAlign": "center",
            "effects": glow_effects(), "sizingH": "hug", "sizingV": "hug"}, [
            ICON("check_circle", 15, SUCCESS),
            T("API Key baru berhasil diterbitkan", "label_lg", INK)])),
        comp_item("Icon Tile · Accent", C("IconTile/Accent", {
            "layout": "horizontal", "mainAlign": "center", "crossAlign": "center",
            "width": 48, "height": 48, "fill": ACCENT_15, "stroke": ACCENT_30,
            "strokeWeight": 1, "strokeAlign": "inside", "cornerRadius": 18,
            "sizingH": "fixed", "sizingV": "fixed"}, [ICON("add_circle", 22, ACCENT)])),
        comp_item("Icon Button · Destructive", C("IconButton/Destructive", {
            "layout": "horizontal", "mainAlign": "center", "crossAlign": "center",
            "width": 32, "height": 32, "fill": ERROR_C, "cornerRadius": 999,
            "sizingH": "fixed", "sizingV": "fixed"}, [ICON("delete", 15, ERROR)])),
    ])
    nav = V("Group / Navigation", {"gap": 10}, [
        comp_item("Header · Desktop", C("Header/Desktop", {
            "layout": "horizontal", "mainAlign": "spaceBetween", "crossAlign": "center",
            "gap": 16, "padding": [10, 24, 10, 24], "width": 1240, "fill": GLASS_FILL,
            "stroke": GLASS_STROKE, "strokeWeight": 1, "strokeAlign": "inside",
            "cornerRadius": 999, "effects": glow_effects(), "sizingH": "fixed",
            "sizingV": "hug"}, [brand_mark(), nav_pill("portal"), env_pill()])),
        comp_item("Header · Mobile", C("Header/Mobile", {
            "layout": "horizontal", "mainAlign": "spaceBetween", "crossAlign": "center",
            "gap": 8, "padding": [8, 16, 8, 16], "width": 358, "fill": GLASS_FILL,
            "stroke": GLASS_STROKE, "strokeWeight": 1, "strokeAlign": "inside",
            "cornerRadius": 999, "effects": glow_effects(), "sizingH": "fixed",
            "sizingV": "hug"}, [
            brand_mark(32, 16, "title_md"),
            H("Env Pill", {"gap": 6, "padding": [4, 10, 4, 10], "fill": C_LOW_80,
                           "cornerRadius": 999, "stroke": OUTLINE_V_80,
                           "strokeWeight": 1, "strokeAlign": "inside",
                           "crossAlign": "center"},
              [E("dot", 6, 6, SUCCESS), T(f"API {VERSION}", "label_sm", INK_SOFT)],
              sizing_h="hug")])),
        comp_item("Subnav · Admin", C("Subnav/Admin", {
            "layout": "horizontal", "gap": 0, "padding": 4, "fill": C_LOW_80,
            "cornerRadius": 999, "stroke": OUTLINE_V_80, "strokeWeight": 1,
            "strokeAlign": "inside", "sizingH": "hug", "sizingV": "hug"},
            [admin_subnav("pengaturan")])),
        comp_item("Dock · Mobile", C("Dock/Mobile", {
            "layout": "horizontal", "gap": 4, "padding": 6, "width": 358,
            "fill": C_LOW_90, "cornerRadius": 999, "stroke": GLASS_STROKE,
            "strokeWeight": 1, "strokeAlign": "inside", "effects": glow_effects(),
            "sizingH": "fixed", "sizingV": "hug"},
            [H("Dock Item/portal", {"mainAlign": "center", "crossAlign": "center",
                                    "gap": 6, "padding": [10, 0, 10, 0],
                                    "fill": C_HIGHEST, "cornerRadius": 999}, [
                ICON("home", 15, ACCENT, filled=True),
                T("Beranda", "label_lg", INK)]),
             H("Dock Item/admin", {"mainAlign": "center", "crossAlign": "center",
                                   "gap": 6, "padding": [10, 0, 10, 0],
                                   "cornerRadius": 999}, [
                ICON("admin_panel_settings", 15, INK_SOFT),
                T("Admin", "label_lg", INK_SOFT)])])),
    ])
    data = V("Group / Data", {"gap": 10}, [
        comp_item("Dialog · Tambah Key", C("Dialog/KeyForm", {
            "layout": "vertical", "gap": 24, "padding": 32, "width": 520,
            "fill": C_LOWEST_90, "stroke": GLASS_STROKE, "strokeWeight": 1,
            "strokeAlign": "inside", "cornerRadius": 26, "sizingH": "fixed",
            "sizingV": "hug", "effects": glow_effects()},
            admin_key_form(520)["children"])),
        comp_item("Dialog · Tambah Key (unlimited)", C("Dialog/KeyFormUnlimited", {
            "layout": "vertical", "gap": 24, "padding": 32, "width": 520,
            "fill": C_LOWEST_90, "stroke": GLASS_STROKE, "strokeWeight": 1,
            "strokeAlign": "inside", "cornerRadius": 26, "sizingH": "fixed",
            "sizingV": "hug", "effects": glow_effects()},
            admin_key_form(520, unlimited=True)["children"])),
        comp_item("Dialog · Edit Key", C("Dialog/KeyEdit", {
            "layout": "vertical", "gap": 24, "padding": 32, "width": 520,
            "fill": C_LOWEST_90, "stroke": GLASS_STROKE, "strokeWeight": 1,
            "strokeAlign": "inside", "cornerRadius": 26, "sizingH": "fixed",
            "sizingV": "hug", "effects": glow_effects()},
            admin_key_edit(520)["children"])),
        comp_item("Dialog · Edit Key (unlimited)", C("Dialog/KeyEditUnlimited", {
            "layout": "vertical", "gap": 24, "padding": 32, "width": 520,
            "fill": C_LOWEST_90, "stroke": GLASS_STROKE, "strokeWeight": 1,
            "strokeAlign": "inside", "cornerRadius": 26, "sizingH": "fixed",
            "sizingV": "hug", "effects": glow_effects()},
            admin_key_edit(520, unlimited=True)["children"])),
        comp_item("Dialog · Key Terbit", C("Dialog/KeyIssued", {
            "layout": "vertical", "gap": 24, "padding": 32, "width": 520,
            "fill": C_LOWEST_90, "stroke": GLASS_STROKE, "strokeWeight": 1,
            "strokeAlign": "inside", "cornerRadius": 26, "sizingH": "fixed",
            "sizingV": "hug", "effects": glow_effects()},
            admin_key_form(520, issued=True)["children"])),
        comp_item("Login Card", C("Login/Card", {
            "layout": "vertical", "gap": 24, "padding": 32, "width": 420,
            "fill": GLASS_FILL, "stroke": GLASS_STROKE, "strokeWeight": 1,
            "strokeAlign": "inside", "cornerRadius": 26, "effects": glow_effects(),
            "sizingH": "fixed", "sizingV": "hug"}, [
            V("Login Head", {"gap": 8, "crossAlign": "center"}, [
                brand_mark(36, 18, "title_lg"),
                T("Masuk ke Admin Panel", "headline_md"),
            ]),
            V("Field / Password", {"gap": 4}, [
                T("Kata Sandi Admin", "label_lg", INK),
                input_box("••••••••••••", icon="shield_lock"),
            ]),
            H("Button / Primary Block", {
                "mainAlign": "center", "crossAlign": "center", "gap": 8,
                "padding": [12, 0, 12, 0], "fill": PRIMARY, "cornerRadius": 999,
                "effects": accent_glow(), "sizingH": "fill", "sizingV": "hug"}, [
                ICON("shield_lock", 15, WHITE), T("Masuk", "label_lg", WHITE)]),
        ])),
        comp_item("Modal · Hapus (satu-satunya konfirmasi)",
                  C("Modal/Delete", {
                      "layout": "vertical", "gap": 24, "padding": 32, "width": 440,
                      "fill": C_LOWEST_90, "stroke": GLASS_STROKE, "strokeWeight": 1,
                      "strokeAlign": "inside", "cornerRadius": 26,
                      "sizingH": "fixed", "sizingV": "hug",
                      "effects": glow_effects()}, delete_modal(440)["children"])),
        comp_item("Table · Row", C("Table/Row", {
            "layout": "horizontal", "crossAlign": "center", "width": 800,
            "padding": [16, 24, 16, 24], "sizingH": "fixed", "sizingV": "hug"}, [
            F("Cell / Nama", {"layout": "horizontal", "crossAlign": "center",
                              "width": 260, "sizingH": "fixed", "sizingV": "hug"},
              [T("AudioBridge Pro", "title_md")]),
            F("Cell / Key", {"layout": "horizontal", "crossAlign": "center",
                             "width": 220, "sizingH": "fixed", "sizingV": "hug"},
              [T("bd_live_am94f82c10e7", "mono_md", INK_SOFT)]),
            F("Cell / Status", {"layout": "horizontal", "crossAlign": "center",
                                "width": 150, "sizingH": "fixed", "sizingV": "hug"},
              [badge("Aktif", "success")]),
            H("Cell / Aksi", {"mainAlign": "max", "gap": 4}, [
                icon_button("content_copy", 32, "#00000000", INK_SOFT),
                icon_button("edit", 32, "#00000000", INK_SOFT),
                icon_button("delete", 32, ERROR_C, ERROR)]),
        ])),
        comp_item("Chart · Bar Column", C("Chart/Bar", {
            "layout": "vertical", "gap": 4, "crossAlign": "center", "width": 81,
            "height": 120, "sizingH": "fixed", "sizingV": "fixed",
            "mainAlign": "max"}, [
            T("5.6k", "mono_sm", INK_SOFT),
            R("Bar", 40, 80, ACCENT, [18, 18, 0, 0]),
            T("Jum", "label_sm", INK_SOFT),
        ])),
    ])

    return F("Component Library", {
        "layout": "vertical", "gap": 48, "padding": 64, "width": 1400,
        "sizingH": "fixed", "sizingV": "hug", "fill": BG,
    }, [
        V("Intro", {"gap": 8, "width": 760}, [
            T("BD Addon — Component Library", "display_lg"),
            T("Liquid Glass dark. Kuota: per IP (track/hari) + budget server (GB/hari), "
              "reset 00:00 WIB. Key hanya tiket akses, bukan pemegang kuota.",
              "body_lg", INK_SOFT, width=760),
        ]),
        tokens,
        nav,
        H("Columns", {"gap": 48, "crossAlign": "min", "sizingH": "hug"}, [
            component_column("Col / Atoms", 380, [badges, buttons]),
            component_column("Col / Inputs & Cards", 380, [inputs, cards]),
            component_column("Col / Feedback", 420, [feedback]),
        ], sizing_h="hug"),
        data,
    ])


# ── portal: konfirmasi cabut key ───────────────────────────────────────────
def portal_delete_modal(width=440):
    return glass("Dialog / Cabut API Key", width, pad=32, gap=24,
                 props={"fill": C_LOWEST_90}, children=[
        H("Modal Head", {"gap": 16, "crossAlign": "min"}, [
            icon_tile("warning", 44, ERROR_C, ON_ERROR, None, 18),
            V("Head Text", {"gap": 4, "width": width - 130}, [
                T("Cabut API Key ini?", "title_lg"),
                T("Addon yang memakai key ini langsung berhenti. Tindakan tidak bisa "
                  "dibatalkan.", "body_md", INK_SOFT, width=width - 130),
            ]),
        ]),
        V("Modal Detail", {"gap": 6, "padding": 16, "cornerRadius": 18,
                           "fill": C_LOWEST_90, "stroke": ERROR_40,
                           "strokeWeight": 1, "strokeAlign": "inside"}, [
            T("AudioBridge Pro", "title_md"),
            T("bd_live_am94…b3d5a91284", "mono_sm", ERROR),
        ]),
        H("Modal Footer", {"mainAlign": "max", "gap": 8}, [
            button_secondary("Batal", pad=(10, 24)),
            button_destructive("Ya, Cabut Key", pad=(10, 24)),
        ]),
    ])


def portal_delete_dialog(width, unlimited=False, mobile=False):
    return portal_delete_modal(width)


# ── halaman States: semua cabang yang tidak tampil di layar utama ──────────
def state_item(label, node, width=None):
    kids = [T(label, "label_sm", OUTLINE), node]
    p = {"gap": 10}
    if width:
        p["width"] = width
        p["sizingH"] = "fixed"
    return V("State / " + label, p, kids)


def result_panel(kind, width=380):
    """Portal check-result panel in its three terminal states."""
    if kind == "valid":
        inner = width - 32
        return V("Check Result", {"gap": 10, "padding": 16, "cornerRadius": 18,
                                  "fill": C_LOWEST_75, "stroke": OUTLINE_V_80,
                                  "strokeWeight": 1, "strokeAlign": "inside"}, [
            H("Result Head", {"mainAlign": "spaceBetween", "gap": 8}, [
                V("Result Title", {"gap": 2, "sizingH": "fill"}, [
                    T("AudioBridge Pro", "title_md"),
                    T("Berlaku sampai 4 Jan 2027", "label_sm", INK_SOFT, fill_w=True),
                ]),
                badge("Aktif", "success"),
            ]),
            meter("Track hari ini (IP Anda)", f"14 / {PER_IP}", 0.12, SUCCESS,
                  inner - 2, h=6),
            meter("Budget server hari ini", f"8,4 / {BUDGET_GB} GB", 0.42, TERT,
                  inner - 2, h=6),
        ])
    if kind == "invalid":
        return V("Check Result", {"gap": 10, "padding": 16, "cornerRadius": 18,
                                  "fill": C_LOWEST_75, "stroke": ERROR_40,
                                  "strokeWeight": 1, "strokeAlign": "inside"}, [
            H("Result Head", {"gap": 10, "crossAlign": "center"}, [
                icon_tile("error", 36, ERROR_C, ON_ERROR, None, 18),
                V("Result Title", {"gap": 2, "sizingH": "fill"}, [
                    T("Key tidak ditemukan", "title_md", ON_ERROR),
                    T("Periksa kembali penulisannya, atau key sudah dicabut.",
                      "label_sm", INK_SOFT, fill_w=True),
                ]),
            ]),
            T("Tidak ada kuota yang dipakai. Kalau ini key Anda, minta key baru "
              "di portal.", "label_sm", INK_SOFT, fill_w=True),
        ])
    if kind == "expired":
        return V("Check Result", {"gap": 10, "padding": 16, "cornerRadius": 18,
                                  "fill": C_LOWEST_75, "stroke": "#F59E0B66",
                                  "strokeWeight": 1, "strokeAlign": "inside"}, [
            H("Result Head", {"mainAlign": "spaceBetween", "gap": 8}, [
                V("Result Title", {"gap": 2, "sizingH": "fill"}, [
                    T("AudioBridge Pro", "title_md"),
                    T("Kedaluwarsa 6 Des 2026", "label_sm", INK_SOFT, fill_w=True),
                ]),
                badge("Kedaluwarsa", "warning"),
            ]),
            T("Key berlaku 30 hari sejak terbit dan tidak bisa diperpanjang. "
              "Terbitkan key baru dari portal.", "label_sm", INK_SOFT, fill_w=True),
        ])
    # quota spent
    return V("Check Result", {"gap": 10, "padding": 16, "cornerRadius": 18,
                              "fill": C_LOWEST_75, "stroke": ERROR_40,
                              "strokeWeight": 1, "strokeAlign": "inside"}, [
        H("Result Head", {"mainAlign": "spaceBetween", "gap": 8}, [
            V("Result Title", {"gap": 2, "sizingH": "fill"}, [
                T("AudioBridge Pro", "title_md"),
                T("Budget server hari ini habis", "label_sm", ON_ERROR, fill_w=True),
            ]),
            badge("Ditahan", "error"),
        ]),
        alert("daily-budget · request baru ditolak sampai 00:00 WIB "
              "(Retry-After 6 jam 12 menit).", kind="error"),
        meter("Budget server hari ini", f"{BUDGET_GB} / {BUDGET_GB} GB", 1.0, ERROR,
              380 - 34, h=6),
    ])


def states_page():
    col_a = V("States Column A", {"gap": 28, "width": 420, "sizingH": "fixed"}, [
        V("Group / Portal — hasil cek", {"gap": 16}, [
            state_item("Valid", result_panel("valid", 400)),
            state_item("Tidak valid", result_panel("invalid", 400)),
            state_item("Kedaluwarsa", result_panel("expired", 400)),
            state_item("Kuota/budget habis (403)", result_panel("spent", 400)),
        ]),
        V("Group / Portal — buat key", {"gap": 16}, [
            state_item("Batas pembuatan tercapai", alert(
                "Batas 5 key per jam tercapai. Coba lagi dalam 42 menit.",
                kind="warning", width=400)),
            state_item("Gagal menyimpan (server)", alert(
                "Server tidak menjawab. Key tidak diterbitkan — coba lagi.",
                kind="error", width=400)),
        ]),
    ])
    col_b = V("States Column B", {"gap": 28, "width": 420, "sizingH": "fixed"}, [
        V("Group / Admin — daftar key", {"gap": 16}, [
            state_item("Tabel kosong", F("Empty / Table", {
                "layout": "vertical", "gap": 10, "padding": 40, "sizingH": "fill",
                "crossAlign": "center", "cornerRadius": 18,
                "fill": C_LOWEST_60, "stroke": OUTLINE_V_60, "strokeWeight": 1,
                "strokeAlign": "inside"}, [
                icon_tile("inbox", 48, C_HIGH, INK_SOFT, OUTLINE_V, 22),
                T("Belum ada API key", "title_lg"),
                T("Terbitkan key pertama untuk mulai memakai addon.",
                  "body_md", INK_SOFT, align="center", width=300),
                button_primary("Tambah API Key", icon="add", pad=(10, 20)),
            ])),
            state_item("Filter tanpa hasil", F("Empty / Filter", {
                "layout": "vertical", "gap": 6, "padding": 28, "sizingH": "fill",
                "crossAlign": "center", "cornerRadius": 18,
                "fill": C_LOWEST_60, "stroke": OUTLINE_V_60, "strokeWeight": 1,
                "strokeAlign": "inside"}, [
                ICON("search", 22, OUTLINE),
                T("Tidak ada key yang cocok", "title_md"),
                T("Coba kata kunci lain atau ubah filter status.",
                  "label_sm", INK_SOFT, align="center", width=280),
            ])),
        ]),
        V("Group / Admin — ringkasan", {"gap": 16}, [
            state_item("Belum ada traffic hari ini", F("Empty / Traffic", {
                "layout": "vertical", "gap": 6, "padding": 24, "sizingH": "fill",
                "crossAlign": "center", "cornerRadius": 18,
                "fill": C_LOWEST_60, "stroke": OUTLINE_V_60, "strokeWeight": 1,
                "strokeAlign": "inside"}, [
                ICON("bar_chart", 22, OUTLINE),
                T("Belum ada track hari ini", "title_md"),
                T("Grafik dan daftar IP muncul setelah addon dipakai.",
                  "label_sm", INK_SOFT, align="center", width=300),
            ])),
        ]),
        V("Group / Pengaturan", {"gap": 16}, [
            state_item("Tersimpan", alert(
                "Pengaturan disimpan. Berlaku untuk request berikutnya.",
                kind="success", width=400)),
            state_item("Nilai tidak valid", alert(
                "Durasi maksimal tidak boleh lebih dari 30 hari. Nilai lama dipakai.",
                kind="error", width=400)),
            state_item("Belum tersimpan", alert(
                "Ada perubahan yang belum disimpan.", kind="info", width=400)),
        ]),
    ])
    col_c = V("States Column C", {"gap": 28, "width": 420, "sizingH": "fixed"}, [
        V("Group / Toast", {"gap": 16}, [
            state_item("Sukses (desktop: kanan bawah)", H("Toast", {
                "gap": 8, "padding": [12, 24, 12, 24], "fill": C_HIGH_95,
                "cornerRadius": 999, "stroke": GLASS_STROKE, "strokeWeight": 1,
                "strokeAlign": "inside", "crossAlign": "center",
                "effects": glow_effects(), "sizingH": "hug"}, [
                ICON("check_circle", 15, SUCCESS),
                T("API key baru diterbitkan", "label_lg", INK)], sizing_h="hug")),
            state_item("Disalin", H("Toast", {
                "gap": 8, "padding": [12, 24, 12, 24], "fill": C_HIGH_95,
                "cornerRadius": 999, "stroke": GLASS_STROKE, "strokeWeight": 1,
                "strokeAlign": "inside", "crossAlign": "center",
                "effects": glow_effects(), "sizingH": "hug"}, [
                ICON("content_copy", 15, TERT),
                T("API key disalin", "label_lg", INK)], sizing_h="hug")),
            state_item("Gagal (error)", H("Toast", {
                "gap": 8, "padding": [12, 24, 12, 24], "fill": C_HIGH_95,
                "cornerRadius": 999, "stroke": ERROR_40, "strokeWeight": 1,
                "strokeAlign": "inside", "crossAlign": "center",
                "effects": glow_effects(), "sizingH": "hug"}, [
                ICON("error", 15, ERROR),
                T("Key tidak bisa dicabut", "label_lg", INK)], sizing_h="hug")),
            state_item("Mobile: penuh di atas (bukan kanan bawah)", H("Toast", {
                "gap": 8, "padding": [10, 16, 10, 16], "fill": C_HIGH_95,
                "cornerRadius": 999, "stroke": GLASS_STROKE, "strokeWeight": 1,
                "strokeAlign": "inside", "crossAlign": "center", "width": 390,
                "effects": glow_effects(), "sizingH": "fixed"}, [
                ICON("check_circle", 15, SUCCESS),
                T("API key disalin", "label_lg", INK)], sizing_h="fixed")),
        ]),
        V("Group / Sesi", {"gap": 16}, [
            state_item("Sesi admin habis", alert(
                "Sesi berakhir. Masuk lagi untuk melanjutkan.", kind="warning",
                width=400)),
            state_item("Akses ditolak (bukan admin)", alert(
                "Halaman ini hanya untuk operator.", kind="error", width=400)),
        ]),
    ])

    return F("States Gallery", {
        "layout": "vertical", "gap": 40, "padding": 64, "width": 1420,
        "sizingH": "fixed", "sizingV": "hug", "fill": BG,
    }, [
        V("Intro", {"gap": 8, "width": 760}, [
            T("BD Addon — States", "display_lg"),
            T("Cabang yang tidak muncul di layar utama: hasil gagal, kosong, kuota "
              "habis, dan feedback. Copy di sini yang dipakai SSR — jangan dikarang "
              "ulang saat implementasi.", "body_lg", INK_SOFT, width=760),
        ]),
        H("State Columns", {"gap": 32, "crossAlign": "min", "sizingH": "hug"},
          [col_a, col_b, col_c], sizing_h="hug"),
    ])


# ── runner ─────────────────────────────────────────────────────────────────
def run(steps, out=FIG, in_file=None):
    script = os.path.join(HERE, "_script.json")
    open(script, "w").write(json.dumps(steps))
    cmd = CLI + ["run", script]
    if in_file:
        cmd += ["--in", in_file, "--out", out, "--in-place"]
    else:
        cmd += ["--out", out]
    r = subprocess.run(cmd, capture_output=True, text=True)
    if r.returncode != 0:
        print(r.stdout[-3000:]); print(r.stderr[-2000:]); raise SystemExit("figcraft run failed")
    return r.stdout


def read_tree(path=FIG):
    doc = json.loads(zipfile.ZipFile(path).read("document.json"))
    nodes = doc["nodes"]

    def walk(nid, ox, oy, out):
        n = nodes[str(nid)]
        t = n.get("transform") or [1, 0, 0, 1, 0, 0]
        ax, ay = ox + t[4], oy + t[5]
        n["_abs"] = (ax, ay)
        out[str(nid)] = n
        for c in n.get("children", []):
            walk(c, ax, ay, out)
        return out

    tree = {}
    for pid in doc["pages"]:
        walk(pid, 0, 0, tree)
    return doc, tree


def main():
    screens = [
        (screen_portal_desktop(), 0),
        (screen_admin_desktop(), 1600),
        (screen_keys_desktop(), 3200),
        (screen_settings_desktop(), 4800),
        (screen_portal_mobile(), 6500),
        (screen_admin_mobile(), 6990),
        (screen_keys_mobile(), 7480),
        (screen_settings_mobile(), 7970),
        (screen_login_desktop(), 8460),
        (screen_login_desktop(error=True), 10000),
        (screen_login_mobile(), 11540),
        (screen_login_mobile(error=True), 12020),
        (dialog_screen(screen_keys_desktop, "03b · Desktop — Tambah API Key",
                       1440, 520), 12600),
        (dialog_screen(screen_keys_mobile, "07b · Mobile — Tambah API Key",
                       390, 358, mobile=True), 14200),
        (dialog_screen(screen_keys_desktop, "03c · Desktop — Edit API Key",
                       1440, 560, modal_fn=admin_key_edit), 15700),
        (dialog_screen(screen_keys_mobile, "07c · Mobile — Edit API Key",
                       390, 358, mobile=True, modal_fn=admin_key_edit), 17300),
        (dialog_screen(screen_keys_desktop, "03d · Desktop — Hapus API Key",
                       1440, 440, modal_fn=delete_dialog), 18800),
        (dialog_screen(screen_keys_desktop, "03e · Desktop — Key Terbit",
                       1440, 520, modal_fn=issued_dialog), 20300),
        (dialog_screen(screen_keys_mobile, "07d · Mobile — Hapus API Key",
                       390, 358, mobile_fn := None, modal_fn=delete_dialog) if False else
         dialog_screen(screen_keys_mobile, "07d · Mobile — Hapus API Key",
                       390, 358, mobile=True, modal_fn=delete_dialog), 21750),
        (dialog_screen(screen_keys_mobile, "07e · Mobile — Key Terbit",
                       390, 358, mobile=True, modal_fn=issued_dialog), 22250),
        (dialog_screen(screen_portal_desktop, "01b · Desktop — Cabut API Key",
                       1440, 440, modal_fn=portal_delete_dialog), 22700),
        (dialog_screen(screen_portal_mobile, "05b · Mobile — Cabut API Key",
                       390, 358, mobile=True, modal_fn=portal_delete_dialog), 24150),
    ]
    steps = [{"command": "page.add", "params": {"name": "01 Screens"}, "as": "screens"}]
    for frame, x in screens:
        params = dict(frame)
        params["x"] = x
        params["y"] = 0
        steps.append({"command": "node.create", "params": params})
    steps.append({"command": "page.setBackground", "params": {"color": "#0A0A0F"}})
    steps.append({"command": "page.delete", "params": {"id": 1}})
    steps.append({"command": "page.add", "params": {"name": "02 Components"}, "as": "comps"})
    steps.append({"command": "node.create", "params": dict(components_page(), x=0, y=0)})
    steps.append({"command": "page.setBackground", "params": {"color": "#0A0A0F"}})
    steps.append({"command": "page.add", "params": {"name": "03 States"}, "as": "states"})
    steps.append({"command": "node.create", "params": dict(states_page(), x=0, y=0)})
    run(steps)
    print("pass 1 ok")

    doc, tree = read_tree()
    fixes = []
    for nid, n in tree.items():
        nm = n.get("name") or ""
        if nm.split(" ")[0] in ("05", "06", "07", "08"):
            active = "portal" if "Portal" in nm else "admin"
            h = n.get("height", 0)
            fixes.append({"command": "node.create", "params": {
                "type": "frame", "parent": int(nid), "name": "Dock / Floating",
                "x": 16, "y": h - 72, "width": MOB_IN, "height": 56,
                "props": {"absolute": True,
                          "constraints": {"horizontal": "left", "vertical": "bottom"},
                          "layout": "horizontal", "gap": 4, "padding": 6,
                          "fill": C_LOW_90, "cornerRadius": 999,
                          "stroke": GLASS_STROKE, "strokeWeight": 1,
                          "strokeAlign": "inside", "effects": glow_effects(),
                          "sizingH": "fixed", "sizingV": "fixed"},
                "children": [c for c in dock_mobile(active)["children"]]}})
    if fixes:
        run(fixes, in_file=FIG)
    print("pass 2 ok")

    os.makedirs(os.path.join(HERE, "preview"), exist_ok=True)
    for page_name, out in [("01 Screens", "preview/screens.png"),
                           ("02 Components", "preview/components.png"),
                           ("03 States", "preview/states.png")]:
        r = subprocess.run(CLI + ["render", FIG, "--page", page_name,
                                  "-o", os.path.join(HERE, out), "--scale", "1"],
                           capture_output=True, text=True)
        print("render", page_name, r.returncode, r.stdout.strip()[-40:],
              r.stderr.strip()[-120:])
    r = subprocess.run(CLI + ["export", FIG, "-o", os.path.join(HERE, "preview"),
                              "--format", "png", "--scale", "2"],
                       capture_output=True, text=True)
    print("export", r.returncode, r.stdout.strip()[-260:], r.stderr.strip()[-200:])


if __name__ == "__main__":
    main()