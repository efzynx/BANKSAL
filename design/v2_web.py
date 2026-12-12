"""BANKSAL v2 — Web Player & PWA screens (Desktop 1440x900 & Mobile 390x844, Dark + Light)."""
from v2_lib import (
    DARK, LIGHT, DESK_W, DESK_H, RAIL_W, MOB_W, MOB_H, MOB_IN,
    F, H, V, R, E, T, ICON, divider, cover_art, surface_card, badge,
    btn_primary, btn_secondary, btn_destructive, icon_btn, tactile_round,
    input_box, meter_bar, switch_pill, brand_mark, spatial_rail,
    capsule_bar, keycap_dock, album_card, track_row_numbered,
    turntable_stage_left, click_wheel, extrude_fx, recess_fx, card_fx, accent_fx,
)


def _desktop_shell(t, name, active_rail, content_node, with_capsule=True, capsule_seed=0):
    body_w = DESK_W - RAIL_W
    children = [
        {**spatial_rail(t, active=active_rail, nav_mode="web", height=DESK_H), "x": 0, "y": 0},
        {**content_node, "x": RAIL_W, "y": 0},
    ]
    if with_capsule:
        cx = RAIL_W + (body_w - 880) // 2
        children.append({**capsule_bar(t, width=880, seed=capsule_seed), "x": cx, "y": DESK_H - 84})
    return F(name, {
        "width": DESK_W, "height": DESK_H, "sizingH": "fixed", "sizingV": "fixed",
        "fill": t["canvas"], "clip": True,
    }, children)


def _mobile_shell(t, name, active_dock, body_node, with_capsule=True, capsule_seed=0):
    children = [
        {**body_node, "x": 0, "y": 0},
    ]
    if with_capsule:
        children.append({**capsule_bar(t, mobile=True, width=MOB_IN, seed=capsule_seed), "x": 16, "y": MOB_H - 148})
    children.append({**keycap_dock(t, active=active_dock, nav_mode="web", width=MOB_IN), "x": 16, "y": MOB_H - 78})
    return F(name, {
        "width": MOB_W, "height": MOB_H, "sizingH": "fixed", "sizingV": "fixed",
        "fill": t["canvas"], "clip": True,
    }, children)


def _scope_pills(t, active="all"):
    items = [("all", "Semua"), ("global", "Global"), ("personal", "Vault")]
    kids = []
    for k, lbl in items:
        on = k == active
        kids.append(H(f"Scope/{k}", {
            "padding": [7, 14, 7, 14], "cornerRadius": 10,
            "fill": t["high"] if on else t["base"],
            "stroke": t["accent_45"] if on else t["border"], "strokeWeight": 1, "crossAlign": "center",
        }, [
            T(lbl, "label_sm", t["accent"] if on else t["soft"]),
        ], sizing_h="hug"))
    return H("Scope Switcher", {"gap": 6}, kids, sizing_h="hug")


# ── W01 / W01-L · Desktop Jelajah Pustaka ────────────────────────────────────
def screen_web_browse_desktop(t=DARK, suffix="Dark"):
    body_w = DESK_W - RAIL_W
    header = H("Top Header", {"mainAlign": "spaceBetween", "crossAlign": "center", "gap": 16}, [
        V("Title Group", {"gap": 2}, [
            T("Pustaka", "display_lg", t["ink"]),
            T("128 album · 1.42 GB Vault", "mono_xs", t["soft"]),
        ]),
        H("Search & Scope", {"gap": 10, "crossAlign": "center"}, [
            input_box(t, "Cari judul, artis, album...", icon="search", width=290, height=40),
            _scope_pills(t, "all"),
            btn_primary(t, "Putar semua", icon="play", pad=(9, 16)),
        ], sizing_h="hug"),
    ])

    albums = [
        ("AM", "Arctic Monkeys", "24/96", "global", 0),
        ("Happier Than Ever", "Billie Eilish", "16/44", "global", 1),
        ("Random Access Memories", "Daft Punk", "24/96", "personal", 2),
        ("In Rainbows", "Radiohead", "24/48", "global", 3),
        ("Currents", "Tame Impala", "24/96", "personal", 4),
    ]
    albums_row2 = [
        ("Blonde", "Frank Ocean", "24/96", "global", 5),
        ("Channel Orange", "Frank Ocean", "16/44", "global", 1),
        ("Discovery", "Daft Punk", "24/48", "personal", 2),
        ("OK Computer", "Radiohead", "24/96", "global", 3),
        ("Lonerism", "Tame Impala", "16/44", "global", 4),
    ]
    cw = 232
    row1 = H("Album Grid Row 1", {"gap": 24}, [album_card(t, a, ar, sp, sc, sd, width=cw) for a, ar, sp, sc, sd in albums])
    row2 = H("Album Grid Row 2", {"gap": 24}, [album_card(t, a, ar, sp, sc, sd, width=cw) for a, ar, sp, sc, sd in albums_row2])

    content = V("Browse Content", {"width": body_w, "height": DESK_H, "gap": 24, "padding": [28, 36, 108, 36]}, [
        header,
        V("Section Grid", {"gap": 20}, [
            row1,
            row2,
        ]),
    ])
    return _desktop_shell(t, f"W01 · Desktop — Jelajah Pustaka ({suffix})", "jelajah", content, with_capsule=True, capsule_seed=0)


# ── W02 / W02-L · Desktop Main Player Turntable (adopts designmusicplayerdesktop2.jpg) ─
def screen_web_main_player_desktop(t=DARK, tab="queue", suffix="Dark"):
    """Full-focus turntable layout inspired by designmusicplayerdesktop2.jpg in BANKSAL Hi-Fi tokens."""
    # Bottom full-width transport bar (height 86px)
    bottom_bar = F("Player Bottom Bar", {
        "width": DESK_W, "height": 86, "sizingH": "fixed", "sizingV": "fixed",
        "fill": t["surface"], "stroke": t["border"], "strokeSides": [1, 0, 0, 0], "strokeWeight": 1,
        "layout": "horizontal", "mainAlign": "spaceBetween", "crossAlign": "center",
        "padding": [0, 36, 0, 36],
    }, [
        # Active track number + mini thumb + title
        H("Now Active Meta", {"gap": 14, "crossAlign": "center", "width": 360}, [
            T("05.", "mono_sm", t["soft"]),
            cover_art(0, 46, radius=11),
            V("Text", {"gap": 2}, [
                T("I WANNA BE YOURS", "label_lg", t["ink"], maxlines=1, fill_w=True),
                T("Arctic Monkeys · AM · Hi-Res 24/96", "label_sm", t["soft"], maxlines=1, fill_w=True),
            ]),
        ]),
        # Center crisp transport cluster
        H("Transport Controls", {"gap": 14, "crossAlign": "center"}, [
            tactile_round(t, "favorite", size=36, active=True, subtle=True),
            tactile_round(t, "shuffle", size=36, active=True, subtle=True),
            tactile_round(t, "skip_previous", size=42),
            tactile_round(t, "pause", size=54, play=True),
            tactile_round(t, "skip_next", size=42),
            tactile_round(t, "repeat", size=36, subtle=True),
            tactile_round(t, "offline_pin", size=36, active=True, subtle=True),
        ], sizing_h="hug"),
        # Tabular time
        H("Duration Meta", {"gap": 8, "crossAlign": "center", "mainAlign": "max", "width": 320}, [
            T("02:43", "mono_md", t["accent"]),
            T("/ 03:08", "mono_md", t["soft"]),
        ]),
    ])

    # Top bar aligned cleanly in right column (x=540..1404) so left turntable tonearm stays unobstructed
    stage_top = H("Focus Overlay Topbar", {"mainAlign": "spaceBetween", "crossAlign": "center", "width": DESK_W - 540 - 36}, [
        H("Back Button", {"gap": 8, "crossAlign": "center"}, [
            tactile_round(t, "chevron_left", size=36),
            T("Pustaka", "label_sm", t["soft"]),
        ], sizing_h="hug"),
        H("ThemeToggle", {"gap": 6, "padding": [6, 12, 6, 12], "cornerRadius": 10, "fill": t["base"],
                          "stroke": t["border"], "strokeWeight": 1, "crossAlign": "center"}, [
            ICON("light_mode" if t["mode"] == "dark" else "dark_mode", 13, t["soft"]),
            T("Retro Sage" if t["mode"] == "dark" else "Hi-Fi Dark", "label_sm", t["soft"]),
        ], sizing_h="hug"),
    ])

    # Minimal underline tabs matching clean turntable player style
    def _tab(tid, label, active):
        return V(tid, {"gap": 5, "crossAlign": "min"}, [
            T(label, "label_sm", t["accent"] if active else t["soft"]),
            R("Underline", 48, 2, t["accent"] if active else "#00000000", 1),
        ], sizing_h="hug")

    tab_pills = H("Deck Switcher", {"gap": 24}, [
        _tab("Tab/Antrean", "ANTREAN", tab == "queue"),
        _tab("Tab/Lirik", "LIRIK", tab == "lyrics"),
    ], sizing_h="hug")

    if tab == "queue":
        tracks = [
            (1, "Old Yellow Bricks", "Favourite Worst Nightmare", "3:11", 3, False),
            (2, "Secret Door", "Humbug", "3:43", 5, False),
            (3, "Black Treacle", "Suck It And See", "3:35", 1, False),
            (4, "Hello You", "The Car", "4:05", 4, False),
            (5, "I Wanna Be Yours", "AM", "3:08", 0, True),
        ]
        right_body = V("Queue List", {"gap": 4}, [
            track_row_numbered(t, i, ti, su, du, sd, active=act) for i, ti, su, du, sd, act in tracks
        ])
    else:
        lrc = [
            ("02:26", "I wanna be your vacuum cleaner", False),
            ("02:32", "Breathing in your dust", False),
            ("02:38", "I wanna be your Ford Cortina", False),
            ("02:43", "I will never rust — at least as deep as the Pacific Ocean", True),
            ("02:51", "I wanna be yours, wanna be yours, wanna be yours", False),
        ]
        lrc_rows = []
        for ts, line, act in lrc:
            lrc_rows.append(H(f"LRC/{ts}", {
                "gap": 14, "padding": [12, 14, 12, 14], "cornerRadius": 14,
                "fill": t["accent_15"] if act else "#00000000", "crossAlign": "center",
            }, [
                T(ts, "mono_xs", t["accent"] if act else t["placeholder"], width=44),
                T(line, "headline_md" if act else "title_lg", t["ink"] if act else t["soft"], fill_w=True),
            ]))
        right_body = V("Lyrics Panel", {"gap": 6}, lrc_rows)

    right_col = V("Right Info & Queue", {"width": 790, "gap": 20}, [
        V("Hero Track Headline", {"gap": 6}, [
            T("ARCTIC\nMONKEYS", "display_monument", t["ink"], width=790),
            T("I WANNA BE YOURS · AM · 24-BIT / 96 KHZ FLAC", "mono_xs", t["soft"], fill_w=True),
        ]),
        tab_pills,
        right_body,
    ])

    stage_h = DESK_H - 86
    return F(f"W02 · Desktop — Main Player Turntable ({suffix})", {
        "width": DESK_W, "height": DESK_H, "sizingH": "fixed", "sizingV": "fixed",
        "fill": t["canvas"], "clip": True,
    }, [
        {**turntable_stage_left(t, ratio=0.72, vol_ratio=0.78, seed=0, height=stage_h), "x": 0, "y": 0},
        {**stage_top, "x": 540, "y": 24},
        {**right_col, "x": 540, "y": 88},
        {**bottom_bar, "x": 0, "y": DESK_H - 86},
    ])


# ── W03 · Desktop Detail Album & Tracklist ───────────────────────────────────
def screen_web_album_desktop(t=DARK):
    body_w = DESK_W - RAIL_W
    hero = H("Album Hero", {"gap": 28, "crossAlign": "center"}, [
        F("Cover Frame", {"width": 220, "height": 220, "sizingH": "fixed", "sizingV": "fixed",
                          "cornerRadius": 28, "padding": 10, "fill": t["lowest"], "effects": recess_fx(t)}, [
            cover_art(0, 200, radius=20),
        ]),
        V("Album Meta", {"gap": 10}, [
            T("AM (2013)", "display_lg", t["ink"]),
            T("Arctic Monkeys · 12 lagu · 41:43 · 24/96 FLAC", "body_lg", t["soft"]),
            H("Actions", {"gap": 10, "padding": [6, 0, 0, 0]}, [
                btn_primary(t, "Putar", icon="play"),
                btn_secondary(t, "Acak", icon="shuffle"),
                btn_secondary(t, "Offline", icon="download"),
                btn_secondary(t, "Playlist", icon="playlist_add"),
            ], sizing_h="hug"),
        ]),
    ])
    rows = [
        track_row_numbered(t, 1, "Do I Wanna Know?", "Arctic Monkeys", "4:32", 0, active=True, show_cover=False),
        track_row_numbered(t, 2, "R U Mine?", "Arctic Monkeys", "3:21", 0, show_cover=False),
        track_row_numbered(t, 3, "One for the Road", "Arctic Monkeys", "3:26", 0, show_cover=False),
        track_row_numbered(t, 4, "Arabella", "Arctic Monkeys", "3:27", 0, show_cover=False),
        track_row_numbered(t, 5, "I Wanna Be Yours", "Arctic Monkeys", "3:08", 0, show_cover=False),
    ]
    content = V("Album Content", {"width": body_w, "height": DESK_H, "gap": 24, "padding": [32, 42, 108, 42]}, [
        H("Back Link", {"gap": 6, "crossAlign": "center"}, [
            tactile_round(t, "chevron_left", size=34), T("Pustaka", "label_sm", t["soft"]),
        ], sizing_h="hug"),
        hero,
        surface_card(t, "Tracklist Card", pad=14, gap=4, children=rows),
    ])
    return _desktop_shell(t, "W03 · Desktop — Detail Album", "jelajah", content, with_capsule=True, capsule_seed=0)


# ── W04 · Desktop Koleksi Pribadi ────────────────────────────────────────────
def screen_web_collections_desktop(t=DARK):
    body_w = DESK_W - RAIL_W
    tabs = H("Sub Tabs", {"gap": 8}, [
        btn_secondary(t, "Playlist (4)", icon="queue_music", active=True, pad=(8, 16)),
        btn_secondary(t, "Favorit (28)", icon="favorite", pad=(8, 16)),
        btn_secondary(t, "Riwayat (64)", icon="history", pad=(8, 16)),
    ], sizing_h="hug")

    pl_cards = V("Playlist List", {"gap": 12}, [
        surface_card(t, "PL/1", pad=16, gap=8, children=[
            H("Row", {"mainAlign": "spaceBetween", "crossAlign": "center"}, [
                H("L", {"gap": 12, "crossAlign": "center"}, [
                    cover_art(2, 48, radius=12),
                    V("Meta", {"gap": 2}, [
                        T("Late Night Lossless", "title_md", t["ink"]),
                        T("14 lagu · Global & Vault", "label_sm", t["soft"]),
                    ]),
                ]),
                btn_primary(t, "Putar", icon="play", pad=(8, 16)),
            ]),
        ]),
        surface_card(t, "PL/2", pad=16, gap=8, children=[
            H("Row", {"mainAlign": "spaceBetween", "crossAlign": "center"}, [
                H("L", {"gap": 12, "crossAlign": "center"}, [
                    cover_art(4, 48, radius=12),
                    V("Meta", {"gap": 2}, [
                        T("Hi-Res Test", "title_md", t["ink"]),
                        T("8 lagu · 24/96 & 24/192", "label_sm", t["soft"]),
                    ]),
                ]),
                btn_secondary(t, "Putar", icon="play", pad=(8, 16)),
            ]),
        ]),
    ])

    create_card = surface_card(t, "Create Playlist Form", pad=22, gap=14, width=400, children=[
        T("Playlist baru", "headline_md", t["ink"]),
        V("F1", {"gap": 6}, [T("Nama", "label_sm", t["ink"]), input_box(t, "Mis. Late Night")]),
        V("F2", {"gap": 6}, [T("Catatan", "label_sm", t["ink"]), input_box(t, "Opsional")]),
        btn_primary(t, "Buat", icon="add", width=356),
    ])

    split = H("Collections Split", {"gap": 24, "crossAlign": "min"}, [pl_cards, create_card])
    content = V("Collections Content", {"width": body_w, "height": DESK_H, "gap": 22, "padding": [32, 42, 108, 42]}, [
        T("Koleksi", "display_lg", t["ink"]),
        tabs,
        split,
    ])
    return _desktop_shell(t, "W04 · Desktop — Koleksi Pribadi", "koleksi", content, with_capsule=True, capsule_seed=2)


# ── W05 · Desktop Vault Pribadi & BYO R2 ─────────────────────────────────────
def screen_web_vault_desktop(t=DARK):
    body_w = DESK_W - RAIL_W
    tabs = H("Vault Tabs", {"gap": 8}, [
        btn_secondary(t, "File", icon="cloud", active=True, pad=(8, 16)),
        btn_secondary(t, "BYO R2", icon="folder", pad=(8, 16)),
        btn_secondary(t, "OpenSubsonic", icon="radio", pad=(8, 16)),
    ], sizing_h="hug")

    quota_card = surface_card(t, "Quota & Upload", pad=22, gap=14, children=[
        H("Head", {"mainAlign": "spaceBetween", "crossAlign": "center"}, [
            T("Kuota penyimpanan · Tier Pro", "title_md", t["ink"]),
            T("1.42 / 5.00 GB", "mono_sm", t["vault"]),
        ]),
        meter_bar(t, "24 file tersimpan", "28%", 0.28, color=t["vault"], width=1238, height=8),
        F("Upload Dropzone", {
            "layout": "vertical", "gap": 8, "padding": 22, "cornerRadius": 18,
            "width": 1238, "sizingH": "fill",
            "fill": t["lowest"], "stroke": t["vault_stroke"], "strokeWeight": 1.5,
            "crossAlign": "center", "mainAlign": "center", "effects": recess_fx(t),
        }, [
            ICON("upload", 22, t["vault"]),
            T("Tarik file FLAC, ALAC, atau .lrc ke sini", "title_md", t["ink"]),
            T("Upload 16 MiB chunk · privat per akun", "label_sm", t["soft"]),
        ]),
    ])

    files_card = surface_card(t, "Vault Files", pad=20, gap=10, children=[
        H("H", {"mainAlign": "spaceBetween", "crossAlign": "center"}, [
            T("Daftar file", "title_md", t["ink"]),
            H("A", {"gap": 8}, [
                btn_secondary(t, "Auto-sync", icon="refresh", pad=(7, 12)),
                btn_secondary(t, "Indeks ulang", icon="search", pad=(7, 12)),
            ], sizing_h="hug"),
        ]),
        track_row_numbered(t, 1, "Instant Crush.flac", "Daft Punk · Random Access Memories · 64.2 MB", "5:37", 2, active=False, compact=True),
        track_row_numbered(t, 2, "Let It Happen.flac", "Tame Impala · Currents · 81.4 MB", "7:47", 4, active=False, compact=True),
    ])

    content = V("Vault Content", {"width": body_w, "height": DESK_H, "gap": 20, "padding": [32, 42, 108, 42]}, [
        H("Head Row", {"mainAlign": "spaceBetween", "crossAlign": "center"}, [
            T("Vault", "display_lg", t["ink"]),
            btn_secondary(t, "Addon Key", icon="key"),
        ]),
        tabs,
        quota_card,
        files_card,
    ])
    return _desktop_shell(t, "W05 · Desktop — Vault Pribadi & Upload", "vault", content, with_capsule=True, capsule_seed=2)


# ── W06 / W06-L · Mobile Jelajah ─────────────────────────────────────────────
def screen_web_browse_mobile(t=DARK, suffix="Dark"):
    cw = (MOB_IN - 12) // 2
    albums = [
        ("AM", "Arctic Monkeys", "24/96", "global", 0),
        ("Happier Than Ever", "Billie Eilish", "16/44", "global", 1),
        ("Random Access Memories", "Daft Punk", "24/96", "personal", 2),
        ("Currents", "Tame Impala", "24/48", "personal", 4),
    ]
    grid_rows = [
        H("R1", {"gap": 12}, [album_card(t, a, ar, sp, sc, sd, width=cw) for a, ar, sp, sc, sd in albums[:2]]),
        H("R2", {"gap": 12}, [album_card(t, a, ar, sp, sc, sd, width=cw) for a, ar, sp, sc, sd in albums[2:]]),
    ]
    body = V("Mobile Browse", {"width": MOB_W, "height": MOB_H, "gap": 16, "padding": [18, 16, 160, 16]}, [
        H("Mob Header", {"mainAlign": "spaceBetween", "crossAlign": "center"}, [
            brand_mark(t, size=32, sub="Web PWA Hi-Fi"),
            H("Acts", {"gap": 8}, [icon_btn(t, "light_mode" if t["mode"] == "dark" else "dark_mode", size=34)], sizing_h="hug"),
        ]),
        input_box(t, "Cari judul, artis, album...", icon="search", height=40),
        _scope_pills(t, "all"),
        *grid_rows,
    ])
    return _mobile_shell(t, f"W06 · Mobile — Jelajah & Mini Player ({suffix})", "jelajah", body, with_capsule=True, capsule_seed=0)


# ── W07 / W07-L / W08 · Mobile Main Player Click-Wheel (Transport & Utility) ─
def screen_web_now_mobile(t=DARK, wheel_mode="transport", suffix="Dark"):
    """Fullscreen non-scrollable Main Player (tall tactile DAP chassis filling nearly the entire mobile viewport)."""
    card_w = MOB_W - 24          # 366 px (12 px sleek outer screen frame)
    card_h = MOB_H - 28          # 816 px (nearly full 844 px screen)
    inner_w = card_w - 40        # 326 px content width

    topbar = H("Now Topbar", {"mainAlign": "spaceBetween", "crossAlign": "center", "width": inner_w}, [
        tactile_round(t, "chevron_left", size=38),
        T("ARCTIC MONKEYS · AM", "mono_xs", t["soft"], maxlines=1),
        icon_btn(t, "more_vert", size=36, subtle=True),
    ])

    art_well = F("Squircle Cover Well", {
        "width": 244, "height": 244, "sizingH": "fixed", "sizingV": "fixed",
        "cornerRadius": 28, "padding": 11, "fill": t["lowest"], "effects": recess_fx(t),
    }, [cover_art(0, 222, radius=19)])

    info = V("Track Info", {"gap": 5, "crossAlign": "center", "width": inner_w}, [
        T("I Wanna Be Yours", "display_md", t["ink"], width=inner_w, align="center"),
        T("Arctic Monkeys · 24/96 FLAC · Katalog Global", "label_sm", t["soft"], width=inner_w, align="center"),
    ])

    seek_w = inner_w - 12
    seek = V("Recessed Seek Groove", {"gap": 7, "width": seek_w}, [
        F("Track", {"width": seek_w, "height": 8, "sizingH": "fixed", "sizingV": "fixed",
                    "fill": t["lowest"], "cornerRadius": 999, "effects": recess_fx(t)}, [
            R("Fill", round(seek_w * 0.72), 8, t["accent"], 999),
        ]),
        H("Time", {"mainAlign": "spaceBetween"}, [
            T("02:43", "mono_xs", t["soft"]),
            T("03:08", "mono_xs", t["soft"]),
        ]),
    ])

    card = surface_card(t, "DAP Chassis", pad=[22, 20, 26, 20], gap=18, radius=34, width=card_w,
                        props={"height": card_h, "sizingV": "fixed", "crossAlign": "center", "mainAlign": "spaceBetween"},
                        children=[
                            topbar,
                            art_well,
                            info,
                            seek,
                            click_wheel(t, mode=wheel_mode, size=238, playing=True, fav_on=True, offline_on=True),
                        ])

    name = (
        f"W07 · Mobile — Main Player Click-Wheel ({suffix})"
        if wheel_mode == "transport" else
        f"W08 · Mobile — Main Player Aksi Cepat ({suffix})"
    )
    return F(name, {
        "width": MOB_W, "height": MOB_H, "sizingH": "fixed", "sizingV": "fixed",
        "fill": t["canvas"], "clip": True, "layout": "vertical",
        "padding": [14, 12, 14, 12], "crossAlign": "center", "mainAlign": "center",
    }, [card])


# ── W09 / W10 · Mobile Companion Queue & Lyrics (adopts uploaded_media_1_1797037123233.png) ─
def screen_web_companion_mobile(t=DARK, kind="queue"):
    topbar = H("Companion Head", {"mainAlign": "spaceBetween", "crossAlign": "center", "width": MOB_IN}, [
        tactile_round(t, "chevron_left", size=38),
        T("ARCTIC MONKEYS · AM", "mono_xs", t["soft"], maxlines=1),
        T("Hapus", "label_sm", t["soft"]) if kind == "queue" else R("Bal", 38, 10),
    ])

    hero = H("Companion Hero", {"gap": 24, "crossAlign": "center", "mainAlign": "center", "padding": [4, 0, 10, 0]}, [
        tactile_round(t, "favorite", size=44, active=True),
        F("Square Cover", {"width": 116, "height": 116, "sizingH": "fixed", "sizingV": "fixed",
                           "cornerRadius": 22, "padding": 8, "fill": t["lowest"], "effects": recess_fx(t)}, [
            cover_art(0, 100, radius=15),
        ]),
        tactile_round(t, "offline_pin", size=44, active=True),
    ], sizing_h="hug")

    if kind == "queue":
        items = [
            (1, "Do I Wanna Know?", "Arctic Monkeys", "4:32", False),
            (2, "R U Mine?", "Arctic Monkeys", "3:21", False),
            (3, "One for the Road", "Arctic Monkeys", "3:26", False),
            (4, "I Wanna Be Yours", "Arctic Monkeys · Sedang Diputar", "3:08", True),
            (5, "Arabella", "Arctic Monkeys", "3:27", False),
            (6, "Knee Socks", "Arctic Monkeys", "4:17", False),
        ]
        body = V("Queue Body", {"gap": 4, "width": MOB_IN}, [
            track_row_numbered(t, i, ti, ar, du, active=act, show_cover=False, compact=True)
            for i, ti, ar, du, act in items
        ])
    else:
        lines = [
            "Secrets I have held in my heart",
            "Are harder to hide than I thought",
            "Maybe I just wanna be yours",
            "I wanna be yours, wanna be yours",
            "Wanna be yours...",
        ]
        body = V("Lyrics Body", {"gap": 10, "width": MOB_IN, "padding": [6, 8, 6, 8]}, [
            F(f"Lyric/{i}", {
                "padding": [8, 12, 8, 12], "cornerRadius": 12,
                "fill": t["accent_15"] if i == 3 else "#00000000", "sizingH": "fill",
            }, [T(ln, "headline_md" if i == 3 else "title_md", t["ink"] if i == 3 else t["soft"], fill_w=True)])
            for i, ln in enumerate(lines)
        ])

    mini_bar = H("Companion Mini Bar", {
        "width": MOB_IN, "sizingH": "fixed", "mainAlign": "spaceBetween", "crossAlign": "center",
        "gap": 10, "padding": [8, 10, 8, 8], "fill": t["low"], "cornerRadius": 18,
        "stroke": t["border"], "strokeWeight": 1, "effects": extrude_fx(t),
    }, [
        H("Track", {"gap": 10, "crossAlign": "center"}, [
            cover_art(0, 40, radius=10),
            T("I Wanna Be Yours", "label_lg", t["ink"], maxlines=1, fill_w=True),
        ]),
        H("Switch+Play", {"gap": 4, "crossAlign": "center"}, [
            icon_btn(t, "lyrics" if kind == "queue" else "queue_music", size=38, subtle=True),
            icon_btn(t, "pause", size=38, subtle=True),
        ], sizing_h="hug"),
    ])

    title = "W09 · Mobile — Companion Antrean" if kind == "queue" else "W10 · Mobile — Companion Lirik Sinkron"
    return F(title, {
        "width": MOB_W, "height": MOB_H, "sizingH": "fixed", "sizingV": "fixed",
        "fill": t["canvas"], "clip": True, "layout": "vertical", "gap": 14,
        "padding": [16, 16, 16, 16], "crossAlign": "center", "mainAlign": "spaceBetween",
    }, [topbar, hero, body, mini_bar])


def build_web_screens():
    return [
        screen_web_browse_desktop(DARK, "Dark"),
        screen_web_browse_desktop(LIGHT, "Light Sage"),
        screen_web_main_player_desktop(DARK, tab="queue", suffix="Dark"),
        screen_web_main_player_desktop(LIGHT, tab="lyrics", suffix="Light Sage"),
        screen_web_album_desktop(DARK),
        screen_web_collections_desktop(DARK),
        screen_web_vault_desktop(DARK),
        screen_web_browse_mobile(DARK, "Dark"),
        screen_web_browse_mobile(LIGHT, "Light Sage"),
        screen_web_now_mobile(DARK, "transport", "Dark"),
        screen_web_now_mobile(LIGHT, "transport", "Light Sage"),
        screen_web_now_mobile(DARK, "utility", "Dark"),
        screen_web_companion_mobile(DARK, "queue"),
        screen_web_companion_mobile(DARK, "lyrics"),
    ]
