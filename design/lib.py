"""BD Addon — design tokens, node helpers and atoms (FigCraft, Liquid Glass dark)."""
import json, os

HERE = os.path.dirname(os.path.abspath(__file__))
ICONS = json.load(open(os.path.join(HERE, "icons24.json")))

# ── palette ────────────────────────────────────────────────────────────────
BG          = "#050507"
SURF        = "#08090D"
GLASS_FILL  = "#FFFFFF0B"
GLASS_STROKE= "#FFFFFF17"
INK         = "#F5F5F7"
INK_SOFT    = "#B4B4BC"
ACCENT      = "#FF2D55"
PRIMARY     = "#D81139"
SUCCESS     = "#22C55E"
SUCCESS_C   = "#14532D"
ON_SUCCESS  = "#DCFCE7"
WARNING     = "#F59E0B"
WARNING_C   = "#78350F"
ON_WARNING  = "#FEF3C7"
ERROR       = "#FF6B7B"
ERROR_C     = "#5C0A18"
ON_ERROR    = "#FFDAD8"
TERT        = "#60A5FA"
TERT_C      = "#1E3A8A"
C_LOWEST    = "#0C0D12"
C_LOW       = "#12141C"
C_BASE      = "#181A24"
C_HIGH      = "#202330"
C_HIGHEST   = "#2A2E3D"
OUTLINE_V   = "#2C2E38"
OUTLINE     = "#7E7E8A"
VERSION     = "v1.0.0"
WHITE       = "#FFFFFF"

# translucent variants used by the stitch markup (bg-*/90, /80, /60 …)
C_LOW_90    = "#12141CE6"
C_LOW_80    = "#12141CCC"
C_LOWEST_80 = "#0C0D12CC"
C_LOWEST_75 = "#0C0D12BF"
C_LOWEST_90 = "#0C0D12E6"
C_LOWEST_60 = "#0C0D1299"
C_HIGH_95   = "#202330F2"
OUTLINE_V_80= "#2C2E38CC"
OUTLINE_V_60= "#2C2E3899"
INK_SOFT_60 = "#B4B4BC99"
ACCENT_15   = "#FF2D5526"
ACCENT_30   = "#FF2D554D"
ACCENT_45   = "#FF2D5573"
ACCENT_55   = "#FF2D558C"
ACCENT_80   = "#FF2D55CC"
TERT_30     = "#60A5FA4D"
TERT_40     = "#1E3A8A66"
ERROR_30    = "#FF6B7B4D"
ERROR_40    = "#FF6B7B66"

DISP = "Alata"
UI   = "Instrument Sans"
MONO = "Spline Sans Mono"

# ── type scale (name → family, size, line-height, weight, letter-spacing) ──
TS = {
    "display_lg":  (DISP, 40, 46, 400, -0.5),
    "display_md":  (DISP, 28, 34, 400, -0.25),
    "headline_lg": (DISP, 28, 34, 400, -0.25),
    "headline_md": (DISP, 22, 28, 400, -0.15),
    "title_lg":    (UI, 18, 24, 600, -0.1),
    "title_md":    (UI, 15, 20, 600, 0),
    "body_lg":     (UI, 15, 22, 400, 0),
    "body_md":     (UI, 14, 20, 400, 0),
    "label_lg":    (UI, 14, 18, 600, 0),
    "label_sm":    (UI, 12, 16, 500, 0.1),
    "mono_md":     (MONO, 13, 18, 500, 0),
    "mono_sm":     (MONO, 12, 16, 400, 0),
}

# ── geometry ───────────────────────────────────────────────────────────────
PAGE_W   = 1440
CONTENT  = 1240
PAD_X    = (PAGE_W - CONTENT) // 2
COL      = {7: 713, 5: 503}          # 12-col grid, 24 gutter, 1240 wide
KPI_W    = 397                        # (1240 - 2*24) / 3
MOB_W    = 390
MOB_IN   = MOB_W - 32                 # 16px page margins


# ── effects ────────────────────────────────────────────────────────────────
def glow_effects():
    return [
        {"type": "innerShadow", "color": "#FFFFFF2E", "offset": [0, 1], "radius": 0,
         "spread": 0, "visible": True},
        {"type": "dropShadow", "color": "#00000080", "offset": [0, 20], "radius": 50,
         "spread": 0, "visible": True},
    ]


def accent_glow():
    return [
        {"type": "innerShadow", "color": "#FFFFFF59", "offset": [0, 1], "radius": 0,
         "spread": 0, "visible": True},
        {"type": "dropShadow", "color": "#FF2D5552", "offset": [0, 8], "radius": 24,
         "spread": 0, "visible": True},
    ]


# ── node helpers ───────────────────────────────────────────────────────────
def F(name, props=None, children=None):
    p = dict(props or {})
    p.setdefault("fill", "#00000000")          # frames default to white otherwise
    node = {"type": "frame", "name": name}
    if p:
        node["props"] = p
    if children is not None:
        node["children"] = [c for c in children if c]
    return node


def C(name, props=None, children=None):
    p = dict(props or {})
    p.setdefault("fill", "#00000000")
    node = {"type": "component", "name": name}
    if p:
        node["props"] = p
    if children is not None:
        node["children"] = [c for c in children if c]
    return node


def R(name, w, h, color=None, radius=None, props=None):
    p = dict(props or {})
    if color:
        p["fill"] = color
    if radius is not None:
        p["cornerRadius"] = radius
    p.setdefault("width", w)
    p.setdefault("height", h)
    return {"type": "rectangle", "name": name, "width": w, "height": h, "props": p}


def E(name, w, h, color, props=None):
    p = dict(props or {})
    p["fill"] = color
    return {"type": "ellipse", "name": name, "width": w, "height": h, "props": p}


def ICON(name, size, color, filled=False):
    key = name + ("__fill" if filled and (name + "__fill") in ICONS else "")
    ic = ICONS.get(key) or ICONS[name]
    # paths live on a 24-unit grid; FigCraft scales the ink bbox, so keep the ratio
    w = round(size * ic["w"] / 24.0, 2)
    h = round(size * ic["h"] / 24.0, 2)
    return {"type": "vector", "name": "icon/" + name, "path": ic["d"],
            "width": w, "height": h, "props": {"fill": color}}


def T(text, style="body_md", color=INK, width=None, name=None, align=None,
      sizing=None, opacity=None, maxlines=None, fill_w=False, **extra):
    fam, size, lh, weight, ls = TS[style]
    p = {"fontFamily": fam, "fontSize": size, "lineHeight": lh, "fontWeight": weight,
         "fill": color}
    if ls:
        p["letterSpacing"] = ls
    if align:
        p["textAlign"] = align
    if opacity is not None:
        p["opacity"] = opacity
    if maxlines:
        p["maxLines"] = maxlines
    p.update(extra)
    if width or fill_w:
        p["sizingH"] = "fixed" if width else "fill"
        p["sizingV"] = "hug"
        p["textAutoResize"] = "height"
        node = {"type": "text", "text": text, "props": p, "name": name or text[:40]}
        if width:
            node["width"] = width
    else:
        p["sizingH"] = "hug"
        p["sizingV"] = "hug"
        node = {"type": "text", "text": text, "props": p, "name": name or text[:40]}
    return node


def SPACER(name, w=None, h=None, props=None):
    """Invisible spring inside an auto layout."""
    p = dict(props or {})
    if w:
        p["width"] = w
    if h:
        p["height"] = h
    p["sizingH"] = "fill" if not w else "fixed"
    p["sizingV"] = "fill" if not h else "fixed"
    return {"type": "frame", "name": name, "props": p}


def H(name, props=None, children=None, gap=None, pad=None, fill=None, radius=None,
      main=None, cross=None, sizing_h="fill", sizing_v="hug"):
    p = {"layout": "horizontal", "sizingH": sizing_h, "sizingV": sizing_v}
    if gap is not None:
        p["gap"] = gap
    if pad is not None:
        p["padding"] = pad if isinstance(pad, list) else [pad] * 4
    if fill:
        p["fill"] = fill
    if radius is not None:
        p["cornerRadius"] = radius
    if main:
        p["mainAlign"] = main
    if cross:
        p["crossAlign"] = cross
    p.update(props or {})
    if "width" in (props or {}):
        p.setdefault("sizingH", "fixed")
        p["sizingH"] = "fixed"
    return F(name, p, children)


def V(name, props=None, children=None, gap=None, pad=None, fill=None, radius=None,
      main=None, cross=None, sizing_h="fill", sizing_v="hug", width=None):
    p = {"layout": "vertical", "sizingH": sizing_h, "sizingV": sizing_v}
    if gap is not None:
        p["gap"] = gap
    if pad is not None:
        p["padding"] = pad if isinstance(pad, list) else [pad] * 4
    if fill:
        p["fill"] = fill
    if radius is not None:
        p["cornerRadius"] = radius
    if main:
        p["mainAlign"] = main
    if cross:
        p["crossAlign"] = cross
    if width:
        p["width"] = width
        p["sizingH"] = "fixed"
    p.update(props or {})
    if "width" in (props or {}):
        p["sizingH"] = "fixed"
    return F(name, p, children)


# ── atoms ──────────────────────────────────────────────────────────────────
def glass(name, width, pad=24, gap=16, radius=26, props=None, children=None,
          sizing_h="fixed", fill=GLASS_FILL):
    p = {"fill": fill, "stroke": GLASS_STROKE, "strokeWeight": 1.5,
         "strokeAlign": "inside", "cornerRadius": radius, "layout": "vertical",
         "padding": pad if isinstance(pad, list) else [pad] * 4, "gap": gap,
         "sizingH": sizing_h, "sizingV": "hug", "effects": glow_effects()}
    if sizing_h == "fixed":
        p["width"] = width
    p.update(props or {})
    return F(name, p, children)


def badge(label, kind="success", size="md"):
    bg, fg, dot = {
        "success": (SUCCESS_C, ON_SUCCESS, SUCCESS),
        "warning": (WARNING_C, ON_WARNING, WARNING),
        "error":   (ERROR_C, ON_ERROR, ERROR),
        "neutral": (C_HIGH, INK, INK_SOFT),
    }[kind]
    if size == "sm":
        return H("Badge/" + kind, {"gap": 4, "padding": [2, 8, 2, 8], "fill": bg,
                                   "cornerRadius": 999, "crossAlign": "center"},
                 [E("dot", 6, 6, dot), T(label, "label_sm", fg)], sizing_h="hug")
    return H("Badge/" + kind, {"gap": 6, "padding": [4, 10, 4, 10], "fill": bg,
                               "cornerRadius": 999, "crossAlign": "center"},
             [E("dot", 6, 6, dot), T(label, "label_sm", fg)], sizing_h="hug")


def button_primary(label, icon="key", pad=(12, 24)):
    return H("Button/Primary", {"gap": 8, "padding": [pad[0], pad[1], pad[0], pad[1]],
                                "fill": PRIMARY, "cornerRadius": 999,
                                "crossAlign": "center", "effects": accent_glow()},
             [ICON(icon, 15, WHITE), T(label, "label_lg", WHITE)], sizing_h="hug")


def button_secondary(label, icon=None, pad=(10, 24)):
    kids = []
    if icon:
        kids.append(ICON(icon, 15, INK))
    kids.append(T(label, "label_lg", INK))
    return H("Button/Secondary", {"gap": 8, "padding": [pad[0], pad[1], pad[0], pad[1]],
                                  "fill": C_HIGH, "cornerRadius": 999,
                                  "stroke": OUTLINE_V, "strokeWeight": 1,
                                  "strokeAlign": "inside", "crossAlign": "center"},
             kids, sizing_h="hug")


def button_destructive(label, pad=(10, 24)):
    return H("Button/Destructive", {"gap": 8, "padding": [pad[0], pad[1], pad[0], pad[1]],
                                    "fill": ERROR_C, "cornerRadius": 999,
                                    "stroke": ERROR_30, "strokeWeight": 1,
                                    "strokeAlign": "inside", "crossAlign": "center"},
             [T(label, "label_lg", ON_ERROR)], sizing_h="hug")


def button_ghost(label, icon="analytics"):
    return H("Button/Ghost Glass", {"gap": 4, "padding": [10, 16, 10, 16],
                                    "fill": GLASS_FILL, "cornerRadius": 999,
                                    "stroke": GLASS_STROKE, "strokeWeight": 1.5,
                                    "strokeAlign": "inside", "crossAlign": "center",
                                    "effects": glow_effects()},
             [ICON(icon, 15, ACCENT), T(label, "label_lg", INK)], sizing_h="hug")


def icon_button(icon, size=32, bg=C_HIGH, fg=INK, icon_size=15):
    return F("Icon Button", {"layout": "horizontal", "mainAlign": "center",
                             "crossAlign": "center", "width": size, "height": size,
                             "sizingH": "fixed", "sizingV": "fixed",
                             "fill": bg, "cornerRadius": 999},
             [ICON(icon, icon_size, fg)])


def icon_tile(icon, size=44, bg=ACCENT_15, fg=ACCENT, stroke=ACCENT_30, icon_size=18,
              radius=18):
    p = {"layout": "horizontal", "mainAlign": "center", "crossAlign": "center",
         "width": size, "height": size, "sizingH": "fixed", "sizingV": "fixed",
         "fill": bg, "cornerRadius": radius}
    if stroke:
        p["stroke"] = stroke
        p["strokeWeight"] = 1
        p["strokeAlign"] = "inside"
    return F("Icon Tile", p, [ICON(icon, icon_size, fg)])


def field_label(text):
    return T(text, "label_lg", INK)


def input_box(text, icon=None, mono=False, w=None, placeholder_color=INK_SOFT_60,
              height=44):
    kids = []
    p = {"layout": "horizontal", "crossAlign": "center", "gap": 8, "height": height,
         "sizingV": "fixed", "fill": C_LOW_90, "cornerRadius": 12,
         "stroke": OUTLINE_V, "strokeWeight": 1, "strokeAlign": "inside"}
    if w:
        p["width"] = w
        p["sizingH"] = "fixed"
    else:
        p["sizingH"] = "fill"
    if icon:
        p["padding"] = [0, 12, 0, 12]
        kids.append(ICON(icon, 15, INK_SOFT))
    else:
        p["padding"] = [0, 14, 0, 14]
    kids.append(T(text, "mono_md" if mono else "body_md",
                  INK if not placeholder_color else placeholder_color))
    return F("Input", p, kids)


def select_box(text, w=None, height=44):
    p = {"layout": "horizontal", "mainAlign": "spaceBetween", "crossAlign": "center",
         "height": height, "sizingV": "fixed", "fill": C_LOW_90, "cornerRadius": 12,
         "stroke": OUTLINE_V, "strokeWeight": 1, "strokeAlign": "inside",
         "padding": [0, 12, 0, 14]}
    if w:
        p["width"] = w
        p["sizingH"] = "fixed"
    else:
        p["sizingH"] = "fill"
    return F("Select", p, [T(text, "body_md", INK), ICON("expand_more", 15, INK_SOFT)])


def readonly_box(value, hint=None, icon="shield_lock", height=44):
    """Locked field: shows a value the user cannot change (fixed key lifetime)."""
    p = {"layout": "horizontal", "mainAlign": "spaceBetween", "crossAlign": "center",
         "gap": 8, "height": height, "sizingV": "fixed", "sizingH": "fill",
         "fill": C_LOWEST_80, "cornerRadius": 12, "stroke": OUTLINE_V_60,
         "strokeWeight": 1, "strokeAlign": "inside", "padding": [0, 14, 0, 14]}
    left = H("Readonly Value", {"gap": 8, "crossAlign": "center", "sizingH": "hug"}, [
        ICON(icon, 15, INK_SOFT), T(value, "body_md", INK_SOFT),
    ], sizing_h="hug")
    kids = [left]
    if hint:
        kids.append(T(hint, "label_sm", OUTLINE))
    return F("Input / Read-only", p, kids)


def switch(on=False, w=52, h=30, color=ACCENT):
    """Toggle pill; `on` fills with the accent and puts the knob on the right."""
    knob = 22
    p = {"layout": "horizontal", "mainAlign": "max" if on else "min",
         "crossAlign": "center", "width": w, "height": h, "sizingH": "fixed",
         "sizingV": "fixed", "cornerRadius": 999, "padding": 4,
         "fill": color if on else C_HIGH}
    if not on:
        p["stroke"] = OUTLINE_V
        p["strokeWeight"] = 1
        p["strokeAlign"] = "inside"
    return F("Switch", p, [E("Knob", knob, knob, WHITE if on else INK_SOFT)])


def password_box(value="••••••••••••", hint=None, w=None, height=44, icon="shield_lock",
                 muted=False):
    """Password field with a show/hide affordance (no reveal toggle glyph needed)."""
    p = {"layout": "horizontal", "mainAlign": "spaceBetween", "crossAlign": "center",
         "gap": 8, "height": height, "sizingV": "fixed", "fill": C_LOW_90,
         "cornerRadius": 12, "stroke": OUTLINE_V, "strokeWeight": 1,
         "strokeAlign": "inside", "padding": [0, 14, 0, 14]}
    if w:
        p["width"] = w
        p["sizingH"] = "fixed"
    else:
        p["sizingH"] = "fill"
    kids = [H("Password Value", {"gap": 8, "crossAlign": "center", "sizingH": "hug"}, [
        ICON(icon, 15, INK_SOFT),
        T(value, "mono_md" if not muted else "body_md",
          INK_SOFT if muted else INK),
    ], sizing_h="hug"), ICON("visibility", 15, INK_SOFT)]
    return F("Input / Password", p, kids)


def progress(track_w, ratio, color, h=8):
    return F("Progress Track", {"width": track_w, "height": h, "sizingH": "fixed",
                                "sizingV": "fixed", "fill": C_HIGH,
                                "cornerRadius": 999, "clip": True},
             [R("Progress Fill", round(track_w * ratio), h, color, 999)])


def divider(name="Divider", color=OUTLINE_V_60):
    return R(name, 1, 1, color, 0, props={"sizingH": "fill", "height": 1})


def alert(text, kind="error", width=None):
    """Inline alert row (login failure, budget spent, …)."""
    bg, fg, stroke, icon = {
        "error":   (ERROR_C, ON_ERROR, ERROR_30, "error"),
        "warning": (WARNING_C, ON_WARNING, "#F59E0B4D", "warning"),
        "success": (SUCCESS_C, ON_SUCCESS, "#22C55E4D", "check_circle"),
        "info":    (TERT_C, "#DBEAFE", TERT_30, "monitoring"),
    }[kind]
    p = {"layout": "horizontal", "gap": 8, "padding": [10, 12, 10, 12],
         "fill": bg, "cornerRadius": 12, "stroke": stroke, "strokeWeight": 1,
         "strokeAlign": "inside", "crossAlign": "center", "sizingH": "fill",
         "sizingV": "hug"}
    if width:
        p["width"] = width
        p["sizingH"] = "fixed"
    return F("Alert / " + kind, p, [
        ICON(icon, 15, fg),
        T(text, "label_sm", fg, fill_w=True),
    ])


def meter(label, value, ratio, color, width, h=6):
    """Label + value + thin bar — the usage meter used across the console."""
    return V("Meter", {"gap": 4, "width": width, "sizingH": "fixed"}, [
        H("Meter Head", {"mainAlign": "spaceBetween", "gap": 8}, [
            T(label, "label_sm", INK_SOFT),
            T(value, "mono_sm", INK),
        ]),
        progress(width, ratio, color, h=h),
    ])


def link(text, color=INK_SOFT):
    return T(text, "label_sm", color)


# ── chrome ─────────────────────────────────────────────────────────────────
def brand_mark(size=36, icon_size=18, label_style="title_lg"):
    return H("Brand", {"gap": 8, "crossAlign": "center"}, [
        F("Brand Mark", {"layout": "horizontal", "mainAlign": "center",
                         "crossAlign": "center", "width": size, "height": size,
                         "sizingH": "fixed", "sizingV": "fixed", "fill": ACCENT,
                         "cornerRadius": 8, "effects": accent_glow()},
          [ICON("graphic_eq", icon_size, WHITE, filled=True)]),
        T("BD Addon", label_style, INK),
    ], sizing_h="hug")


def nav_pill(active, compact=False):
    items = []
    for key, label, icon in [("portal", "Beranda", "home"),
                             ("admin", "Admin Panel", "admin_panel_settings")]:
        on = key == active
        p = {"gap": 4, "padding": [6, 16, 6, 16], "cornerRadius": 999,
             "crossAlign": "center"}
        if on:
            p["fill"] = C_HIGHEST
            p["effects"] = [{"type": "dropShadow", "color": "#00000059",
                             "offset": [0, 1], "radius": 2, "spread": 0,
                             "visible": True}]
        items.append(H("Nav Item/" + key, p, [
            ICON(icon, 15, ACCENT if on else INK_SOFT, filled=on),
            T(label, "label_lg", INK if on else INK_SOFT),
        ], sizing_h="hug"))
    return H("Segmented Nav", {"gap": 0, "padding": [4, 4, 4, 4], "fill": C_LOW_80,
                               "cornerRadius": 999, "stroke": OUTLINE_V_80,
                               "strokeWeight": 1, "strokeAlign": "inside"},
             items, sizing_h="hug")


def env_pill(label=None):
    label = label or f"Addon API {VERSION}"
    return H("Env Pill", {"gap": 4, "padding": [6, 12, 6, 12], "fill": C_LOW_80,
                          "cornerRadius": 999, "stroke": OUTLINE_V_80,
                          "strokeWeight": 1, "strokeAlign": "inside",
                          "crossAlign": "center"},
             [E("dot", 8, 8, SUCCESS), T(label, "label_sm", INK_SOFT)],
             sizing_h="hug")


def logout_pill(compact=False):
    kids = [ICON("logout", 13, INK_SOFT)]
    if not compact:
        kids.append(T("Keluar", "label_sm", INK_SOFT))
    return H("Logout", {
        "gap": 4, "padding": [6, 10, 6, 10] if compact else [6, 12, 6, 12],
        "fill": C_LOW_80, "cornerRadius": 999, "stroke": OUTLINE_V_80,
        "strokeWeight": 1, "strokeAlign": "inside", "crossAlign": "center",
    }, kids, sizing_h="hug")


def header_desktop(active="portal"):
    right = env_pill()
    if active == "admin":
        right = H("Header Right", {"gap": 8, "crossAlign": "center",
                                   "sizingH": "hug"}, [env_pill(), logout_pill()],
                  sizing_h="hug")
    return H("Header / Glass Pill", {
        "mainAlign": "spaceBetween", "crossAlign": "center", "gap": 16,
        "padding": [10, 24, 10, 24], "fill": GLASS_FILL, "cornerRadius": 999,
        "stroke": GLASS_STROKE, "strokeWeight": 1.5, "strokeAlign": "inside",
        "effects": glow_effects(),
    }, [brand_mark(), nav_pill(active), right])


def header_mobile(show_logout=False):
    right = H("Env Pill", {"gap": 6, "padding": [4, 10, 4, 10], "fill": C_LOW_80,
                           "cornerRadius": 999, "stroke": OUTLINE_V_80,
                           "strokeWeight": 1, "strokeAlign": "inside",
                           "crossAlign": "center"},
              [E("dot", 6, 6, SUCCESS), T(f"API {VERSION}", "label_sm", INK_SOFT)],
              sizing_h="hug")
    if show_logout:
        right = H("Header Right", {"gap": 6, "crossAlign": "center",
                                   "sizingH": "hug"}, [right, logout_pill(True)],
                  sizing_h="hug")
    return H("Header / Mobile", {
        "mainAlign": "spaceBetween", "crossAlign": "center", "gap": 8,
        "padding": [8, 16, 8, 16], "fill": GLASS_FILL, "cornerRadius": 999,
        "stroke": GLASS_STROKE, "strokeWeight": 1.5, "strokeAlign": "inside",
        "effects": glow_effects(),
    }, [brand_mark(32, 16, "title_md"), right])


def dock_mobile(active="portal", width=MOB_IN):
    items = []
    for key, label, icon in [("portal", "Beranda", "home"), ("admin", "Admin", "admin_panel_settings")]:
        on = key == active
        p = {"gap": 6, "padding": [10, 0, 10, 0], "cornerRadius": 999,
             "mainAlign": "center", "crossAlign": "center", "sizingH": "fill"}
        if on:
            p["fill"] = C_HIGHEST
        items.append(H("Dock Item/" + key, p,
                       [ICON(icon, 15, ACCENT if on else INK_SOFT, filled=on),
                        T(label, "label_lg", INK if on else INK_SOFT)]))
    return H("Dock / Floating", {
        "gap": 4, "padding": [6, 6, 6, 6], "width": width, "fill": C_LOW_90,
        "cornerRadius": 999, "stroke": GLASS_STROKE, "strokeWeight": 1.5,
        "strokeAlign": "inside", "effects": glow_effects(), "sizingH": "fixed",
    }, items)


def page_footer(desktop=True):
    pad = [20, 0, 24, 0] if desktop else [16, 0, 16, 0]
    return V("Footer", {"gap": 0}, [
        divider("Footer Rule"),
        H("Footer Row", {"mainAlign": "spaceBetween", "crossAlign": "center",
                         "padding": pad, "gap": 8},
          [T("BD Addon · BitChord Desktop Console", "label_sm", INK_SOFT),
           T("Uptime API 99.98%", "label_sm", INK_SOFT)]),
    ])


def _glow(name, size, color, x, y):
    return F(name, {"absolute": True, "width": size, "height": size,
                    "sizingH": "fixed", "sizingV": "fixed", "clip": False,
                    "x": x, "y": y},
             [E("Blur Orb", size, size, color,
                {"effects": [{"type": "layerBlur", "radius": 140,
                              "visible": True}]})])


def ambient_glows(w, h, mobile=False):
    if mobile:
        return [
            _glow("Glow / Crimson", 288, "#FF2D5526", -64, -96),
            _glow("Glow / Silver", 256, "#F5F5F70D", w - 176, 420),
            _glow("Glow / Crimson Soft", 320, "#FF2D551A", -80, h - 520),
        ]
    return [
        _glow("Glow / Crimson", 640, "#FF2D5526", -120, -160),
        _glow("Glow / Silver", 540, "#F5F5F70D", w - 620, 340),
        _glow("Glow / Crimson Soft", 580, "#FF2D551A", 200, h - 420),
    ]