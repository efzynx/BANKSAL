"""BANKSAL v2 — Dual-theme design system tokens, icons, vector art & components for FigCraft."""
import json
import math
import os
import re

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.dirname(HERE)


def _load_icons():
    base = json.load(open(os.path.join(HERE, "icons24.json")))
    ts_path = os.path.join(ROOT, "frontend", "src", "lib", "icons.ts")
    if os.path.exists(ts_path):
        src = open(ts_path).read()
        m = re.search(r"=\s*(\{.*\})\s*;", src, re.S)
        if m:
            base.update(json.loads(m.group(1)))
    return base


ICONS = _load_icons()

# ── Dual Themes (BANKSAL v2 Tactile Retro-Modern Hi-Fi) ─────────────────────
DARK = {
    "name": "Dark Matte Warm Hi-Fi",
    "mode": "dark",
    "canvas": "#0C0C0E",
    "surface": "#131317",
    "lowest": "#0F0F13",
    "low": "#15151A",
    "base": "#1B1A20",
    "high": "#23222A",
    "highest": "#2D2B35",
    "ink": "#F6F1EA",
    "soft": "#A9A196",
    "placeholder": "#7A736A",
    "accent": "#E0A75E",
    "primary": "#D89B4D",
    "on_primary": "#141009",
    "vault": "#7CD4B7",
    "vault_soft": "#7CD4B721",
    "vault_stroke": "#7CD4B752",
    "accent_15": "#E0A75E24",
    "accent_30": "#E0A75E47",
    "accent_45": "#E0A75E73",
    "border": "#FFF5E814",
    "border_solid": "#2A2831",
    "border_soft": "#FFF5E80F",
    "glass": "#FFF8EE0A",
    "glass_strong": "#16151BEB",
    "success": "#4ADE80",
    "success_c": "#143A27",
    "on_success": "#DCFCE7",
    "warning": "#F5B942",
    "warning_c": "#4A310C",
    "on_warning": "#FEF3C7",
    "error": "#F87171",
    "error_c": "#4B151E",
    "on_error": "#FEE2E2",
    "info": "#7EB8DA",
    "info_c": "#182F45",
    "on_info": "#DBEAFE",
    "raise_shadow": "#0000008C",
    "raise_hi": "#FFF8EC0A",
    "recess_shadow": "#000000A6",
    "recess_hi": "#FFF8EC0A",
    "card_shadow": "#00000085",
    "accent_glow": "#E0A75E47",
    "vinyl_rim": "#1F1E25",
    "vinyl_disc": "#121216",
    "vinyl_groove": "#2A2832",
    "arm_metal": "#CFC7BC",
    "arm_dark": "#403C45",
    "scrim": "#08080AC2",
}

LIGHT = {
    "name": "Light Retro Sage/Silver",
    "mode": "light",
    "canvas": "#D7E0DC",
    "surface": "#DFE7E3",
    "lowest": "#CDD7D2",
    "low": "#D9E2DE",
    "base": "#E2E9E6",
    "high": "#EBF1EE",
    "highest": "#F4F8F6",
    "ink": "#242A28",
    "soft": "#4F5A56",
    "placeholder": "#67736E",
    "accent": "#A16622",
    "primary": "#9A5F1D",
    "on_primary": "#FCFAF6",
    "vault": "#1D7A5E",
    "vault_soft": "#1D7A5E24",
    "vault_stroke": "#1D7A5E4D",
    "accent_15": "#A1662224",
    "accent_30": "#A1662247",
    "accent_45": "#A166226B",
    "border": "#242A281C",
    "border_solid": "#BCC8C2",
    "border_soft": "#242A2814",
    "glass": "#FFFFFF8F",
    "glass_strong": "#E2E9E6F0",
    "success": "#1C7C54",
    "success_c": "#C7E8D8",
    "on_success": "#124731",
    "warning": "#B4690E",
    "warning_c": "#F2DFC1",
    "on_warning": "#5B3304",
    "error": "#B93848",
    "error_c": "#F1CFD4",
    "on_error": "#6C1622",
    "info": "#2E689C",
    "info_c": "#CDE0EE",
    "on_info": "#193F63",
    "raise_shadow": "#84928C6B",
    "raise_hi": "#FFFFFFD1",
    "recess_shadow": "#84928C75",
    "recess_hi": "#FFFFFFC7",
    "card_shadow": "#7E8C8657",
    "accent_glow": "#9A5F1D52",
    "vinyl_rim": "#CBD5D0",
    "vinyl_disc": "#E7ECE9",
    "vinyl_groove": "#BAC5C0",
    "arm_metal": "#4A524E",
    "arm_dark": "#242A28",
    "scrim": "#242A2875",
}

DISP = "Alata"
UI = "Instrument Sans"
MONO = "Spline Sans Mono"

TS = {
    "display_monument": (UI, 102, 94, 700, -2.5),
    "display_hero":     (DISP, 46, 52, 400, -0.5),
    "display_lg":       (DISP, 32, 38, 400, -0.35),
    "display_md":   (DISP, 24, 30, 400, -0.2),
    "headline_md":  (DISP, 20, 26, 400, -0.1),
    "title_lg":     (UI, 18, 24, 600, -0.1),
    "title_md":     (UI, 15, 20, 600, 0),
    "body_lg":      (UI, 15, 22, 400, 0),
    "body_md":      (UI, 14, 20, 400, 0),
    "label_lg":     (UI, 14, 18, 600, 0),
    "label_sm":     (UI, 12, 16, 600, 0.1),
    "caption":      (UI, 11, 14, 500, 0.2),
    "mono_md":      (MONO, 13, 18, 500, 0),
    "mono_sm":      (MONO, 12, 16, 500, 0),
    "mono_xs":      (MONO, 11, 14, 500, 0.3),
}

DESK_W = 1440
DESK_H = 900
RAIL_W = 72
MOB_W = 390
MOB_H = 844
MOB_IN = MOB_W - 32
PAGE_BG = "#08080A"


# ── tactile effect presets ───────────────────────────────────────────────────
def extrude_fx(t):
    return [
        {"type": "dropShadow", "color": t["raise_shadow"], "offset": [6, 6], "radius": 16, "spread": 0, "visible": True},
        {"type": "innerShadow", "color": t["raise_hi"], "offset": [0, 1], "radius": 0, "spread": 0, "visible": True},
    ]


def recess_fx(t):
    return [
        {"type": "innerShadow", "color": t["recess_shadow"], "offset": [4, 4], "radius": 10, "spread": 0, "visible": True},
        {"type": "innerShadow", "color": t["recess_hi"], "offset": [-2, -2], "radius": 6, "spread": 0, "visible": True},
    ]


def card_fx(t):
    return [
        {"type": "dropShadow", "color": t["card_shadow"], "offset": [0, 18], "radius": 44, "spread": 0, "visible": True},
        {"type": "innerShadow", "color": t["raise_hi"], "offset": [0, 1], "radius": 0, "spread": 0, "visible": True},
    ]


def accent_fx(t):
    return [
        {"type": "dropShadow", "color": t["accent_glow"], "offset": [0, 8], "radius": 22, "spread": 0, "visible": True},
        {"type": "innerShadow", "color": "#FFFFFF40", "offset": [0, 1], "radius": 0, "spread": 0, "visible": True},
    ]


# ── primitive node builders ──────────────────────────────────────────────────
def F(name, props=None, children=None):
    p = dict(props or {})
    p.setdefault("fill", "#00000000")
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


def R(name, w, h, color=None, radius=0, props=None):
    p = dict(props or {})
    if color:
        p["fill"] = color
    else:
        p.setdefault("fill", "#00000000")
    if radius:
        p["cornerRadius"] = radius
    return {"type": "rectangle", "name": name, "width": w, "height": h, "props": p}


def E(name, w, h, color=None, props=None):
    p = dict(props or {})
    if color:
        p["fill"] = color
    else:
        p.setdefault("fill", "#00000000")
    return {"type": "ellipse", "name": name, "width": w, "height": h, "props": p}


def ICON(name, size, color, filled=False):
    key = name + ("__fill" if filled and (name + "__fill") in ICONS else "")
    ic = ICONS.get(key) or ICONS.get(name) or ICONS["music_note"]
    w = round(max(1.0, size * ic["w"] / 24.0), 2)
    h = round(max(1.0, size * ic["h"] / 24.0), 2)
    return {
        "type": "vector",
        "name": f"icon/{name}",
        "path": ic["d"],
        "width": w,
        "height": h,
        "props": {"fill": color},
    }


def T(text, style="body_md", color="#F6F1EA", width=None, name=None, align=None,
      fill_w=False, maxlines=None, opacity=None, **extra):
    fam, size, lh, weight, ls = TS[style]
    p = {"fontFamily": fam, "fontSize": size, "lineHeight": lh, "fontWeight": weight, "fill": color}
    if ls:
        p["letterSpacing"] = ls
    if align:
        p["textAlign"] = align
    if maxlines:
        p["maxLines"] = maxlines
    if opacity is not None:
        p["opacity"] = opacity
    p.update(extra)
    node = {"type": "text", "text": text, "props": p, "name": name or text[:36]}
    if width or fill_w:
        p["sizingH"] = "fixed" if width else "fill"
        p["sizingV"] = "hug"
        p["textAutoResize"] = "height"
        if width:
            node["width"] = width
    else:
        p["sizingH"] = "hug"
        p["sizingV"] = "hug"
    return node


def SPACER(name="Spacer", w=None, h=None):
    p = {"fill": "#00000000"}
    if w:
        p["width"] = w
        p["sizingH"] = "fixed"
    else:
        p["sizingH"] = "fill"
    if h:
        p["height"] = h
        p["sizingV"] = "fixed"
    else:
        p["sizingV"] = "fill"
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


def divider(t, vertical=False):
    if vertical:
        return R("Divider", 1, 24, t["border"], 0, {"width": 1, "sizingV": "fill"})
    return R("Divider", 1, 1, t["border"], 0, {"sizingH": "fill", "height": 1})


# ── Procedural Vector Album Artworks ─────────────────────────────────────────
ART_PRESETS = [
    ("#1E202B", "#E0A75E", "#7CD4B7", "rings"),    # 0 AM / Arctic / Hi-Fi rings
    ("#2C221A", "#E0A75E", "#F6F1EA", "sun"),      # 1 Happier Than Ever / Warm Amber
    ("#172623", "#7CD4B7", "#E0A75E", "duo"),      # 2 Random Access / Vault Mint
    ("#221B28", "#C892E8", "#7EB8DA", "prism"),    # 3 In Rainbows / Prism
    ("#14222D", "#7EB8DA", "#E0A75E", "wave"),     # 4 Currents / Wave arcs
    ("#28211C", "#D49B6A", "#4ADE80", "sleeve"),   # 5 Blonde / Hardware Sage-Gold
]


def cover_art(seed, size, radius=14, label_text=None):
    bg, c1, c2, kind = ART_PRESETS[seed % len(ART_PRESETS)]
    s = size
    kids = [
        R("Base", s, s, props={
            "fills": [{"type": "linearGradient", "stops": [bg, "#0B0B0E"], "from": [0, 0], "to": [1, 1]}],
        }),
    ]
    if kind == "rings":
        d1, d2, d3 = round(s * 0.78), round(s * 0.50), round(s * 0.22)
        kids += [
            E("Ring Outer", d1, d1, props={"x": (s - d1) / 2, "y": (s - d1) / 2, "stroke": c1, "strokeWeight": max(1.5, s * 0.025)}),
            E("Ring Mid", d2, d2, props={"x": (s - d2) / 2, "y": (s - d2) / 2, "stroke": c2, "strokeWeight": max(1.5, s * 0.022)}),
            E("Core", d3, d3, c1, {"x": (s - d3) / 2, "y": (s - d3) / 2}),
        ]
    elif kind == "sun":
        d = round(s * 0.62)
        kids += [
            E("Amber Orb", d, d, props={"x": s * 0.24, "y": s * 0.16, "fills": [{"type": "linearGradient", "stops": [c1, "#9A5F1D"], "from": [0, 0], "to": [1, 1]}]}),
            R("Shadow Bar", s, round(s * 0.34), "#0C0C0E66", 0, {"x": 0, "y": round(s * 0.66)}),
        ]
    elif kind == "duo":
        d = round(s * 0.56)
        kids += [
            E("Mint Sphere", d, d, c1, {"x": s * 0.10, "y": s * 0.22}),
            E("Gold Sphere", d, d, c2, {"x": s * 0.38, "y": s * 0.22, "opacity": 0.85}),
        ]
    elif kind == "prism":
        bw = round(s * 0.14)
        for i, col in enumerate([c1, c2, "#E0A75E", "#7CD4B7"]):
            h = round(s * (0.45 + 0.10 * ((i * 2) % 3)))
            kids.append(R(f"Band {i}", bw, h, col, round(bw / 2), {"x": round(s * (0.16 + i * 0.18)), "y": round((s - h) / 2)}))
    elif kind == "wave":
        for i in range(4):
            d = round(s * (0.85 - i * 0.16))
            kids.append(E(f"Wave {i}", d, d, props={"x": round(s * 0.08), "y": round((s - d) / 2), "stroke": c1 if i % 2 == 0 else c2, "strokeWeight": max(1.2, s * 0.018)}))
    else:
        pad = round(s * 0.18)
        kids += [
            R("Inset Frame", s - pad * 2, s - pad * 2, c1, round(radius * 0.5), {"x": pad, "y": pad}),
            E("Dot", round(s * 0.18), round(s * 0.18), c2, {"x": round(s * 0.41), "y": round(s * 0.41)}),
        ]
    if label_text and s >= 80:
        kids.append(T(label_text, "mono_xs", "#F6F1EA", width=s - 16, align="center", x=8, y=s - 22))
    return F("Artwork", {"width": s, "height": s, "sizingH": "fixed", "sizingV": "fixed", "cornerRadius": radius, "clip": True}, kids)


# ── Tactile Components ───────────────────────────────────────────────────────
def surface_card(t, name="Surface Card", pad=22, gap=14, radius=24, width=None, recessed=False, children=None, props=None):
    p = {
        "layout": "vertical",
        "gap": gap,
        "padding": pad if isinstance(pad, list) else [pad] * 4,
        "fill": t["lowest"] if recessed else t["surface"],
        "cornerRadius": radius,
        "stroke": t["border_soft"] if recessed else t["border"],
        "strokeWeight": 1,
        "strokeAlign": "inside",
        "effects": recess_fx(t) if recessed else extrude_fx(t),
        "sizingH": "fixed" if width else "fill",
        "sizingV": "hug",
    }
    if width:
        p["width"] = width
    p.update(props or {})
    return F(name, p, children)


def badge(t, label, kind="accent", size="md"):
    bg, fg = {
        "accent":  (t["accent_15"], t["accent"]),
        "vault":   (t["vault_soft"], t["vault"]),
        "success": (t["success_c"], t["on_success"]),
        "warning": (t["warning_c"], t["on_warning"]),
        "error":   (t["error_c"], t["on_error"]),
        "info":    (t["info_c"], t["on_info"]),
        "neutral": (t["high"], t["soft"]),
    }[kind]
    pad = [2, 7, 2, 7] if size == "sm" else [4, 10, 4, 10]
    st = "mono_xs" if size == "sm" else "label_sm"
    return H(f"Tag/{kind}", {
        "padding": pad, "fill": bg, "cornerRadius": 6, "crossAlign": "center",
    }, [T(label, st, fg)], sizing_h="hug")


def btn_primary(t, label, icon=None, pad=(11, 20), width=None):
    kids = []
    if icon:
        kids.append(ICON(icon, 15, t["on_primary"]))
    kids.append(T(label, "label_lg", t["on_primary"]))
    p = {
        "gap": 8, "padding": [pad[0], pad[1], pad[0], pad[1]],
        "fills": [{"type": "linearGradient", "stops": [t["accent"], t["primary"]], "from": [0, 0], "to": [1, 1]}],
        "cornerRadius": 14, "crossAlign": "center", "mainAlign": "center", "effects": accent_fx(t),
    }
    if width:
        p["width"] = width
        return H("Button/Primary", p, kids, sizing_h="fixed")
    return H("Button/Primary", p, kids, sizing_h="hug")


def btn_secondary(t, label, icon=None, pad=(10, 16), active=False, width=None):
    kids = []
    fg = t["accent"] if active else t["ink"]
    if icon:
        kids.append(ICON(icon, 15, fg))
    kids.append(T(label, "label_lg", fg))
    p = {
        "gap": 7, "padding": [pad[0], pad[1], pad[0], pad[1]],
        "fill": t["base"], "cornerRadius": 12, "crossAlign": "center", "mainAlign": "center",
        "stroke": t["accent_45"] if active else t["border"], "strokeWeight": 1, "strokeAlign": "inside",
        "effects": recess_fx(t) if active else extrude_fx(t),
    }
    if width:
        p["width"] = width
        return H("Button/Secondary", p, kids, sizing_h="fixed")
    return H("Button/Secondary", p, kids, sizing_h="hug")


def btn_destructive(t, label, icon=None, pad=(10, 16)):
    kids = []
    if icon:
        kids.append(ICON(icon, 15, t["on_error"]))
    kids.append(T(label, "label_lg", t["on_error"]))
    return H("Button/Destructive", {
        "gap": 7, "padding": [pad[0], pad[1], pad[0], pad[1]],
        "fill": t["error_c"], "cornerRadius": 12, "crossAlign": "center",
        "stroke": t["error"], "strokeWeight": 1, "strokeAlign": "inside",
    }, kids, sizing_h="hug")


def icon_btn(t, icon, size=38, active=False, subtle=False):
    fg = t["accent"] if active else t["soft"]
    bg = "#00000000" if subtle else t["base"]
    p = {
        "layout": "horizontal", "mainAlign": "center", "crossAlign": "center",
        "width": size, "height": size, "sizingH": "fixed", "sizingV": "fixed",
        "fill": bg, "cornerRadius": 12,
    }
    if not subtle:
        p["stroke"] = t["accent_45"] if active else t["border"]
        p["strokeWeight"] = 1
        p["strokeAlign"] = "inside"
        p["effects"] = recess_fx(t) if active else extrude_fx(t)
    return F(f"IconBtn/{icon}", p, [ICON(icon, round(size * 0.45), fg, filled=active)])


def tactile_round(t, icon, size=46, play=False, active=False, subtle=False):
    p = {
        "layout": "horizontal", "mainAlign": "center", "crossAlign": "center",
        "width": size, "height": size, "sizingH": "fixed", "sizingV": "fixed",
        "cornerRadius": 999,
    }
    if play:
        p["fills"] = [{"type": "linearGradient", "stops": [t["accent"], t["primary"]], "from": [0, 0], "to": [1, 1]}]
        p["effects"] = accent_fx(t)
        fg = t["on_primary"]
    elif subtle:
        p["fill"] = t["accent_15"] if active else "#00000000"
        fg = t["accent"] if active else t["ink"]
    else:
        p["fill"] = t["base"]
        p["stroke"] = t["accent_45"] if active else t["border"]
        p["strokeWeight"] = 1
        p["strokeAlign"] = "inside"
        p["effects"] = recess_fx(t) if active else extrude_fx(t)
        fg = t["accent"] if active else t["ink"]
    return F(f"RoundBtn/{icon}", p, [ICON(icon, round(size * 0.44), fg, filled=active or play)])


def input_box(t, text, icon=None, mono=False, width=None, height=44, muted=True, right_icon=None):
    kids = []
    if icon:
        kids.append(ICON(icon, 15, t["soft"]))
    kids.append(T(text, "mono_md" if mono else "body_md", t["placeholder"] if muted else t["ink"], fill_w=True))
    if right_icon:
        kids.append(ICON(right_icon, 15, t["soft"]))
    p = {
        "layout": "horizontal", "crossAlign": "center", "gap": 9,
        "height": height, "sizingV": "fixed", "sizingH": "fixed" if width else "fill",
        "fill": t["lowest"], "cornerRadius": 12, "padding": [0, 14, 0, 14],
        "stroke": t["border_soft"], "strokeWeight": 1, "strokeAlign": "inside",
        "effects": recess_fx(t),
    }
    if width:
        p["width"] = width
    return F("Input", p, kids)


def meter_bar(t, label, value, ratio, color=None, width=None, height=8):
    col = color or t["accent"]
    w = width or 280
    fill_w = max(8, round(w * min(1.0, max(0.0, ratio))))
    return V("Meter", {"gap": 6, "width": w, "sizingH": "fixed" if width else "fill"}, [
        H("Meter Head", {"mainAlign": "spaceBetween"}, [
            T(label, "label_sm", t["soft"]),
            T(value, "mono_sm", t["ink"]),
        ]),
        F("Track", {"width": w, "height": height, "sizingH": "fill" if not width else "fixed", "sizingV": "fixed",
                    "fill": t["lowest"], "cornerRadius": 999, "clip": True, "effects": recess_fx(t)}, [
            R("Fill", fill_w, height, col, 999),
        ]),
    ])


def switch_pill(t, on=True, color=None):
    col = color or t["vault"]
    return F("Switch", {
        "layout": "horizontal", "mainAlign": "max" if on else "min", "crossAlign": "center",
        "width": 46, "height": 26, "sizingH": "fixed", "sizingV": "fixed",
        "cornerRadius": 999, "padding": 3,
        "fill": col if on else t["lowest"],
        "stroke": col if on else t["border"], "strokeWeight": 1, "strokeAlign": "inside",
    }, [E("Knob", 20, 20, t["on_primary"] if on else t["soft"])])


def brand_mark(t, size=34, label=True, sub=None):
    mark = F("Brand Mark", {
        "layout": "horizontal", "mainAlign": "center", "crossAlign": "center",
        "width": size, "height": size, "sizingH": "fixed", "sizingV": "fixed",
        "cornerRadius": round(size * 0.28),
        "fills": [{"type": "linearGradient", "stops": [t["accent"], t["primary"]], "from": [0, 0], "to": [1, 1]}],
        "effects": accent_fx(t),
    }, [ICON("graphic_eq", round(size * 0.52), t["on_primary"])])
    if not label:
        return mark
    kids = [mark, V("Wordmark", {"gap": 1, "sizingH": "hug"}, [
        T("BANKSAL", "title_md", t["ink"]),
        T(sub, "mono_xs", t["soft"]) if sub else None,
    ], sizing_h="hug")]
    return H("Brand", {"gap": 10, "crossAlign": "center"}, kids, sizing_h="hug")


# ── Navigation Chromes (Web & Native) ────────────────────────────────────────
def native_titlebar(t, title="BANKSAL", dac="iFi ZEN DAC v2 · 96kHz"):
    dots = H("Window Controls", {"gap": 7, "crossAlign": "center"}, [
        E("Close", 11, 11, "#F87171"),
        E("Minimize", 11, 11, "#F5B942"),
        E("Maximize", 11, 11, "#4ADE80"),
    ], sizing_h="hug")
    center = H("Native Status", {"gap": 8, "crossAlign": "center"}, [
        ICON("graphic_eq", 12, t["accent"]),
        T(title, "label_sm", t["ink"]),
        T("api.banksal.my.id", "mono_xs", t["soft"]),
    ], sizing_h="hug")
    return H("OS Titlebar", {
        "width": DESK_W, "sizingH": "fixed", "height": 38, "sizingV": "fixed", "padding": [0, 16, 0, 16],
        "mainAlign": "spaceBetween", "crossAlign": "center",
        "fill": t["surface"], "stroke": t["border"], "strokeSides": [0, 0, 1, 0], "strokeWeight": 1,
    }, [dots, center, T(dac, "mono_xs", t["soft"])])


def spatial_rail(t, active="jelajah", nav_mode="web", quota_ratio=0.28, height=900):
    items_def = [
        ("jelajah", "Jelajah", "library_music"),
        ("koleksi", "Koleksi", "favorite"),
        ("vault",   "Vault",   "cloud"),
        ("offline", "Offline", "offline_pin"),
    ]
    if nav_mode == "web":
        items_def.append(("admin", "Admin", "admin_panel_settings"))
    else:
        items_def.append(("settings", "Setelan", "tune"))

    nav_btns = []
    for key, lbl, ic in items_def:
        on = key == active
        bg = t["high"] if on else t["base"]
        fg = t["accent"] if on else t["soft"]
        nav_btns.append(V(f"Rail Item/{key}", {"gap": 3, "width": 54, "crossAlign": "center"}, [
            F("Tile", {
                "layout": "horizontal", "mainAlign": "center", "crossAlign": "center",
                "width": 44, "height": 44, "sizingH": "fixed", "sizingV": "fixed",
                "fill": bg, "cornerRadius": 14,
                "stroke": t["accent_45"] if on else t["border"], "strokeWeight": 1, "strokeAlign": "inside",
                "effects": recess_fx(t) if on else extrude_fx(t),
            }, [ICON(ic, 19, fg, filled=on)]),
            T(lbl, "caption", t["ink"] if on else t["soft"], width=54, align="center"),
        ]))

    quota_ring = F("Vault Quota Ring", {"width": 42, "height": 42, "sizingH": "fixed", "sizingV": "fixed"}, [
        E("Ring Track", 42, 42, t["lowest"], {"arcStart": 0, "arcSweep": 360, "arcInner": 0.78}),
        E("Ring Fill", 42, 42, t["vault"], {"arcStart": -90, "arcSweep": round(360 * quota_ratio), "arcInner": 0.78}),
        T(f"{round(quota_ratio * 100)}%", "mono_xs", t["vault"], width=42, align="center", x=0, y=14),
    ])

    footer_btns = [
        quota_ring,
        icon_btn(t, "light_mode" if t["mode"] == "dark" else "dark_mode", size=38),
        icon_btn(t, "logout" if nav_mode == "web" else "person", size=38, active=(nav_mode == "native" and active == "profile")),
    ]
    return F("Spatial Rail", {
        "layout": "vertical", "width": RAIL_W, "height": height, "sizingH": "fixed", "sizingV": "fixed",
        "padding": [16, 10, 18, 10], "mainAlign": "spaceBetween", "crossAlign": "center",
        "fill": t["surface"], "stroke": t["border"], "strokeSides": [0, 1, 0, 0], "strokeWeight": 1,
    }, [
        V("Rail Top", {"gap": 18, "crossAlign": "center"}, [
            brand_mark(t, size=40, label=False),
            V("Rail Nav", {"gap": 12, "crossAlign": "center"}, nav_btns),
        ]),
        V("Rail Foot", {"gap": 10, "crossAlign": "center"}, footer_btns),
    ])


def admin_rail(t, active="ringkasan", height=900):
    items_def = [
        ("ringkasan", "Ringkas", "analytics"),
        ("storage",   "Storage", "folder"),
        ("users",     "Akun",    "verified_user"),
        ("keys",      "API Key", "key"),
        ("settings",  "Setelan", "tune"),
    ]
    nav_btns = []
    for key, lbl, ic in items_def:
        on = key == active
        bg = t["high"] if on else t["base"]
        fg = t["accent"] if on else t["soft"]
        nav_btns.append(V(f"Rail Item/{key}", {"gap": 3, "crossAlign": "center", "sizingH": "hug"}, [
            F("Tile", {
                "layout": "horizontal", "mainAlign": "center", "crossAlign": "center",
                "width": 44, "height": 44, "sizingH": "fixed", "sizingV": "fixed",
                "fill": bg, "cornerRadius": 14,
                "stroke": t["accent_45"] if on else t["border"], "strokeWeight": 1, "strokeAlign": "inside",
                "effects": recess_fx(t) if on else extrude_fx(t),
            }, [ICON(ic, 19, fg, filled=on)]),
            T(lbl, "caption", t["ink"] if on else t["soft"]),
        ], sizing_h="hug"))
    return F("Admin Spatial Rail", {
        "layout": "vertical", "width": RAIL_W, "height": height, "sizingH": "fixed", "sizingV": "fixed",
        "padding": [16, 10, 18, 10], "mainAlign": "spaceBetween", "crossAlign": "center",
        "fill": t["surface"], "stroke": t["border"], "strokeSides": [0, 1, 0, 0], "strokeWeight": 1,
    }, [
        V("Rail Top", {"gap": 18, "crossAlign": "center"}, [
            brand_mark(t, size=40, label=False),
            V("Rail Nav", {"gap": 12, "crossAlign": "center"}, nav_btns),
        ]),
        V("Rail Foot", {"gap": 10, "crossAlign": "center"}, [
            icon_btn(t, "library_music", size=38),
            icon_btn(t, "logout", size=38),
        ]),
    ])


def capsule_bar(t, title="I Wanna Be Yours", meta="Arctic Monkeys · AM · 24/96", elapsed="02:43 / 03:08",
                seed=0, mobile=False, width=None, native=False):
    w = width or (MOB_IN if mobile else 860)
    thumb = cover_art(seed, 42 if mobile else 44, radius=11)
    left = H("Capsule Track", {"gap": 12, "crossAlign": "center"}, [
        thumb,
        V("Meta", {"gap": 2}, [
            T(title, "title_md" if not mobile else "label_lg", t["ink"], maxlines=1, fill_w=True),
            T(meta, "mono_xs", t["soft"], maxlines=1, fill_w=True),
        ]),
    ])
    if mobile:
        right = H("Controls", {"gap": 6, "crossAlign": "center"}, [
            tactile_round(t, "favorite", size=36, active=True, subtle=True),
            tactile_round(t, "pause", size=40, play=True),
        ], sizing_h="hug")
    else:
        ctrl = H("Capsule Transport", {"gap": 8, "crossAlign": "center"}, [
            tactile_round(t, "skip_previous", size=34, subtle=True),
            tactile_round(t, "pause", size=42, play=True),
            tactile_round(t, "skip_next", size=34, subtle=True),
        ], sizing_h="hug")
        right = H("Capsule Right", {"gap": 12, "crossAlign": "center"}, [
            T(elapsed, "mono_xs", t["soft"]),
            icon_btn(t, "queue_music", size=34, subtle=True),
        ], sizing_h="hug")
        left = H("Left+Ctrl", {"gap": 18, "crossAlign": "center", "mainAlign": "spaceBetween"}, [left, ctrl])
    return H("Floating Capsule Player", {
        "width": w, "sizingH": "fixed", "mainAlign": "spaceBetween", "crossAlign": "center",
        "gap": 12, "padding": [8, 12, 8, 10] if mobile else [10, 16, 10, 12],
        "fill": t["glass_strong"], "cornerRadius": 18 if mobile else 22,
        "stroke": t["border_solid"], "strokeWeight": 1, "strokeAlign": "inside",
        "effects": card_fx(t),
    }, [left, right])


def keycap_dock(t, active="jelajah", nav_mode="web", width=MOB_IN):
    if nav_mode == "admin":
        defs = [("ringkas", "Ringkas", "analytics"), ("storage", "Storage", "folder"),
                ("users", "Akun", "verified_user"), ("keys", "Key", "key")]
    elif nav_mode == "native":
        defs = [("jelajah", "Jelajah", "library_music"), ("koleksi", "Koleksi", "favorite"),
                ("vault", "Vault", "cloud"), ("offline", "Offline", "offline_pin"),
                ("settings", "Setelan", "tune")]
    else:
        defs = [("jelajah", "Jelajah", "library_music"), ("koleksi", "Koleksi", "favorite"),
                ("vault", "Vault", "cloud"), ("offline", "Offline", "offline_pin"),
                ("admin", "Admin", "admin_panel_settings")]
    items = []
    for k, lbl, ic in defs:
        on = k == active
        items.append(V(f"Keycap/{k}", {
            "gap": 3, "height": 50, "sizingV": "fixed", "sizingH": "fill",
            "mainAlign": "center", "crossAlign": "center",
            "fill": t["base"], "cornerRadius": 14,
            "stroke": t["accent_45"] if on else t["border"], "strokeWeight": 1, "strokeAlign": "inside",
            "effects": recess_fx(t) if on else extrude_fx(t),
        }, [ICON(ic, 16, t["accent"] if on else t["soft"], filled=on), T(lbl, "caption", t["accent"] if on else t["soft"])]))
    return H("Keycap Dock", {
        "width": width, "sizingH": "fixed", "gap": 7, "padding": 8,
        "fill": t["glass_strong"], "cornerRadius": 22,
        "stroke": t["border_solid"], "strokeWeight": 1, "strokeAlign": "inside",
        "effects": card_fx(t),
    }, items)


# ── Album Cards & Track Rows ─────────────────────────────────────────────────
def album_card(t, title, artist, spec="24/96", scope="global", seed=0, width=210):
    sub = f"{artist} · Vault" if scope == "personal" else f"{artist} · {spec}"
    return V(f"Album/{title}", {"gap": 8, "width": width, "sizingH": "fixed"}, [
        F("Art Wrap", {"width": width, "height": width, "sizingH": "fixed", "sizingV": "fixed",
                       "cornerRadius": 20, "fill": t["lowest"], "effects": recess_fx(t)}, [
            {**cover_art(seed, width - 16, radius=14), "x": 8, "y": 8},
        ]),
        V("Meta", {"gap": 2}, [
            T(title, "title_md", t["ink"], maxlines=1, fill_w=True),
            T(sub, "label_sm", t["vault"] if scope == "personal" else t["soft"], maxlines=1, fill_w=True),
        ]),
    ])


def track_row_numbered(t, idx, title, sub, dur, seed=0, active=False, quality="24/96", show_cover=True, compact=False):
    kids = [T(f"{idx}.", "mono_sm", t["accent"] if active else t["soft"], width=24)]
    if show_cover:
        kids.append(cover_art(seed, 38 if compact else 42, radius=10))
    kids.append(V("Title Col", {"gap": 2}, [
        T(title, "title_md" if not compact else "label_lg", t["accent"] if active else t["ink"], maxlines=1, fill_w=True),
        T(sub, "label_sm" if not compact else "caption", t["soft"], maxlines=1, fill_w=True),
    ]))
    kids.append(T(dur, "mono_sm", t["accent"] if active else t["soft"], width=48, align="right"))
    p = {
        "gap": 12 if not compact else 10, "padding": [9, 14, 9, 14] if not compact else [8, 12, 8, 12],
        "crossAlign": "center", "cornerRadius": 16,
        "fill": t["surface"] if active else "#00000000",
    }
    if active:
        p["stroke"] = t["border"]
        p["strokeWeight"] = 1
        p["strokeAlign"] = "inside"
        p["effects"] = extrude_fx(t)
    return H(f"TrackRow/{idx}", p, kids)


# ── Turntable Platter Engine (adopts designmusicplayerdesktop2.jpg) ───────────
def turntable_stage_left(t, ratio=0.72, vol_ratio=0.78, seed=0, playing=True, height=810):
    """Left half-bleed spinning turntable platter + arc scrubber + metallic tonearm + vertical volume rail."""
    # Center of turntable platter at left edge (x=-10 so outer edge shows clean half-circle bleed)
    cx, cy = 20, round(height * 0.49)
    arc_r = 328
    ring_d = arc_r * 2
    platter_d = 612
    vinyl_d = 568
    label_d = 196

    # Concentric grooves on vinyl surface
    grooves = []
    for gd in (520, 468, 412, 356, 300, 250):
        grooves.append(E(f"Groove {gd}", gd, gd, props={
            "x": cx - gd / 2, "y": cy - gd / 2,
            "stroke": t["vinyl_groove"], "strokeWeight": 1, "opacity": 0.72,
        }))

    # Scrubber thumb position along outer arc (-80° top-right to +80° bottom-right; total span 160°)
    start_deg = -80.0
    span_deg = 160.0
    sweep = round(span_deg * ratio, 1)
    angle_rad = math.radians(start_deg + sweep)
    knob_x = round(cx + (arc_r - 2) * math.cos(angle_rad) - 7)
    knob_y = round(cy + (arc_r - 2) * math.sin(angle_rad) - 7)

    # Vertical hairline volume rail cleanly right of turntable curve (cx + arc_r + 36)
    vx = cx + arc_r + 34
    vt, vh = round(cy - 135), 240
    vfill_h = round(vh * vol_ratio)
    vy_top = vt + vh - vfill_h

    # Bent metallic tonearm descending from top-left pivot (cx=92, cy=25) onto vinyl groove
    arm_svg = "M 0 0 L 10 148 L 42 206"
    return F("Turntable Stage", {
        "width": vx + 52, "height": height, "sizingH": "fixed", "sizingV": "fixed", "clip": True,
    }, [
        # Soft ambient turntable glow behind platter
        E("Turntable Aura", 540, 540, t["accent_15"], {
            "x": cx - 220, "y": cy - 270,
            "effects": [{"type": "layerBlur", "radius": 96, "visible": True}],
        }),
        # Outer plinth halo
        E("Platter Well", platter_d, platter_d, t["vinyl_rim"], {
            "x": cx - platter_d / 2, "y": cy - platter_d / 2,
            "stroke": t["border"], "strokeWeight": 1, "effects": card_fx(t),
        }),
        # Dark / Silver vinyl disc
        E("Vinyl Platter", vinyl_d, vinyl_d, t["vinyl_disc"], {
            "x": cx - vinyl_d / 2, "y": cy - vinyl_d / 2,
            "stroke": t["border_solid"], "strokeWeight": 1.5,
        }),
        *grooves,
        # Circular progress track + accent sweep + thumb
        E("Progress Arc Track", ring_d, ring_d, t["border_solid"], {
            "x": cx - arc_r, "y": cy - arc_r,
            "arcStart": start_deg, "arcSweep": span_deg, "arcInner": 0.988,
        }),
        E("Progress Arc Fill", ring_d, ring_d, t["accent"], {
            "x": cx - arc_r, "y": cy - arc_r,
            "arcStart": start_deg, "arcSweep": sweep, "arcInner": 0.982,
        }),
        E("Progress Thumb", 14, 14, t["surface"], {
            "x": knob_x, "y": knob_y,
            "stroke": t["ink"], "strokeWeight": 2.5,
        }),
        # Center record label + art + spindle
        F("Record Label", {
            "x": cx - label_d / 2, "y": cy - label_d / 2,
            "width": label_d, "height": label_d, "sizingH": "fixed", "sizingV": "fixed",
            "cornerRadius": 999, "clip": True, "stroke": t["border_solid"], "strokeWeight": 2,
        }, [
            cover_art(seed, label_d, radius=999),
            E("Spindle Ring", 28, 28, t["surface"], {"x": label_d / 2 - 14, "y": label_d / 2 - 14,
                                                     "stroke": t["border_solid"], "strokeWeight": 2}),
            E("Spindle Hole", 10, 10, t["canvas"], {"x": label_d / 2 - 5, "y": label_d / 2 - 5}),
        ]),
        # Tonearm pivot + wand + headshell cartridge (anchored directly to arm tip)
        E("Tonearm Pivot Base", 42, 42, t["base"], {"x": 71, "y": 4, "stroke": t["border_solid"], "strokeWeight": 1.5, "effects": extrude_fx(t)}),
        E("Tonearm Pivot Cap", 14, 14, t["soft"], {"x": 85, "y": 18}),
        {"type": "vector", "name": "Tonearm Wand", "path": arm_svg, "x": 92, "y": 25, "width": 42, "height": 206,
         "props": {"fill": "#00000000", "stroke": t["arm_metal"], "strokeWeight": 5.5, "strokeCap": "round", "strokeJoin": "round"}},
        F("Headshell Cartridge", {
            "x": 124, "y": 216, "width": 22, "height": 38, "sizingH": "fixed", "sizingV": "fixed",
            "fill": t["arm_dark"], "cornerRadius": 5, "rotation": -32,
            "stroke": t["arm_metal"], "strokeWeight": 1.2, "effects": extrude_fx(t),
        }, [
            E("Cartridge Pin", 5, 5, t["accent"], {"x": 8, "y": 27}),
        ]),
        # Hairline vertical Volume Slider right beside turntable
        R("Volume Track", 2, vh, t["border_solid"], 999, {"x": vx + 5, "y": vt}),
        R("Volume Active", 2, vfill_h, t["accent"], 999, {"x": vx + 5, "y": vy_top}),
        R("Volume Knob", 8, 20, t["accent"], 999, {"x": vx + 2, "y": vy_top - 10, "effects": accent_fx(t)}),
        F("Vol Icon Pos", {"x": vx - 6, "y": vt + vh + 14, "width": 24, "height": 20, "sizingH": "fixed", "sizingV": "fixed",
                           "layout": "horizontal", "mainAlign": "center", "crossAlign": "center"}, [
            ICON("volume_up", 15, t["soft"]),
        ]),
    ])


# ── Mobile Tactile Click-Wheel Dial ──────────────────────────────────────────
def click_wheel(t, mode="transport", size=210, playing=True, repeat_on=False, fav_on=True, offline_on=True):
    half = size / 2
    hub = 64
    kids = []
    if mode == "transport":
        pos = [
            ("shuffle",       "Shuffle",  half - 20, 12,       19, t["soft"], False),
            ("skip_previous", "Prev",     14,        half - 20, 21, t["ink"], False),
            ("skip_next",     "Next",     size - 54, half - 20, 21, t["ink"], False),
            ("pause" if playing else "play", "Play", half - 22, size - 54, 24, t["ink"], False),
        ]
        for ic, lbl, bx, by, ics, col, act in pos:
            kids.append(F(f"Wheel/{lbl}", {
                "x": bx, "y": by, "width": 40, "height": 40, "sizingH": "fixed", "sizingV": "fixed",
                "layout": "horizontal", "mainAlign": "center", "crossAlign": "center", "cornerRadius": 999,
            }, [ICON(ic, ics, col)]))
    else:
        # Radial 5 utility buttons cleanly distributed around center hub (72 deg apart)
        ring_r = size * 0.325
        angles = [
            (-90,  "repeat",      repeat_on),
            (-18,  "offline_pin" if offline_on else "download", offline_on),
            (54,   "queue_music", False),
            (126,  "lyrics",      False),
            (198,  "favorite" if fav_on else "favorite_border", fav_on),
        ]
        for deg, ic, act in angles:
            rad = math.radians(deg)
            bx = round(half + ring_r * math.cos(rad) - 21)
            by = round(half + ring_r * math.sin(rad) - 21)
            kids.append(F(f"WheelUtil/{ic}", {
                "x": bx, "y": by, "width": 42, "height": 42, "sizingH": "fixed", "sizingV": "fixed",
                "layout": "horizontal", "mainAlign": "center", "crossAlign": "center", "cornerRadius": 999,
                "fill": t["accent_15"] if act else "#00000000",
            }, [ICON(ic, 19, t["accent"] if act else t["ink"], filled=act)]))

    # Center toggle hub
    kids.append(F("ClickWheel Hub", {
        "x": half - hub / 2, "y": half - hub / 2, "width": hub, "height": hub,
        "sizingH": "fixed", "sizingV": "fixed", "cornerRadius": 999,
        "fill": t["surface"],
        "stroke": t["accent"] if mode == "utility" else t["border_soft"],
        "strokeWeight": 1.5 if mode == "utility" else 1,
        "effects": recess_fx(t),
        "layout": "horizontal", "mainAlign": "center", "crossAlign": "center",
    }, [E("Hub Dot", 8, 8, t["accent"] if mode == "utility" else t["placeholder"],
          {"opacity": 1.0 if mode == "utility" else 0.45})]))

    return F(f"ClickWheel/{mode}", {
        "width": size, "height": size, "sizingH": "fixed", "sizingV": "fixed",
        "cornerRadius": 999, "fill": t["base"],
        "stroke": t["border"], "strokeWeight": 1, "effects": extrude_fx(t),
    }, kids)
