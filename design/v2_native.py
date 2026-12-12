"""BANKSAL v2 — Native Desktop & Mobile App (`banksal-player` Full Rust + Slint) screens."""
from v2_lib import (
    DARK, LIGHT, DESK_W, DESK_H, RAIL_W, MOB_W, MOB_H, MOB_IN,
    F, H, V, R, E, T, ICON, divider, cover_art, surface_card, badge,
    btn_primary, btn_secondary, btn_destructive, icon_btn, tactile_round,
    input_box, meter_bar, switch_pill, brand_mark, native_titlebar,
    spatial_rail, capsule_bar, keycap_dock, album_card, track_row_numbered,
    turntable_stage_left, click_wheel, extrude_fx, recess_fx, card_fx,
)


def _native_desktop_shell(t, name, active_rail, content_node, with_inspector=True, with_capsule=True):
    tb_h = 38
    main_h = DESK_H - tb_h
    insp_w = 320 if with_inspector else 0
    body_w = DESK_W - RAIL_W - insp_w
    kids = [
        {**native_titlebar(t), "x": 0, "y": 0},
        {**spatial_rail(t, active=active_rail, nav_mode="native", height=main_h), "x": 0, "y": tb_h},
        {**content_node, "x": RAIL_W, "y": tb_h},
    ]
    if with_inspector:
        insp = F("Native Queue Inspector", {
            "width": insp_w, "height": main_h, "sizingH": "fixed", "sizingV": "fixed",
            "fill": t["surface"], "stroke": t["border"], "strokeSides": [0, 0, 0, 1], "strokeWeight": 1,
            "layout": "vertical", "gap": 14, "padding": [20, 16, 98, 16],
        }, [
            H("Head", {"mainAlign": "spaceBetween", "crossAlign": "center"}, [
                T("Antrean", "title_md", t["ink"]),
                icon_btn(t, "close", size=28, subtle=True),
            ]),
            divider(t),
            V("Rows", {"gap": 4}, [
                track_row_numbered(t, 1, "I Wanna Be Yours", "Arctic Monkeys", "3:08", 0, active=True, compact=True),
                track_row_numbered(t, 2, "Instant Crush", "Daft Punk", "5:37", 2, compact=True),
                track_row_numbered(t, 3, "Let It Happen", "Tame Impala", "7:47", 4, compact=True),
                track_row_numbered(t, 4, "Weird Fishes", "Radiohead", "5:18", 3, compact=True),
                track_row_numbered(t, 5, "Nights", "Frank Ocean", "5:07", 5, compact=True),
            ]),
            divider(t),
            T("Output · iFi ZEN DAC v2 (24/96)", "mono_xs", t["soft"], fill_w=True),
        ])
        kids.append({**insp, "x": DESK_W - insp_w, "y": tb_h})

    if with_capsule:
        cap_w = body_w - 64 if body_w < 960 else 860
        cx = RAIL_W + (body_w - cap_w) // 2
        kids.append({**capsule_bar(t, width=cap_w, seed=0, native=True), "x": cx, "y": DESK_H - 82})

    return F(name, {
        "width": DESK_W, "height": DESK_H, "sizingH": "fixed", "sizingV": "fixed",
        "fill": t["canvas"], "clip": True,
    }, kids)


def _mobile_os_bar(t):
    return H("OS Status Bar", {
        "height": 28, "sizingV": "fixed", "width": MOB_IN,
        "mainAlign": "spaceBetween", "crossAlign": "center",
    }, [
        T("08:24", "mono_xs", t["ink"]),
        H("Right", {"gap": 6, "crossAlign": "center"}, [
            T("5G", "mono_xs", t["soft"]),
            R("Sig", 14, 8, t["vault"], 3),
            T("92%", "mono_xs", t["soft"]),
        ], sizing_h="hug"),
    ])


# ── N01 · Native Desktop Jelajah + Queue Inspector ───────────────────────────
def screen_native_browse_desktop(t=DARK):
    body_w = DESK_W - RAIL_W - 320
    header = H("Header", {"mainAlign": "spaceBetween", "crossAlign": "center", "gap": 12}, [
        T("Pustaka", "display_lg", t["ink"]),
        H("Filters", {"gap": 8, "crossAlign": "center"}, [
            input_box(t, "Cari track, artis...", icon="search", width=260, height=40),
            btn_secondary(t, "Offline", icon="offline_pin", pad=(8, 14)),
            btn_primary(t, "Putar", icon="play", pad=(8, 16)),
        ], sizing_h="hug"),
    ])
    albums = [
        ("AM", "Arctic Monkeys", "24/96", "global", 0),
        ("Happier Than Ever", "Billie Eilish", "16/44", "global", 1),
        ("Random Access Memories", "Daft Punk", "24/96", "personal", 2),
        ("In Rainbows", "Radiohead", "24/48", "global", 3),
    ]
    albums2 = [
        ("Currents", "Tame Impala", "24/96", "personal", 4),
        ("Blonde", "Frank Ocean", "24/96", "global", 5),
        ("Discovery", "Daft Punk", "24/48", "personal", 2),
        ("OK Computer", "Radiohead", "24/96", "global", 3),
    ]
    cw = 226
    content = V("Native Browse", {"width": body_w, "height": DESK_H - 38, "gap": 24, "padding": [26, 30, 102, 30]}, [
        header,
        H("Grid R1", {"gap": 20}, [album_card(t, a, ar, sp, sc, sd, width=cw) for a, ar, sp, sc, sd in albums]),
        H("Grid R2", {"gap": 20}, [album_card(t, a, ar, sp, sc, sd, width=cw) for a, ar, sp, sc, sd in albums2]),
    ])
    return _native_desktop_shell(t, "N01 · Native Desktop — Jelajah & Antrean Samping", "jelajah", content, with_inspector=True)


# ── N02 / N02-L · Native Desktop Main Player Turntable ───────────────────────
def screen_native_main_player_desktop(t=DARK, suffix="Dark"):
    """Full-focus Native Turntable matching user canvas & designmusicplayerdesktop2.jpg."""
    tb_h = 38
    bot_h = 84
    stage_h = DESK_H - tb_h - bot_h

    bottom_bar = F("Native Bottom Bar", {
        "width": DESK_W, "height": bot_h, "sizingH": "fixed", "sizingV": "fixed",
        "fill": t["surface"], "stroke": t["border"], "strokeSides": [1, 0, 0, 0], "strokeWeight": 1,
        "layout": "horizontal", "mainAlign": "spaceBetween", "crossAlign": "center",
        "padding": [0, 32, 0, 32],
    }, [
        H("Track", {"gap": 14, "crossAlign": "center", "width": 380}, [
            T("05.", "mono_sm", t["soft"]),
            cover_art(0, 44, radius=10),
            V("M", {"gap": 2}, [
                T("I Wanna Be Yours", "label_lg", t["ink"], maxlines=1, fill_w=True),
                T("Arctic Monkeys · AM", "label_sm", t["soft"], maxlines=1, fill_w=True),
            ]),
        ]),
        H("Transport", {"gap": 14, "crossAlign": "center"}, [
            tactile_round(t, "favorite", size=36, active=True, subtle=True),
            tactile_round(t, "shuffle", size=36, active=True, subtle=True),
            tactile_round(t, "skip_previous", size=42),
            tactile_round(t, "pause", size=52, play=True),
            tactile_round(t, "skip_next", size=42),
            tactile_round(t, "repeat", size=36, subtle=True),
            icon_btn(t, "tune", size=36, subtle=True),
        ], sizing_h="hug"),
        H("Right", {"gap": 8, "crossAlign": "center", "mainAlign": "max", "width": 360}, [
            T("02:43", "mono_md", t["accent"]),
            T("/ 03:08", "mono_md", t["soft"]),
        ]),
    ])

    stage_top = H("Stage Top Controls", {"mainAlign": "spaceBetween", "crossAlign": "center", "width": DESK_W - 540 - 36}, [
        H("Back", {"gap": 8, "crossAlign": "center"}, [
            tactile_round(t, "chevron_left", size=36),
            T("Pustaka", "label_sm", t["soft"]),
        ], sizing_h="hug"),
        H("Mode Pills", {"gap": 8, "crossAlign": "center"}, [
            btn_secondary(t, "Mini Window", icon="album", pad=(6, 12)),
            btn_secondary(t, "iFi ZEN DAC v2", icon="volume_up", pad=(6, 12)),
        ], sizing_h="hug"),
    ])

    def _tab(tid, label, active):
        return V(tid, {"gap": 5, "crossAlign": "min"}, [
            T(label, "label_sm", t["accent"] if active else t["soft"]),
            R("Underline", 48, 2, t["accent"] if active else "#00000000", 1),
        ], sizing_h="hug")

    tab_bar = H("Tab Bar", {"gap": 24}, [
        _tab("Tab/Antrean", "ANTREAN", True),
        _tab("Tab/Lirik", "LIRIK", False),
    ], sizing_h="hug")

    tracks = [
        (1, "Old Yellow Bricks", "Favourite Worst Nightmare", "3:11", 3, False),
        (2, "Secret Door", "Humbug", "3:43", 5, False),
        (3, "Black Treacle", "Suck It And See", "3:35", 1, False),
        (4, "Hello You", "The Car", "4:05", 4, False),
        (5, "I Wanna Be Yours", "AM", "3:08", 0, True),
    ]
    right_col = V("Right Column", {"width": 790, "gap": 20}, [
        V("Headline", {"gap": 6}, [
            T("ARCTIC\nMONKEYS", "display_monument", t["ink"], width=790),
            T("I WANNA BE YOURS · AM · 24-BIT / 96 KHZ FLAC", "mono_xs", t["soft"], fill_w=True),
        ]),
        tab_bar,
        V("Tracks", {"gap": 4}, [
            track_row_numbered(t, i, ti, su, du, sd, active=act) for i, ti, su, du, sd, act in tracks
        ]),
    ])

    return F(f"N02 · Native Desktop — Main Player Turntable ({suffix})", {
        "width": DESK_W, "height": DESK_H, "sizingH": "fixed", "sizingV": "fixed",
        "fill": t["canvas"], "clip": True,
    }, [
        {**native_titlebar(t), "x": 0, "y": 0},
        {**turntable_stage_left(t, ratio=0.72, vol_ratio=0.78, seed=0, height=stage_h), "x": 0, "y": tb_h},
        {**stage_top, "x": 540, "y": tb_h + 18},
        {**right_col, "x": 540, "y": tb_h + 76},
        {**bottom_bar, "x": 0, "y": DESK_H - bot_h},
    ])


# ── N03 · Native Desktop Setelan Player (Audio, Animasi, Tema, Akun & Cache) ─
def _setting_toggle_row(t, title, subtitle=None, on=True, color=None):
    txt = [T(title, "title_md", t["ink"], fill_w=True)]
    if subtitle:
        txt.append(T(subtitle, "label_sm", t["soft"], fill_w=True))
    return H(f"Toggle/{title}", {"mainAlign": "spaceBetween", "crossAlign": "center", "gap": 12}, [
        V("Text", {"gap": 2}, txt),
        switch_pill(t, on=on, color=color or t["vault"]),
    ])


def screen_native_settings_desktop(t=DARK):
    body_w = DESK_W - RAIL_W
    col_w = 626

    # Card 1: Playback & Audio Engine
    c_audio = surface_card(t, "Playback & Audio", pad=22, gap=14, width=col_w, children=[
        T("Audio & DAC", "headline_md", t["ink"]),
        V("Dev", {"gap": 5}, [
            T("Perangkat output", "label_sm", t["soft"]),
            input_box(t, "iFi ZEN DAC v2 — ALSA Direct", icon="volume_up", height=40, muted=False, right_icon="expand_more"),
        ]),
        _setting_toggle_row(t, "Exclusive Bit-Perfect", "Cocokkan sample rate asli FLAC", on=True, color=t["vault"]),
        _setting_toggle_row(t, "Gapless playback", on=True, color=t["accent"]),
        H("Gain & Buffer", {"gap": 12, "crossAlign": "center"}, [
            V("RG", {"gap": 4}, [T("ReplayGain", "label_sm", t["soft"]), input_box(t, "Album · -1.5 dB", height=38, muted=False, right_icon="expand_more")]),
            V("BF", {"gap": 4}, [T("Buffer", "label_sm", t["soft"]), input_box(t, "64 ms", mono=True, height=38, muted=False)]),
        ]),
    ])

    # Card 2: Animasi & Tampilan
    c_anim = surface_card(t, "Animasi & Tampilan", pad=22, gap=14, width=col_w, children=[
        T("Animasi & tata letak", "headline_md", t["ink"]),
        _setting_toggle_row(t, "Rotasi piringan", "Animasi vinyl saat lagu diputar", on=True, color=t["accent"]),
        _setting_toggle_row(t, "Kurangi gerak (Reduce Motion)", on=False, color=t["soft"]),
        _setting_toggle_row(t, "Aura warna sampul", on=True, color=t["vault"]),
        _setting_toggle_row(t, "Panel antrean di samping Jelajah", on=True, color=t["accent"]),
    ])

    # Card 3: Tema & Antarmuka
    c_theme = surface_card(t, "Tema & Skala", pad=22, gap=14, width=col_w, children=[
        T("Tema & tampilan", "headline_md", t["ink"]),
        H("Theme Pick", {"mainAlign": "spaceBetween", "crossAlign": "center"}, [
            T("Tema", "title_md", t["ink"]),
            H("P", {"gap": 6}, [
                btn_secondary(t, "Sistem", pad=(6, 12)),
                btn_secondary(t, "Hi-Fi Dark", icon="dark_mode", active=t["mode"] == "dark", pad=(6, 12)),
                btn_secondary(t, "Retro Sage", icon="light_mode", active=t["mode"] == "light", pad=(6, 12)),
            ], sizing_h="hug"),
        ]),
        H("Scale", {"gap": 12}, [
            V("S", {"gap": 4}, [T("Skala UI", "label_sm", t["soft"]), input_box(t, "100%", height=38, muted=False, right_icon="expand_more")]),
            V("L", {"gap": 4}, [T("Main Player", "label_sm", t["soft"]), input_box(t, "Turntable", height=38, muted=False, right_icon="expand_more")]),
        ]),
    ])

    # Card 4: Akun, Server & Cache Offline
    c_account = surface_card(t, "Akun & Cache Offline", pad=22, gap=12, width=col_w, children=[
        H("Head", {"mainAlign": "spaceBetween", "crossAlign": "center"}, [
            T("Akun & cache offline", "headline_md", t["ink"]),
            T("owner · VVIP", "mono_xs", t["vault"]),
        ]),
        input_box(t, "/home/efzyn/.local/share/banksal-player/cache", icon="folder_open", height=38, mono=True, muted=False),
        meter_bar(t, "Cache lokal", "18.4 / 50.0 GB", 0.37, color=t["accent"], width=col_w - 44, height=8),
        H("Foot Actions", {"mainAlign": "spaceBetween", "crossAlign": "center"}, [
            T("api.banksal.my.id · bks_pat_9f2a••••", "mono_xs", t["soft"]),
            H("Btns", {"gap": 8}, [
                btn_secondary(t, "Hapus cache", icon="delete", pad=(6, 12)),
                btn_destructive(t, "Keluar", icon="logout", pad=(6, 12)),
            ], sizing_h="hug"),
        ]),
    ])

    content = V("Native Settings", {"width": body_w, "height": DESK_H - 38, "gap": 22, "padding": [28, 36, 94, 36]}, [
        T("Setelan", "display_lg", t["ink"]),
        H("Row 1", {"gap": 24, "crossAlign": "min"}, [c_audio, c_anim]),
        H("Row 2", {"gap": 24, "crossAlign": "min"}, [c_theme, c_account]),
    ])
    return _native_desktop_shell(t, "N03 · Native Desktop — Setelan Player", "settings", content, with_inspector=False, with_capsule=True)


# ── N04 · Native Desktop Profil, Switch Akun, Logout & Statistik Dengar ──────
def screen_native_profile_desktop(t=DARK):
    body_w = DESK_W - RAIL_W
    left_w = 456
    right_w = 816

    avatar = F("Profile Avatar", {
        "layout": "horizontal", "mainAlign": "center", "crossAlign": "center",
        "width": 48, "height": 48, "sizingH": "fixed", "sizingV": "fixed",
        "cornerRadius": 16, "fill": t["accent_15"],
        "stroke": t["accent_45"], "strokeWeight": 1,
    }, [ICON("person", 22, t["accent"], filled=True)])

    card_session = surface_card(t, "Profil Aktif", pad=22, gap=14, width=left_w, children=[
        H("Identity", {"mainAlign": "spaceBetween", "crossAlign": "center", "gap": 12}, [
            H("Who", {"gap": 12, "crossAlign": "center"}, [
                avatar,
                V("Name", {"gap": 2}, [
                    T("owner", "headline_md", t["ink"], fill_w=True),
                    T("VVIP · bks_pat_9f2a••••", "mono_xs", t["vault"], fill_w=True),
                ]),
            ]),
            btn_destructive(t, "Keluar", icon="logout", pad=(8, 14)),
        ]),
        divider(t),
        meter_bar(t, "Kuota Vault", "1.42 / 5.00 GB · 28%", 0.28, color=t["vault"], width=left_w - 44, height=8),
    ])

    def account_row(initials, uname, srv, is_current=False):
        badge_av = F(f"Av/{uname}", {
            "layout": "horizontal", "mainAlign": "center", "crossAlign": "center",
            "width": 36, "height": 36, "sizingH": "fixed", "sizingV": "fixed",
            "cornerRadius": 12,
            "fill": t["accent_15"] if is_current else t["high"],
            "stroke": t["accent_45"] if is_current else t["border"], "strokeWeight": 1,
        }, [T(initials, "label_sm", t["accent"] if is_current else t["ink"])])
        right_act = (
            ICON("check_circle", 18, t["accent"], filled=True)
            if is_current else
            btn_secondary(t, "Pakai", icon="swap_horiz", pad=(6, 12))
        )
        return H(f"Account/{uname}", {
            "gap": 12, "padding": [10, 12, 10, 12], "cornerRadius": 14,
            "mainAlign": "spaceBetween", "crossAlign": "center",
            "fill": t["low"] if is_current else "#00000000",
            "stroke": t["accent_45"] if is_current else t["border_soft"], "strokeWeight": 1,
        }, [
            H("L", {"gap": 10, "crossAlign": "center"}, [
                badge_av,
                V("M", {"gap": 1}, [
                    T(uname, "label_lg", t["ink"], maxlines=1, fill_w=True),
                    T(srv, "mono_xs", t["soft"], maxlines=1, fill_w=True),
                ]),
            ]),
            right_act,
        ])

    card_switch = surface_card(t, "Ganti Akun", pad=22, gap=12, width=left_w, children=[
        T("Ganti akun", "headline_md", t["ink"]),
        account_row("OW", "owner", "api.banksal.my.id · VVIP", is_current=True),
        account_row("AL", "alice", "api.banksal.my.id · PRO", is_current=False),
        account_row("LS", "local-studio", "192.168.1.40:8080 · VVIP", is_current=False),
        btn_secondary(t, "Tambah akun", icon="add", width=left_w - 44),
    ])

    left_col = V("Left Column", {"width": left_w, "gap": 20}, [card_session, card_switch])

    # Right column: Listening Statistics (KPIs + Top Artis + Top Lagu + Top Album)
    kpi_w = (right_w - 36) // 4
    def kpi_tile(lbl, val, sub, color):
        return surface_card(t, f"KPI/{lbl}", pad=[14, 16, 14, 16], gap=4, radius=18, width=kpi_w, children=[
            T(lbl, "label_sm", t["soft"], fill_w=True),
            T(val, "display_md", color, fill_w=True),
            T(sub, "mono_xs", t["soft"], fill_w=True),
        ])

    kpi_row = H("Stats KPI Row", {"gap": 12}, [
        kpi_tile("Total Putar", "48x", "32 lagu unik", t["ink"]),
        kpi_tile("Waktu Dengar", "3j 14m", "8 artis unik", t["accent"]),
        kpi_tile("Dominasi", "68%", "Hi-Res Lossless", t["vault"]),
        kpi_tile("Top Album", "AM", "Arctic Monkeys · 16x", t["ink"]),
    ])

    col_stat_w = (right_w - 16) // 2
    top_artists = [
        (1, "Arctic Monkeys", "16x · 54m", 1.0, t["accent"]),
        (2, "Ariana Grande", "11x · 36m", 0.69, t["vault"]),
        (3, "Billie Eilish", "9x · 31m", 0.56, t["vault"]),
        (4, "Avenged Sevenfold", "7x · 38m", 0.44, t["soft"]),
        (5, "Daft Punk", "5x · 25m", 0.31, t["soft"]),
    ]
    artist_rows = []
    bar_w = col_stat_w - 40
    for rank, aname, stat_s, ratio, bar_col in top_artists:
        artist_rows.append(V(f"TopArtist/{rank}", {"gap": 5}, [
            H("Head", {"mainAlign": "spaceBetween", "crossAlign": "center"}, [
                H("L", {"gap": 8, "crossAlign": "center"}, [
                    T(f"{rank:02d}.", "mono_xs", t["accent"] if rank == 1 else t["soft"]),
                    T(aname, "label_lg", t["ink"], maxlines=1),
                ]),
                T(stat_s, "mono_xs", t["soft"]),
            ]),
            F("Bar", {"width": bar_w, "height": 6, "sizingH": "fixed", "sizingV": "fixed",
                      "fill": t["lowest"], "cornerRadius": 999, "clip": True}, [
                R("Fill", max(10, round(bar_w * ratio)), 6, bar_col, 999),
            ]),
        ]))

    card_top_artists = surface_card(t, "Top Artis", pad=20, gap=12, width=col_stat_w, children=[
        H("H", {"mainAlign": "spaceBetween", "crossAlign": "center"}, [
            T("Top artis", "headline_md", t["ink"]),
            T("Berdasarkan jumlah putar", "mono_xs", t["soft"]),
        ]),
        divider(t),
        V("Artist List", {"gap": 12}, artist_rows),
    ])

    top_songs = [
        (1, "bye", "Ariana Grande · Hi-Res Lossless", "9x", True),
        (2, "I Wanna Be Yours", "Arctic Monkeys · Hi-Res Lossless", "7x", False),
        (3, "Happier Than Ever", "Billie Eilish · Lossless", "6x", False),
        (4, "Hail to the King", "Avenged Sevenfold · Lossless", "5x", False),
        (5, "Instant Crush", "Daft Punk · Hi-Res Lossless", "4x", False),
    ]
    song_rows = []
    for rank, stitle, ssub, plays, act in top_songs:
        song_rows.append(H(f"TopSong/{rank}", {
            "gap": 10, "padding": [8, 10, 8, 10], "cornerRadius": 12,
            "mainAlign": "spaceBetween", "crossAlign": "center",
            "fill": t["low"] if act else "#00000000",
            "stroke": t["accent_45"] if act else "#00000000", "strokeWeight": 1,
        }, [
            H("L", {"gap": 10, "crossAlign": "center"}, [
                T(f"{rank:02d}.", "mono_xs", t["accent"] if act else t["soft"]),
                V("M", {"gap": 1}, [
                    T(stitle, "label_lg", t["accent"] if act else t["ink"], maxlines=1, fill_w=True),
                    T(ssub, "caption", t["soft"], maxlines=1, fill_w=True),
                ]),
            ]),
            badge(t, plays, "accent" if act else "neutral", size="sm"),
        ]))

    card_top_songs = surface_card(t, "Top Lagu", pad=20, gap=10, width=col_stat_w, children=[
        H("H", {"mainAlign": "spaceBetween", "crossAlign": "center"}, [
            T("Top lagu", "headline_md", t["ink"]),
            btn_secondary(t, "Putar Top", icon="play", pad=(5, 11)),
        ]),
        divider(t),
        V("Song List", {"gap": 4}, song_rows),
    ])

    right_col = V("Stats Right Column", {"width": right_w, "gap": 16}, [
        kpi_row,
        H("Top Two Cols", {"gap": 16, "crossAlign": "min"}, [card_top_artists, card_top_songs]),
    ])

    content = V("Native Profile", {"width": body_w, "height": DESK_H - 38, "gap": 22, "padding": [28, 36, 94, 36]}, [
        H("Head", {"mainAlign": "spaceBetween", "crossAlign": "center"}, [
            T("Profil & Statistik", "display_lg", t["ink"]),
            T("owner · api.banksal.my.id · VVIP", "mono_xs", t["soft"]),
        ]),
        H("Profile Columns", {"gap": 24, "crossAlign": "min"}, [left_col, right_col]),
    ])
    return _native_desktop_shell(t, "N04 · Native Desktop — Profil, Akun & Statistik", "profile", content, with_inspector=False, with_capsule=True)


# ── N05 · Mobile Native Login & Koneksi Server ───────────────────────────────
def screen_native_login_mobile(t=DARK):
    card = surface_card(t, "Native Connect Card", pad=22, gap=16, width=MOB_IN, children=[
        H("Head", {"gap": 12, "crossAlign": "center"}, [
            brand_mark(t, size=36, label=False),
            T("BANKSAL", "headline_md", t["ink"], fill_w=True),
        ]),
        divider(t),
        V("S", {"gap": 6}, [
            T("Server", "label_sm", t["ink"]),
            input_box(t, "https://api.banksal.my.id", icon="public", mono=True, muted=False),
        ]),
        V("U", {"gap": 6}, [
            T("Username / Token", "label_sm", t["ink"]),
            input_box(t, "owner", icon="verified_user", muted=False),
        ]),
        V("P", {"gap": 6}, [
            T("Kata sandi", "label_sm", t["ink"]),
            input_box(t, "••••••••••••", icon="lock", mono=True, muted=False, right_icon="visibility"),
        ]),
        btn_primary(t, "Masuk", width=MOB_IN - 44),
        btn_secondary(t, "Masuk pakai token", icon="key", width=MOB_IN - 44),
    ])
    return F("N05 · Mobile Native — Login & Setup Server", {
        "width": MOB_W, "height": MOB_H, "sizingH": "fixed", "sizingV": "fixed",
        "fill": t["canvas"], "clip": True, "layout": "vertical", "gap": 20,
        "padding": [12, 16, 24, 16], "crossAlign": "center", "mainAlign": "spaceBetween",
    }, [
        _mobile_os_bar(t),
        card,
        R("PadBottom", 10, 10),
    ])


# ── N06 · Mobile Native Jelajah & Offline FLAC ───────────────────────────────
def screen_native_browse_mobile(t=DARK):
    cw = (MOB_IN - 12) // 2
    sync_banner = surface_card(t, "Native Offline Banner", pad=14, gap=10, radius=18, width=MOB_IN, children=[
        meter_bar(t, "Offline · 32 FLAC", "1.12 GB", 1.0, color=t["vault"], width=MOB_IN - 28, height=6),
    ])
    body = V("Mob Native Browse", {"width": MOB_W, "height": MOB_H, "gap": 14, "padding": [12, 16, 160, 16]}, [
        _mobile_os_bar(t),
        H("Mob Header", {"mainAlign": "spaceBetween", "crossAlign": "center"}, [
            brand_mark(t, size=32, sub=None),
            T("USB DAC", "mono_xs", t["vault"]),
        ]),
        input_box(t, "Cari track, artis...", icon="search", height=40),
        sync_banner,
        H("R1", {"gap": 12}, [
            album_card(t, "AM", "Arctic Monkeys", "24/96", "global", 0, width=cw),
            album_card(t, "Random Access Memories", "Daft Punk", "24/96", "personal", 2, width=cw),
        ]),
    ])
    return F("N06 · Mobile Native — Jelajah & Cache Offline", {
        "width": MOB_W, "height": MOB_H, "sizingH": "fixed", "sizingV": "fixed",
        "fill": t["canvas"], "clip": True,
    }, [
        {**body, "x": 0, "y": 0},
        {**capsule_bar(t, mobile=True, width=MOB_IN, seed=0, native=True), "x": 16, "y": MOB_H - 148},
        {**keycap_dock(t, active="jelajah", nav_mode="native", width=MOB_IN), "x": 16, "y": MOB_H - 78},
    ])


# ── N07 · Mobile Native Main Player Click-Wheel + USB DAC Pill ────────────────
def screen_native_now_mobile(t=DARK):
    card_w = MOB_W - 24
    card_h = MOB_H - 54
    inner_w = card_w - 40

    topbar = H("Now Topbar", {"mainAlign": "spaceBetween", "crossAlign": "center", "width": inner_w}, [
        tactile_round(t, "chevron_left", size=38),
        T("USB DAC · 24/96", "mono_xs", t["vault"]),
        icon_btn(t, "more_vert", size=36, subtle=True),
    ])
    art_well = F("Squircle Cover Well", {
        "width": 236, "height": 236, "sizingH": "fixed", "sizingV": "fixed",
        "cornerRadius": 28, "padding": 10, "fill": t["lowest"], "effects": recess_fx(t),
    }, [cover_art(2, 216, radius=19)])
    info = V("Info", {"gap": 5, "crossAlign": "center", "width": inner_w}, [
        T("Instant Crush", "display_md", t["ink"], width=inner_w, align="center"),
        T("Daft Punk · Random Access Memories", "label_sm", t["soft"], width=inner_w, align="center"),
    ])
    seek_w = inner_w - 12
    seek = V("Seek", {"gap": 7, "width": seek_w}, [
        F("Track", {"width": seek_w, "height": 8, "sizingH": "fixed", "sizingV": "fixed",
                    "fill": t["lowest"], "cornerRadius": 999, "effects": recess_fx(t)}, [
            R("Fill", round(seek_w * 0.45), 8, t["vault"], 999),
        ]),
        H("Time", {"mainAlign": "spaceBetween"}, [
            T("02:32", "mono_xs", t["soft"]),
            T("05:37", "mono_xs", t["soft"]),
        ]),
    ])
    card = surface_card(t, "Native Mobile Chassis", pad=[20, 20, 24, 20], gap=16, radius=34, width=card_w,
                        props={"height": card_h, "sizingV": "fixed", "crossAlign": "center", "mainAlign": "spaceBetween"},
                        children=[
                            topbar,
                            art_well,
                            info,
                            seek,
                            click_wheel(t, mode="transport", size=232, playing=True),
                        ])
    return F("N07 · Mobile Native — Main Player Click-Wheel", {
        "width": MOB_W, "height": MOB_H, "sizingH": "fixed", "sizingV": "fixed",
        "fill": t["canvas"], "clip": True, "layout": "vertical", "gap": 8,
        "padding": [8, 12, 12, 12], "crossAlign": "center", "mainAlign": "spaceBetween",
    }, [_mobile_os_bar(t), card])


# ── N08 · Mobile Native Setelan Player (Audio, Animasi, Tema, Akun, Cache) ───
def screen_native_settings_mobile(t=DARK):
    cw = MOB_IN
    c_acc = surface_card(t, "Akun", pad=14, gap=8, radius=18, width=cw, children=[
        H("Top", {"mainAlign": "spaceBetween", "crossAlign": "center"}, [
            H("Who", {"gap": 10, "crossAlign": "center"}, [
                brand_mark(t, size=34, label=False),
                V("M", {"gap": 1}, [
                    T("owner · VVIP", "title_md", t["ink"], fill_w=True),
                    T("api.banksal.my.id", "mono_xs", t["soft"], fill_w=True),
                ]),
            ]),
            icon_btn(t, "logout", size=34),
        ]),
    ])

    c_aud = surface_card(t, "Audio", pad=14, gap=10, radius=18, width=cw, children=[
        T("Audio", "title_md", t["ink"]),
        H("Bit", {"mainAlign": "spaceBetween", "crossAlign": "center"}, [
            T("Exclusive Bit-Perfect", "label_lg", t["ink"]),
            switch_pill(t, on=True, color=t["vault"]),
        ]),
        H("Gap", {"mainAlign": "spaceBetween", "crossAlign": "center"}, [
            T("Gapless playback", "label_lg", t["ink"]),
            switch_pill(t, on=True, color=t["accent"]),
        ]),
    ])

    c_vis = surface_card(t, "Animasi & Tema", pad=14, gap=10, radius=18, width=cw, children=[
        T("Tema & animasi", "title_md", t["ink"]),
        H("Themes", {"gap": 6}, [
            btn_secondary(t, "Sistem", pad=(6, 12)),
            btn_secondary(t, "Dark", icon="dark_mode", active=t["mode"] == "dark", pad=(6, 12)),
            btn_secondary(t, "Sage", icon="light_mode", active=t["mode"] == "light", pad=(6, 12)),
        ], sizing_h="hug"),
        H("Anim", {"mainAlign": "spaceBetween", "crossAlign": "center"}, [
            T("Animasi piringan", "label_lg", t["ink"]),
            switch_pill(t, on=True, color=t["accent"]),
        ]),
        H("Red", {"mainAlign": "spaceBetween", "crossAlign": "center"}, [
            T("Kurangi gerak", "label_lg", t["ink"]),
            switch_pill(t, on=False, color=t["soft"]),
        ]),
    ])

    c_cache = surface_card(t, "Cache", pad=14, gap=8, radius=18, width=cw, children=[
        H("Top", {"mainAlign": "spaceBetween", "crossAlign": "center"}, [
            T("Cache lokal", "label_lg", t["ink"]),
            icon_btn(t, "delete", size=32),
        ]),
        meter_bar(t, "1.12 / 8.00 GB", "14%", 0.14, color=t["vault"], width=cw - 28, height=7),
    ])

    body = V("Mob Native Settings", {"width": MOB_W, "height": MOB_H, "gap": 12, "padding": [10, 16, 92, 16]}, [
        _mobile_os_bar(t),
        T("Setelan", "display_md", t["ink"]),
        c_acc,
        c_aud,
        c_vis,
        c_cache,
    ])
    return F("N08 · Mobile Native — Setelan Player", {
        "width": MOB_W, "height": MOB_H, "sizingH": "fixed", "sizingV": "fixed",
        "fill": t["canvas"], "clip": True,
    }, [
        {**body, "x": 0, "y": 0},
        {**keycap_dock(t, active="settings", nav_mode="native", width=MOB_IN), "x": 16, "y": MOB_H - 78},
    ])


def build_native_screens():
    return [
        screen_native_browse_desktop(DARK),
        screen_native_main_player_desktop(DARK, "Dark"),
        screen_native_main_player_desktop(LIGHT, "Light Sage"),
        screen_native_settings_desktop(DARK),
        screen_native_profile_desktop(DARK),
        screen_native_login_mobile(DARK),
        screen_native_browse_mobile(DARK),
        screen_native_now_mobile(DARK),
        screen_native_settings_mobile(DARK),
    ]
