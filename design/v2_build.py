"""Build BANKSAL v2 FigCraft design file (`design/banksal-v2.figcraft`) and preview assets."""
import json
import os
import subprocess
import sys
import zipfile

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, HERE)

from v2_lib import PAGE_BG
from v2_web import build_web_screens
from v2_native import build_native_screens
from v2_admin import build_admin_screens, build_components_page

FIG = os.environ.get("BANKSAL_V2_FIG") or os.path.join(HERE, "banksal-v2.figcraft")
PREVIEW_DIR = os.path.join(HERE, "preview-v2")
CLI = ["flatpak", "run", "--command=figcraft-cli", "ai.storyteller.figcraft"]


def run_cli(steps, out=FIG, in_file=None):
    script = os.path.join(HERE, "_v2_script.json")
    open(script, "w").write(json.dumps(steps))
    cmd = CLI + ["run", script]
    if in_file:
        cmd += ["--in", in_file, "--out", out, "--in-place"]
    else:
        cmd += ["--out", out]
    r = subprocess.run(cmd, capture_output=True, text=True)
    if r.returncode != 0:
        print(r.stdout[-3000:])
        print(r.stderr[-2000:])
        raise SystemExit("figcraft run failed")
    return r.stdout


def layout_desktop_mobile(screens):
    steps = []
    dx, mx = 0, 0
    for frame in screens:
        w = (frame.get("props") or {}).get("width") or frame.get("width") or 1440
        p = dict(frame)
        if w <= 500:
            p["x"] = mx
            p["y"] = 1040
            mx += w + 80
        else:
            p["x"] = dx
            p["y"] = 0
            dx += w + 100
        steps.append({"command": "node.create", "params": p})
    return steps


def audit_tree(path=FIG):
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

    roots = [n for n in tree.values() if tree.get(str(n.get("parent")), {}).get("type") == "page"]
    print(f"Total layers: {len(tree)} | Top-level frames: {len(roots)}")
    issues = 0
    for nid, n in tree.items():
        p = tree.get(str(n.get("parent")))
        if not p or p.get("type") == "page" or n.get("absolute"):
            continue
        pname = p.get("name") or ""
        if "Turntable" in pname or "Art Wrap" in pname or "Record Label" in pname or "Progress" in pname:
            continue
        px, py = p["_abs"]
        nx, ny = n["_abs"]
        if nx < px - 2 or ny < py - 2:
            print(f"  NEG-OFFSET: {n.get('name')} inside {pname} dx={round(nx-px)} dy={round(ny-py)}")
            issues += 1
        if n.get("width") and p.get("width") and nx + n["width"] > px + p["width"] + 2:
            print(f"  OVERFLOW-X: {n.get('name')} in {pname} +{round(nx+n['width']-(px+p['width']))}px")
            issues += 1
        if n.get("height") and p.get("height") and ny + n["height"] > py + p["height"] + 2:
            if p.get("sizingV") != "hug":
                print(f"  OVERFLOW-Y: {n.get('name')} in {pname} +{round(ny+n['height']-(py+p['height']))}px")
                issues += 1
    print(f"Audit overflow issues: {issues}")
    return doc, tree, issues


def main():
    web_screens = build_web_screens()
    native_screens = build_native_screens()
    admin_screens = build_admin_screens()
    comp_page = build_components_page()

    steps = []
    # Page 1: Web Player
    steps.append({"command": "page.add", "params": {"name": "01 · Web Player"}})
    steps.extend(layout_desktop_mobile(web_screens))
    steps.append({"command": "page.setBackground", "params": {"color": PAGE_BG}})
    steps.append({"command": "page.delete", "params": {"id": 1}})

    # Page 2: Native App
    steps.append({"command": "page.add", "params": {"name": "02 · Native App"}})
    steps.extend(layout_desktop_mobile(native_screens))
    steps.append({"command": "page.setBackground", "params": {"color": PAGE_BG}})

    # Page 3: Auth & Admin Console v2
    steps.append({"command": "page.add", "params": {"name": "03 · Auth & Admin v2"}})
    steps.extend(layout_desktop_mobile(admin_screens))
    steps.append({"command": "page.setBackground", "params": {"color": PAGE_BG}})

    # Page 4: Components & Tokens
    steps.append({"command": "page.add", "params": {"name": "04 · Components & Tokens"}})
    steps.append({"command": "node.create", "params": {**comp_page, "x": 0, "y": 0}})
    steps.append({"command": "page.setBackground", "params": {"color": PAGE_BG}})

    run_cli(steps)
    if os.path.exists(os.path.join(HERE, "_v2_script.json")):
        os.remove(os.path.join(HERE, "_v2_script.json"))
    print(f"Built {FIG}")

    _, _, issues = audit_tree(FIG)

    os.makedirs(PREVIEW_DIR, exist_ok=True)
    for pg, fn in [
        ("01 · Web Player", "00-page-web.png"),
        ("02 · Native App", "00-page-native.png"),
        ("03 · Auth & Admin v2", "00-page-admin.png"),
        ("04 · Components & Tokens", "00-page-components.png"),
    ]:
        r = subprocess.run(CLI + ["render", FIG, "--page", pg, "-o", os.path.join(PREVIEW_DIR, fn), "--scale", "0.5"],
                           capture_output=True, text=True)
        print("render", fn, r.returncode)

    for pg in [
        "01 · Web Player",
        "02 · Native App",
        "03 · Auth & Admin v2",
        "04 · Components & Tokens",
    ]:
        r = subprocess.run(CLI + ["export", FIG, "-o", PREVIEW_DIR, "--page", pg, "--format", "png", "--scale", "2"],
                           capture_output=True, text=True)
        print("export 2x", pg, r.returncode)
    if issues > 0:
        raise SystemExit(f"Audit failed with {issues} overflow issues")


if __name__ == "__main__":
    main()
