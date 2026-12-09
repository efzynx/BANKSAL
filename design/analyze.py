"""Numeric inspection of the built .figcraft: frame sizes, overflows, text wraps."""
import json, sys, zipfile
sys.path.insert(0, "/home/efzyn/Project/bd-addon/design")
from build import read_tree, FIG


def main():
    doc, tree = read_tree()
    roots = [n for n in tree.values() if n.get("type") in ("frame", "component")
             and tree.get(str(n.get("parent")), {}).get("type") == "page"]
    print(f"layers: {len(tree)}  top-level: {len(roots)}")
    for r in roots:
        print(f"\n■ {r['name']}  {r.get('width')}×{r.get('height')} "
              f"@ {r['_abs']}")
        kids = [tree[str(c)] for c in r.get("children", [])]
        for k in kids:
            kx, ky = k["_abs"]
            print(f"   - {k['name'][:34]:34s} {round(k.get('width',0)):>5}×"
                  f"{round(k.get('height',0)):<5} y={round(ky - r['_abs'][1]):>5} "
                  f"x={round(kx - r['_abs'][0]):>5}")

    # overflow scan
    print("\n=== overflow (child outside parent's box by >2px) ===")
    bad = 0
    for nid, n in tree.items():
        p = tree.get(str(n.get("parent")))
        if not p or p.get("type") == "page" or n.get("absolute"):
            continue
        px, py = p["_abs"]
        nx, ny = n["_abs"]
        if nx < px - 2 or ny < py - 2:
            print(f"  {n['name'][:30]:30s} inside {p['name'][:26]:26s} "
                  f"neg-offset dx={round(nx-px)} dy={round(ny-py)}")
            bad += 1
        if n.get("width") and p.get("width") and \
                nx + n["width"] > px + p["width"] + 2:
            print(f"  WIDE {n['name'][:30]:30s} in {p['name'][:26]:26s} "
                  f"right={round(nx+n['width']-(px+p['width']))}px over")
            bad += 1
    print(f"  {bad} issues")

    print("\n=== text (h > 1 line? chars) ===")
    for nid, n in tree.items():
        if n.get("type") == "text":
            chars = n.get("characters") or ""
            lh = (n.get("style") or {}).get("line_height") or {}
            lh = lh.get("value", 16) if isinstance(lh, dict) else (lh or 16)
            if n.get("height", 0) > (lh or 20) * 1.6 and len(chars) > 0:
                print(f"  {chars[:46]!r:50s} h={round(n['height'])} lh={lh} "
                      f"w={round(n.get('width',0))}")


if __name__ == "__main__":
    main()