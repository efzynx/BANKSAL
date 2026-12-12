"""BANKSAL v2 — Auth, Admin Console & Design System Component Library for FigCraft."""
from v2_lib import (
    DARK, LIGHT, DESK_W, DESK_H, RAIL_W, MOB_W, MOB_H, MOB_IN,
    F, H, V, R, E, T, ICON, divider, surface_card, badge,
    btn_primary, btn_secondary, btn_destructive, icon_btn, tactile_round,
    input_box, meter_bar, switch_pill, brand_mark, admin_rail, keycap_dock,
    album_card, track_row_numbered, click_wheel, spatial_rail, extrude_fx, recess_fx,
)


def _admin_shell(t, name, active_rail, content_node):
    body_w = DESK_W - RAIL_W
    return F(name, {
        "width": DESK_W, "height": DESK_H, "sizingH": "fixed", "sizingV": "fixed",
        "fill": t["canvas"], "clip": True,
    }, [
        {**admin_rail(t, active=active_rail, height=DESK_H), "x": 0, "y": 0},
        {**content_node, "x": RAIL_W, "y": 0},
    ])


# ── A01 · Desktop Login ──────────────────────────────────────────────────────
def screen_login_desktop(t=DARK):
    card = surface_card(t, "Login Card", pad=30, gap=18, width=400, children=[
        brand_mark(t, size=36, sub=None),
        divider(t),
        T("Masuk", "display_md", t["ink"]),
        V("User", {"gap": 6}, [T("Username", "label_sm", t["ink"]), input_box(t, "owner", icon="verified_user", muted=False)]),
        V("Pass", {"gap": 6}, [T("Kata sandi", "label_sm", t["ink"]), input_box(t, "••••••••••••", icon="lock", mono=True, muted=False, right_icon="visibility")]),
        btn_primary(t, "Masuk", width=340),
    ])
    return F("A01 · Desktop — Login BANKSAL v2", {
        "width": DESK_W, "height": DESK_H, "sizingH": "fixed", "sizingV": "fixed",
        "fill": t["canvas"], "clip": True, "layout": "vertical",
        "mainAlign": "center", "crossAlign": "center",
    }, [card])


# ── A02 · Desktop Admin Ringkasan ────────────────────────────────────────────
def screen_admin_overview_desktop(t=DARK):
    body_w = DESK_W - RAIL_W
    kpis = H("KPI Row", {"gap": 24}, [
        surface_card(t, "KPI/Tracks", pad=22, gap=10, children=[
            H("T", {"mainAlign": "spaceBetween"}, [T("Total Koleksi Track", "label_lg", t["soft"]), ICON("library_music", 18, t["accent"])]),
            T("1,482", "display_lg", t["ink"]),
            T("1,196 Global · 286 Vault Pribadi", "mono_xs", t["vault"]),
        ]),
        surface_card(t, "KPI/Today", pad=22, gap=10, children=[
            H("T", {"mainAlign": "spaceBetween"}, [T("Stream Hari Ini", "label_lg", t["soft"]), ICON("monitoring", 18, t["info"])]),
            T("94 Track", "display_lg", t["ink"]),
            meter_bar(t, "Batas adil per IP", "34 / 120", 0.28, color=t["info"], width=366, height=7),
        ]),
        surface_card(t, "KPI/Budget", pad=22, gap=10, children=[
            H("T", {"mainAlign": "spaceBetween"}, [T("Budget Harian Server", "label_lg", t["soft"]), ICON("speed", 18, t["success"])]),
            T("3.4 / 20 GB", "display_lg", t["ink"]),
            meter_bar(t, "Direct R2 Presigned", "17% terpakai · Reset 00:00 WIB", 0.17, color=t["success"], width=366, height=7),
        ]),
    ])

    bars = H("Bars", {"gap": 18, "crossAlign": "max", "height": 180, "sizingV": "fixed", "padding": [12, 0, 0, 0]}, [
        V(f"B/{d}", {"gap": 8, "crossAlign": "center"}, [
            R("Fill", 42, h, t["accent"] if d == "Kam" else t["high"], 10),
            T(d, "mono_xs", t["soft"]),
        ], sizing_h="hug")
        for d, h in [("Jum", 64), ("Sab", 92), ("Min", 118), ("Sen", 84), ("Sel", 104), ("Rab", 136), ("Kam", 148)]
    ])

    chart_card = surface_card(t, "Traffic 7 Hari", pad=24, gap=14, width=760, children=[
        T("Pemutaran 7 hari", "headline_md", t["ink"]),
        bars,
    ])

    ip_card = surface_card(t, "IP Aktif", pad=24, gap=14, children=[
        T("Klien aktif", "headline_md", t["ink"]),
        meter_bar(t, "103.18.44.12 · Web", "34 track", 0.28, color=t["accent"], width=450),
        meter_bar(t, "36.79.112.8 · Symfonium", "29 track", 0.24, color=t["vault"], width=450),
        meter_bar(t, "114.10.92.201 · Native", "21 track", 0.18, color=t["info"], width=450),
    ])

    content = V("Admin Overview", {"width": body_w, "height": DESK_H, "gap": 24, "padding": [32, 42, 32, 42]}, [
        H("Head", {"mainAlign": "spaceBetween", "crossAlign": "center"}, [
            T("Ringkasan", "display_lg", t["ink"]),
            btn_primary(t, "Penyimpanan", icon="folder"),
        ]),
        kpis,
        H("Charts", {"gap": 24, "crossAlign": "min"}, [chart_card, ip_card]),
    ])
    return _admin_shell(t, "A02 · Desktop — Admin Ringkasan", "ringkasan", content)


# ── A03 · Desktop Admin Storage & Indeks Realtime (Tombol Aksi Ikon) ─────────
def screen_admin_storage_desktop(t=DARK):
    body_w = DESK_W - RAIL_W
    job_banner = surface_card(t, "Realtime Index Progress", pad=20, gap=12, children=[
        H("Top", {"mainAlign": "spaceBetween", "crossAlign": "center"}, [
            T("Mengindeks 142 / 220 file R2 · 64%", "title_md", t["ink"]),
            btn_destructive(t, "Batalkan", icon="close", pad=(7, 14)),
        ]),
        meter_bar(t, "Berkas aktif", "Getting Older.flac", 0.64, color=t["accent"], width=1242, height=10),
    ])

    def storage_row(name, artist_album, size_txt, indexed=True):
        return H(f"Row/{name}", {
            "gap": 14, "padding": [12, 16, 12, 16], "cornerRadius": 14,
            "fill": t["low"], "stroke": t["border_soft"], "strokeWeight": 1, "crossAlign": "center",
        }, [
            R("Check", 18, 18, t["lowest"], 5, {"stroke": t["border_solid"], "strokeWeight": 1.2}),
            ICON("music_note", 16, t["accent"] if indexed else t["soft"]),
            V("File", {"gap": 2}, [
                T(name, "label_lg", t["ink"], maxlines=1, fill_w=True),
                T(artist_album, "mono_xs", t["soft"], maxlines=1, fill_w=True),
            ]),
            T("Terindeks" if indexed else "Perlu sync", "mono_xs", t["success"] if indexed else t["warning"], width=86, align="right"),
            T(size_txt, "mono_sm", t["soft"], width=86, align="right"),
            H("Icon Actions", {"gap": 8}, [
                icon_btn(t, "refresh", size=34),
                icon_btn(t, "delete", size=34),
            ], sizing_h="hug"),
        ])

    table_card = surface_card(t, "Storage Table Card", pad=22, gap=14, children=[
        H("Toolbar", {"mainAlign": "spaceBetween", "crossAlign": "center"}, [
            H("L", {"gap": 10}, [
                input_box(t, "Cari path / artis / album...", icon="search", width=300, height=40),
                btn_secondary(t, "Unggah", icon="upload", pad=(8, 14)),
                btn_secondary(t, "Auto-sync", icon="sync_alt", pad=(8, 14)),
            ], sizing_h="hug"),
            btn_primary(t, "Indeks (24)", icon="play", pad=(9, 16)),
        ]),
        storage_row("Music/Arctic Monkeys/AM/I Wanna Be Yours.flac", "Arctic Monkeys · AM", "48.2 MB", True),
        storage_row("Music/Billie Eilish/Happier Than Ever/Getting Older.flac", "Billie Eilish · Happier Than Ever", "52.9 MB", True),
        storage_row("uploads/Daft Punk - Giorgio by Moroder.flac", "Belum masuk folder Artis/Album", "96.4 MB", False),
    ])

    content = V("Storage Content", {"width": body_w, "height": DESK_H, "gap": 24, "padding": [32, 42, 32, 42]}, [
        T("Penyimpanan", "display_lg", t["ink"]),
        job_banner,
        table_card,
    ])
    return _admin_shell(t, "A03 · Desktop — Admin Storage & Indeks", "storage", content)


# ── A04 · Desktop Admin Pengguna & Pengaturan Terpisah Lega ──────────────────
def screen_admin_users_settings_desktop(t=DARK):
    body_w = DESK_W - RAIL_W
    def user_row(uname, tier, color, used, ratio, byo_on):
        return H(f"User/{uname}", {
            "gap": 14, "padding": [14, 18, 14, 18], "cornerRadius": 14,
            "fill": t["low"], "stroke": t["border_soft"], "strokeWeight": 1, "crossAlign": "center",
        }, [
            T(uname, "title_md", t["ink"], width=150),
            T(tier, "mono_xs", color, width=120),
            meter_bar(t, "Kuota Vault", used, ratio, color=t["vault"], width=710, height=7),
            H("BYO Toggle", {"gap": 10, "crossAlign": "center"}, [
                T("BYO R2", "label_sm", t["soft"]),
                switch_pill(t, on=byo_on, color=t["vault"]),
            ], sizing_h="hug"),
            icon_btn(t, "edit", size=34),
        ])

    users_card = surface_card(t, "Manajemen Kuota & Tier", pad=24, gap=14, children=[
        H("Head", {"mainAlign": "spaceBetween", "crossAlign": "center"}, [
            T("Akun & kuota Vault", "headline_md", t["ink"]),
            btn_primary(t, "Tambah akun", icon="add", pad=(8, 16)),
        ]),
        user_row("owner", "VVIP · 100 GB", t["accent"], "14.2 / 100 GB", 0.14, True),
        user_row("alice", "PRO · 5 GB", t["vault"], "1.42 / 5.00 GB", 0.28, True),
        user_row("budi", "FREE · 1 GB", t["soft"], "0.42 / 1.00 GB", 0.42, False),
    ])

    settings_row = H("Settings Grid (Spaced 24px)", {"gap": 24, "crossAlign": "min"}, [
        surface_card(t, "Masa Berlaku & Kuota Global", pad=22, gap=12, width=630, children=[
            T("Kuota harian & masa berlaku key", "headline_md", t["ink"]),
            H("Inputs", {"gap": 16}, [
                V("D", {"gap": 6}, [T("Durasi key", "label_sm", t["soft"]), input_box(t, "30 hari", mono=True, width=184, muted=False)]),
                V("IP", {"gap": 6}, [T("Track / IP / hari", "label_sm", t["soft"]), input_box(t, "120 track", mono=True, width=184, muted=False)]),
                V("BG", {"gap": 6}, [T("Budget / hari", "label_sm", t["soft"]), input_box(t, "20 GB", mono=True, width=184, muted=False)]),
            ]),
        ]),
        surface_card(t, "Setelan Vault Default", pad=22, gap=12, children=[
            T("Default akun baru", "headline_md", t["ink"]),
            H("Inputs", {"gap": 16}, [
                V("Q", {"gap": 6}, [T("Kuota Free", "label_sm", t["soft"]), input_box(t, "1 GB", mono=True, width=284, muted=False)]),
                V("S", {"gap": 6}, [T("Stream / IP", "label_sm", t["soft"]), input_box(t, "3 koneksi", mono=True, width=284, muted=False)]),
            ]),
        ]),
    ])

    content = V("Users & Settings", {"width": body_w, "height": DESK_H, "gap": 24, "padding": [32, 42, 32, 42]}, [
        H("Head", {"mainAlign": "spaceBetween", "crossAlign": "center"}, [
            T("Pengguna & Setelan", "display_lg", t["ink"]),
            btn_primary(t, "Simpan", icon="check"),
        ]),
        users_card,
        settings_row,
    ])
    return _admin_shell(t, "A04 · Desktop — Admin Pengguna & Pengaturan", "users", content)


# ── A05 · Mobile Admin Storage & Users ───────────────────────────────────────
def screen_admin_mobile(t=DARK):
    def mob_file_card(fname, meta, ok=True):
        return surface_card(t, f"FileCard/{fname}", pad=14, gap=10, radius=18, width=MOB_IN, children=[
            H("Top", {"mainAlign": "spaceBetween", "crossAlign": "center"}, [
                T("Terindeks" if ok else "Perlu sync", "mono_xs", t["success"] if ok else t["warning"]),
                H("Acts", {"gap": 6}, [icon_btn(t, "refresh", size=34), icon_btn(t, "delete", size=34)], sizing_h="hug"),
            ]),
            T(fname, "title_md", t["ink"], fill_w=True),
            T(meta, "mono_xs", t["soft"], fill_w=True),
        ])

    body = V("Mob Admin", {"width": MOB_W, "height": MOB_H, "gap": 16, "padding": [18, 16, 100, 16]}, [
        H("Mob Header", {"mainAlign": "spaceBetween", "crossAlign": "center"}, [
            brand_mark(t, size=32, sub=None),
            icon_btn(t, "library_music", size=36),
        ]),
        surface_card(t, "Job Card", pad=16, gap=10, radius=18, width=MOB_IN, children=[
            H("T", {"mainAlign": "spaceBetween", "crossAlign": "center"}, [
                T("Indeks · 64%", "mono_sm", t["accent"]),
                btn_destructive(t, "Batalkan", pad=(5, 10)),
            ]),
            meter_bar(t, "142 / 220 file R2", "64%", 0.64, color=t["accent"], width=MOB_IN - 32, height=8),
        ]),
        mob_file_card("I Wanna Be Yours.flac", "Arctic Monkeys · AM · 48.2 MB", True),
        mob_file_card("Giorgio by Moroder.flac", "Unorganized · 96.4 MB", False),
    ])
    return F("A05 · Mobile — Admin Storage & Indeks", {
        "width": MOB_W, "height": MOB_H, "sizingH": "fixed", "sizingV": "fixed",
        "fill": t["canvas"], "clip": True,
    }, [
        {**body, "x": 0, "y": 0},
        {**keycap_dock(t, active="storage", nav_mode="admin", width=MOB_IN), "x": 16, "y": MOB_H - 78},
    ])


# ── Page 04 · Design System Components & Tokens Gallery ──────────────────────
def build_components_page():
    def swatch(t, lbl, key):
        return V(f"Swatch/{lbl}", {"gap": 4, "width": 124}, [
            R("Box", 124, 48, t[key], 12, {"stroke": t["border_solid"], "strokeWeight": 1}),
            T(lbl, "label_sm", DARK["ink"]),
            T(t[key], "mono_xs", DARK["soft"]),
        ])

    dark_swatches = H("Dark Palette", {"gap": 14}, [
        swatch(DARK, "Canvas", "canvas"),
        swatch(DARK, "Surface", "surface"),
        swatch(DARK, "Base", "base"),
        swatch(DARK, "Accent Brass", "accent"),
        swatch(DARK, "Vault Mint", "vault"),
        swatch(DARK, "Ink", "ink"),
    ], sizing_h="hug")

    light_swatches = H("Light Sage Palette", {"gap": 14}, [
        swatch(LIGHT, "Canvas Sage", "canvas"),
        swatch(LIGHT, "Surface", "surface"),
        swatch(LIGHT, "Base Silver", "base"),
        swatch(LIGHT, "Accent Brass", "accent"),
        swatch(LIGHT, "Vault Teal", "vault"),
        swatch(LIGHT, "Ink Charcoal", "ink"),
    ], sizing_h="hug")

    type_col = V("Type Scale", {"gap": 10, "width": 620, "padding": 24, "fill": DARK["surface"], "cornerRadius": 22, "stroke": DARK["border"], "strokeWeight": 1}, [
        T("Typography (Alata · Instrument Sans · Spline Sans Mono)", "mono_xs", DARK["accent"]),
        T("ARCTIC MONKEYS · 46", "display_hero", DARK["ink"], fill_w=True),
        T("Jelajah Pustaka — Display Large 32", "display_lg", DARK["ink"]),
        T("Late Night Lossless — Headline Medium 20", "headline_md", DARK["ink"]),
        T("Streaming lossless FLAC 24-bit/96kHz langsung ke perangkat.", "body_lg", DARK["soft"], fill_w=True),
        T("FLAC · 24-BIT / 96 KHZ · 2,840 KBPS · 02:43 / 03:08", "mono_md", DARK["vault"]),
    ])

    ctrl_col = V("Controls", {"gap": 16, "width": 640, "padding": 24, "fill": DARK["surface"], "cornerRadius": 22, "stroke": DARK["border"], "strokeWeight": 1}, [
        T("Komponen kontrol", "mono_xs", DARK["accent"]),
        H("Btns", {"gap": 10}, [
            btn_primary(DARK, "Putar semua", icon="play"),
            btn_secondary(DARK, "Simpan offline", icon="download"),
            btn_destructive(DARK, "Batalkan", icon="close"),
        ], sizing_h="hug"),
        H("Rounds", {"gap": 12, "crossAlign": "center"}, [
            tactile_round(DARK, "shuffle", size=38, active=True),
            tactile_round(DARK, "skip_previous", size=44),
            tactile_round(DARK, "pause", size=58, play=True),
            tactile_round(DARK, "skip_next", size=44),
            tactile_round(DARK, "repeat", size=38),
            switch_pill(DARK, on=True),
        ], sizing_h="hug"),
        input_box(DARK, "https://api.banksal.my.id · Token bks_pat_*", icon="key", mono=True, muted=False),
        meter_bar(DARK, "Kuota Vault", "1.42 / 5.00 GB", 0.28, color=DARK["vault"], width=580, height=10),
    ])

    wheels_row = H("Hardware Dials & Shells", {"gap": 24, "crossAlign": "center"}, [
        surface_card(DARK, "ClickWheel Transport (Dark)", pad=20, gap=10, width=270, children=[
            T("Click-Wheel Transport", "label_sm", DARK["soft"]),
            click_wheel(DARK, "transport", size=210),
        ]),
        surface_card(DARK, "ClickWheel Utility (Dark)", pad=20, gap=10, width=270, children=[
            T("Click-Wheel Aksi Cepat", "label_sm", DARK["accent"]),
            click_wheel(DARK, "utility", size=210),
        ]),
        surface_card(LIGHT, "ClickWheel Utility (Light Sage)", pad=20, gap=10, width=270, children=[
            T("Light Retro Sage", "label_sm", LIGHT["ink"]),
            click_wheel(LIGHT, "utility", size=210),
        ]),
        V("Album+Row Preview", {"gap": 16, "width": 440}, [
            H("Cards", {"gap": 16}, [
                surface_card(DARK, "Album Card Dark", pad=16, gap=0, width=212, children=[
                    album_card(DARK, "AM", "Arctic Monkeys", "24/96", "global", 0, width=180),
                ]),
                surface_card(LIGHT, "Album Card Light", pad=16, gap=0, width=212, children=[
                    album_card(LIGHT, "RAM", "Daft Punk", "24/96", "personal", 2, width=180),
                ]),
            ], sizing_h="hug"),
        ]),
    ], sizing_h="hug")

    return F("BANKSAL v2 — Design Tokens & Component Library", {
        "layout": "vertical", "gap": 32, "padding": 48, "width": 1440,
        "sizingH": "fixed", "sizingV": "hug", "fill": DARK["canvas"],
    }, [
        T("BANKSAL v2 · Sistem Desain", "display_lg", DARK["ink"]),
        V("Palettes", {"gap": 14}, [
            T("Dual Theme Color Tokens", "title_md", DARK["ink"]),
            dark_swatches,
            light_swatches,
        ]),
        H("Scale+Atoms", {"gap": 24, "crossAlign": "min"}, [type_col, ctrl_col], sizing_h="hug"),
        wheels_row,
    ])


def build_admin_screens():
    return [
        screen_login_desktop(DARK),
        screen_admin_overview_desktop(DARK),
        screen_admin_storage_desktop(DARK),
        screen_admin_users_settings_desktop(DARK),
        screen_admin_mobile(DARK),
    ]
