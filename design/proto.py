"""Wire the click-through prototype and export a playable HTML file.

Runs after build.py: resolves clickable layers inside each screen by text, layer
name or icon, adds onClick → navigate interactions, sets the flow start, then
exports the prototype as one self-contained HTML file.
"""
import json, os, subprocess, sys, zipfile

HERE = os.path.dirname(os.path.abspath(__file__))
FIG = os.path.join(HERE, "bd-addon-ui.figcraft")
HTML = os.path.join(HERE, "preview", "bd-addon-prototype.html")
CLI = ["flatpak", "run", "--command=figcraft-cli", "ai.storyteller.figcraft"]

CLICKABLE = ("Button", "Nav Item", "Subnav Item", "Icon Button", "Page Pill",
             "Dock Item", "Status Pill", "Switch", "Page Pill")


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
    """Walk up to the nearest clickable container (a button/nav pill/icon button)."""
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
        hit = next((n for n in pool if n.get("type") == "text"
                    and (n.get("characters") or "") == spec["text"]), None)
    elif "name" in spec:
        hit = next((n for n in pool if (n.get("name") or "") == spec["name"]), None)
    elif "icon" in spec:
        hit = next((n for n in pool if (n.get("name") or "") == spec["icon"]), None)
    return climb(nodes, hit) if hit else None


def main():
    doc, nodes, kids = read_tree()
    frames = {n["name"]: n for n in nodes.values()
              if n.get("type") == "frame"
              and nodes.get(str(n.get("parent")), {}).get("type") == "page"}
    missing = [k for k in ("01", "02", "03", "09") if not any(n.startswith(k + " ·") for n in frames)]
    if missing:
        raise SystemExit(f"frames missing: {missing}")

    def fid(prefix):
        for name, n in frames.items():
            if name.startswith(prefix):
                return n["id"]
        raise SystemExit("no frame " + prefix)

    # (frame prefix, matcher, destination frame prefix)
    links = [
        ("01", {"text": "Admin Panel"}, "09"),
        ("01", {"text": "Lihat Statistik Admin"}, "09"),
        ("05", {"text": "Admin"}, "10"),
        ("02", {"name": "Subnav Item/keys"}, "03"),
        ("02", {"name": "Subnav Item/pengaturan"}, "04"),
        ("02", {"text": "Tambah API Key"}, "03b"),
        ("03", {"name": "Subnav Item/ringkasan"}, "02"),
        ("03", {"name": "Subnav Item/pengaturan"}, "04"),
        ("03", {"text": "Tambah API Key"}, "03b"),
        ("03", {"icon": "icon/edit"}, "03c"),
        ("03", {"icon": "icon/delete"}, "03d"),
        ("03b", {"text": "Batal"}, "03"),
        ("03b", {"text": "Terbitkan Key"}, "03e"),
        ("03c", {"text": "Batal"}, "03"),
        ("03c", {"text": "Simpan Perubahan"}, "03"),
        ("03d", {"text": "Batal"}, "03"),
        ("03d", {"text": "Ya, Hapus"}, "03"),
        ("03e", {"text": "Tutup"}, "03"),
        ("03e", {"text": "Salin Key"}, "03"),
        ("04", {"name": "Subnav Item/ringkasan"}, "02"),
        ("04", {"name": "Subnav Item/keys"}, "03"),
        ("09", {"text": "Masuk"}, "02"),
        ("09", {"text": "Kembali ke portal"}, "01"),
        ("09b", {"text": "Masuk"}, "02"),
        ("10", {"text": "Masuk"}, "06"),
        ("10", {"text": "Kembali ke portal"}, "05"),
        ("10b", {"text": "Masuk"}, "06"),
        ("06", {"name": "Subnav Item/keys"}, "07"),
        ("06", {"name": "Subnav Item/pengaturan"}, "08"),
        ("06", {"text": "Beranda"}, "05"),
        ("07", {"name": "Subnav Item/ringkasan"}, "06"),
        ("07", {"name": "Subnav Item/pengaturan"}, "08"),
        ("07", {"text": "Tambah"}, "07b"),
        ("07", {"icon": "icon/edit"}, "07c"),
        ("07", {"icon": "icon/delete"}, "07d"),
        ("07b", {"text": "Batal"}, "07"),
        ("07b", {"text": "Terbitkan Key"}, "07e"),
        ("07c", {"text": "Batal"}, "07"),
        ("07c", {"text": "Simpan Perubahan"}, "07"),
        ("07d", {"text": "Batal"}, "07"),
        ("07d", {"text": "Ya, Hapus"}, "07"),
        ("07e", {"text": "Tutup"}, "07"),
        ("08", {"name": "Subnav Item/ringkasan"}, "06"),
        ("08", {"name": "Subnav Item/keys"}, "07"),
        ("08", {"text": "Beranda"}, "05"),
        # cabut key dari portal
        ("01", {"name": "Button/Destructive"}, "01b"),
        ("01b", {"text": "Batal"}, "01"),
        ("01b", {"text": "Ya, Cabut Key"}, "01"),
        ("05", {"name": "Button / Destructive Wide"}, "05b"),
        ("05b", {"text": "Batal"}, "05"),
        ("05b", {"text": "Ya, Cabut Key"}, "05"),
        # keluar dari admin
        ("02", {"name": "Logout"}, "09"),
        ("03", {"name": "Logout"}, "09"),
        ("04", {"name": "Logout"}, "09"),
        ("06", {"name": "Logout"}, "10"),
        ("07", {"name": "Logout"}, "10"),
        ("08", {"name": "Logout"}, "10"),
    ]

    steps, report, skipped = [], [], []
    for src, spec, dest in links:
        frame = next((n for name, n in frames.items() if name.startswith(src)), None)
        node = resolve(nodes, kids, frame, spec) if frame else None
        if not node:
            skipped.append((src, spec))
            continue
        steps.append({"command": "proto.interaction.add", "params": {
            "id": node["id"],
            "trigger": {"type": "onClick"},
            "action": {"type": "navigate", "dest": fid(dest)},
            "transition": {"type": "dissolve"},
            "duration_ms": 160,
        }})
        report.append((src, spec, dest, node.get("name")))

    steps.append({"command": "proto.flow.add", "params": {"start": fid("01"), "name": "Portal → Admin"}})
    steps.append({"command": "file.exportPrototypeHtml",
                  "params": {"path": HTML, "page": doc["pages"][0] if doc.get("pages") else 2}})

    script = os.path.join(HERE, "_proto.json")
    open(script, "w").write(json.dumps(steps))
    r = subprocess.run(CLI + ["run", script, "--in", FIG, "--out", FIG, "--in-place"],
                       capture_output=True, text=True)
    print("figcraft rc", r.returncode)
    if r.returncode != 0:
        print(r.stdout[-2000:]); print(r.stderr[-1200:]); raise SystemExit(1)

    print(f"linked {len(report)} / {len(links)}")
    for src, spec, dest, name in report:
        key = spec.get("text") or spec.get("name") or spec.get("icon")
        print(f"  {src:4s} {key[:26]:26s} → {dest:4s}  via {name}")
    if skipped:
        print("SKIPPED:", skipped)
    print("html:", HTML, os.path.getsize(HTML) if os.path.exists(HTML) else "MISSING")


if __name__ == "__main__":
    main()