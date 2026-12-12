"""Wire click-through prototype interactions in `design/banksal-v2.figcraft` and export HTML."""
import json
import os
import subprocess
import zipfile

HERE = os.path.dirname(os.path.abspath(__file__))
FIG = os.environ.get("BANKSAL_V2_FIG") or os.path.join(HERE, "banksal-v2.figcraft")
PREVIEW_DIR = os.path.join(HERE, "preview-v2")
CLI = ["flatpak", "run", "--command=figcraft-cli", "ai.storyteller.figcraft"]

CLICKABLE = ("Button", "Rail Item", "Keycap", "Floating Capsule", "ClickWheel", "Tab/", "Scope/", "Back", "Album/", "IconBtn/", "RoundBtn/", "TrackRow/")


def read_tree(path=FIG):
    doc = json.loads(zipfile.ZipFile(path).read("document.json"))
    nodes = doc["nodes"]
    kids = {}
    for nid, n in nodes.items():
        kids.setdefault(str(n.get("parent")), []).append(nid)
    return doc, nodes, kids


def subtree(nodes, kids, root):
    out, stack = [], [str(root)]
    while stack:
        cur = stack.pop()
        out.append(nodes[cur])
        stack.extend(kids.get(cur, []))
    return out


def climb(nodes, node):
    cur = node
    while cur and not (cur.get("name") or "").startswith(CLICKABLE):
        parent = cur.get("parent")
        if not parent or nodes.get(str(parent), {}).get("type") == "page":
            return node
        cur = nodes.get(str(parent))
    return cur or node


def resolve(nodes, kids, frame, spec):
    pool = subtree(nodes, kids, frame["id"])
    hit = None
    if "text" in spec:
        hit = next((n for n in pool if n.get("type") == "text" and (n.get("characters") or "") == spec["text"]), None)
    elif "name" in spec:
        hit = next((n for n in pool if (n.get("name") or "").startswith(spec["name"])), None)
    elif "icon" in spec:
        hit = next((n for n in pool if (n.get("name") or "") == spec["icon"]), None)
    return climb(nodes, hit) if hit else None


def main():
    doc, nodes, kids = read_tree()
    frames = {
        n["name"]: n for n in nodes.values()
        if n.get("type") == "frame" and nodes.get(str(n.get("parent")), {}).get("type") == "page"
    }

    def find_frame(prefix):
        for name, n in frames.items():
            if name.startswith(prefix):
                return n
        return None

    # Hotspots across Web Player, Mobile Click-Wheel, Companion Sheet & Native App
    links = [
        # Web Desktop flows
        ("W01 · Desktop — Jelajah Pustaka (Dark)", {"name": "Floating Capsule"}, "W02 · Desktop — Main Player Turntable (Dark)"),
        ("W01 · Desktop — Jelajah Pustaka (Dark)", {"name": "Album/AM"}, "W03 · Desktop — Detail Album"),
        ("W01 · Desktop — Jelajah Pustaka (Dark)", {"name": "Rail Item/koleksi"}, "W04 · Desktop — Koleksi Pribadi"),
        ("W01 · Desktop — Jelajah Pustaka (Dark)", {"name": "Rail Item/vault"}, "W05 · Desktop — Vault Pribadi"),
        ("W01 · Desktop — Jelajah Pustaka (Dark)", {"icon": "icon/light_mode"}, "W01 · Desktop — Jelajah Pustaka (Light Sage)"),
        ("W01 · Desktop — Jelajah Pustaka (Light Sage)", {"icon": "icon/dark_mode"}, "W01 · Desktop — Jelajah Pustaka (Dark)"),
        ("W01 · Desktop — Jelajah Pustaka (Light Sage)", {"name": "Floating Capsule"}, "W02 · Desktop — Main Player Turntable (Light Sage)"),
        ("W02 · Desktop — Main Player Turntable (Dark)", {"text": "Pustaka"}, "W01 · Desktop — Jelajah Pustaka (Dark)"),
        ("W02 · Desktop — Main Player Turntable (Dark)", {"name": "Tab/Lirik"}, "W02 · Desktop — Main Player Turntable (Light Sage)"),
        ("W02 · Desktop — Main Player Turntable (Light Sage)", {"text": "Pustaka"}, "W01 · Desktop — Jelajah Pustaka (Light Sage)"),
        ("W02 · Desktop — Main Player Turntable (Light Sage)", {"name": "Tab/Antrean"}, "W02 · Desktop — Main Player Turntable (Dark)"),
        ("W03 · Desktop — Detail Album", {"text": "Pustaka"}, "W01 · Desktop — Jelajah Pustaka (Dark)"),
        ("W04 · Desktop — Koleksi Pribadi", {"name": "Rail Item/jelajah"}, "W01 · Desktop — Jelajah Pustaka (Dark)"),
        ("W05 · Desktop — Vault Pribadi", {"name": "Rail Item/jelajah"}, "W01 · Desktop — Jelajah Pustaka (Dark)"),
        # Web Mobile flows (Click-Wheel Toggle + Companion Queue/Lyrics)
        ("W06 · Mobile — Jelajah & Mini Player (Dark)", {"name": "Floating Capsule"}, "W07 · Mobile — Main Player Click-Wheel (Dark)"),
        ("W06 · Mobile — Jelajah & Mini Player (Dark)", {"icon": "icon/light_mode"}, "W06 · Mobile — Jelajah & Mini Player (Light Sage)"),
        ("W06 · Mobile — Jelajah & Mini Player (Light Sage)", {"icon": "icon/dark_mode"}, "W06 · Mobile — Jelajah & Mini Player (Dark)"),
        ("W06 · Mobile — Jelajah & Mini Player (Light Sage)", {"name": "Floating Capsule"}, "W07 · Mobile — Main Player Click-Wheel (Light Sage)"),
        ("W07 · Mobile — Main Player Click-Wheel (Dark)", {"name": "ClickWheel Hub"}, "W08 · Mobile — Main Player Aksi Cepat (Dark)"),
        ("W07 · Mobile — Main Player Click-Wheel (Dark)", {"icon": "icon/chevron_left"}, "W06 · Mobile — Jelajah & Mini Player (Dark)"),
        ("W07 · Mobile — Main Player Click-Wheel (Light Sage)", {"icon": "icon/chevron_left"}, "W06 · Mobile — Jelajah & Mini Player (Light Sage)"),
        ("W08 · Mobile — Main Player Aksi Cepat (Dark)", {"name": "ClickWheel Hub"}, "W07 · Mobile — Main Player Click-Wheel (Dark)"),
        ("W08 · Mobile — Main Player Aksi Cepat (Dark)", {"icon": "icon/queue_music"}, "W09 · Mobile — Companion Antrean"),
        ("W08 · Mobile — Main Player Aksi Cepat (Dark)", {"icon": "icon/lyrics"}, "W10 · Mobile — Companion Lirik Sinkron"),
        ("W09 · Mobile — Companion Antrean", {"icon": "icon/lyrics"}, "W10 · Mobile — Companion Lirik Sinkron"),
        ("W09 · Mobile — Companion Antrean", {"icon": "icon/chevron_left"}, "W08 · Mobile — Main Player Aksi Cepat (Dark)"),
        ("W10 · Mobile — Companion Lirik Sinkron", {"icon": "icon/queue_music"}, "W09 · Mobile — Companion Antrean"),
        ("W10 · Mobile — Companion Lirik Sinkron", {"icon": "icon/chevron_left"}, "W08 · Mobile — Main Player Aksi Cepat (Dark)"),
        # Native App flows
        ("N01 · Native Desktop — Jelajah", {"name": "Floating Capsule"}, "N02 · Native Desktop — Main Player Turntable (Dark)"),
        ("N01 · Native Desktop — Jelajah", {"name": "Rail Item/settings"}, "N03 · Native Desktop — Setelan Player"),
        ("N01 · Native Desktop — Jelajah", {"name": "IconBtn/person"}, "N04 · Native Desktop — Profil, Akun & Statistik"),
        ("N02 · Native Desktop — Main Player Turntable (Dark)", {"text": "Pustaka"}, "N01 · Native Desktop — Jelajah"),
        ("N02 · Native Desktop — Main Player Turntable (Dark)", {"text": "Mini Window"}, "N02 · Native Desktop — Main Player Turntable (Light Sage)"),
        ("N02 · Native Desktop — Main Player Turntable (Light Sage)", {"text": "Pustaka"}, "N01 · Native Desktop — Jelajah"),
        ("N03 · Native Desktop — Setelan Player", {"text": "Retro Sage"}, "N02 · Native Desktop — Main Player Turntable (Light Sage)"),
        ("N03 · Native Desktop — Setelan Player", {"name": "Rail Item/jelajah"}, "N01 · Native Desktop — Jelajah"),
        ("N03 · Native Desktop — Setelan Player", {"name": "IconBtn/person"}, "N04 · Native Desktop — Profil, Akun & Statistik"),
        ("N04 · Native Desktop — Profil, Akun & Statistik", {"name": "Rail Item/jelajah"}, "N01 · Native Desktop — Jelajah"),
        ("N04 · Native Desktop — Profil, Akun & Statistik", {"name": "Rail Item/settings"}, "N03 · Native Desktop — Setelan Player"),
        ("N04 · Native Desktop — Profil, Akun & Statistik", {"name": "Floating Capsule"}, "N02 · Native Desktop — Main Player Turntable (Dark)"),
        ("N04 · Native Desktop — Profil, Akun & Statistik", {"text": "Pakai"}, "N01 · Native Desktop — Jelajah"),
        ("N04 · Native Desktop — Profil, Akun & Statistik", {"text": "Keluar"}, "N05 · Mobile Native — Login"),
        ("N04 · Native Desktop — Profil, Akun & Statistik", {"name": "TopSong/1"}, "N02 · Native Desktop — Main Player Turntable (Dark)"),
        ("N05 · Mobile Native — Login", {"name": "Button/Primary"}, "N06 · Mobile Native — Jelajah"),
        ("N06 · Mobile Native — Jelajah", {"name": "Floating Capsule"}, "N07 · Mobile Native — Main Player"),
        ("N06 · Mobile Native — Jelajah", {"name": "Keycap/settings"}, "N08 · Mobile Native — Setelan Player"),
        ("N07 · Mobile Native — Main Player", {"icon": "icon/chevron_left"}, "N06 · Mobile Native — Jelajah"),
        ("N08 · Mobile Native — Setelan Player", {"name": "Keycap/jelajah"}, "N06 · Mobile Native — Jelajah"),
        ("N08 · Mobile Native — Setelan Player", {"icon": "icon/logout"}, "N05 · Mobile Native — Login"),
    ]

    steps, linked, skipped = [], 0, []
    for src_prefix, spec, dst_prefix in links:
        src_frame = find_frame(src_prefix)
        dst_frame = find_frame(dst_prefix)
        if not src_frame or not dst_frame:
            skipped.append((src_prefix, dst_prefix, "frame not found"))
            continue
        node = resolve(nodes, kids, src_frame, spec)
        if not node:
            skipped.append((src_prefix, spec, "node not found"))
            continue
        steps.append({
            "command": "proto.interaction.add",
            "params": {
                "id": node["id"],
                "trigger": {"type": "onClick"},
                "action": {"type": "navigate", "dest": dst_frame["id"]},
                "transition": {"type": "dissolve"},
                "duration_ms": 160,
            },
        })
        linked += 1

    web_start = find_frame("W01 · Desktop — Jelajah Pustaka (Dark)")
    mob_start = find_frame("W06 · Mobile — Jelajah & Mini Player (Dark)")
    nat_start = find_frame("N01 · Native Desktop — Jelajah")
    if web_start:
        steps.append({"command": "proto.flow.add", "params": {"start": web_start["id"], "name": "Web Desktop Flow"}})
    if mob_start:
        steps.append({"command": "proto.flow.add", "params": {"start": mob_start["id"], "name": "Web Mobile Click-Wheel Flow"}})
    if nat_start:
        steps.append({"command": "proto.flow.add", "params": {"start": nat_start["id"], "name": "Native App Flow"}})

    os.makedirs(PREVIEW_DIR, exist_ok=True)
    steps.append({
        "command": "file.exportPrototypeHtml",
        "params": {"path": os.path.join(PREVIEW_DIR, "banksal-v2-web-prototype.html"), "page": doc["pages"][0]},
    })
    steps.append({
        "command": "file.exportPrototypeHtml",
        "params": {"path": os.path.join(PREVIEW_DIR, "banksal-v2-native-prototype.html"), "page": doc["pages"][1]},
    })

    script = os.path.join(HERE, "_v2_proto.json")
    open(script, "w").write(json.dumps(steps))
    r = subprocess.run(CLI + ["run", script, "--in", FIG, "--out", FIG, "--in-place"], capture_output=True, text=True)
    if os.path.exists(script):
        os.remove(script)
    if r.returncode != 0:
        print(r.stdout[-2000:])
        print(r.stderr[-1500:])
        raise SystemExit(1)
    print(f"Linked {linked}/{len(links)} prototype hotspots.")
    if skipped:
        print("Skipped:", skipped)


if __name__ == "__main__":
    main()
