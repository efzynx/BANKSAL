"""Normalise Material Symbols paths (960 grid, negative y) into a 24-unit path whose
bbox starts at 0,0 — FigCraft's vector.create scales the bbox, so the bbox size is
kept in the JSON for grid-proportional sizing."""
import json, os, re

HERE = os.path.dirname(os.path.abspath(__file__))
GRID = 960.0
UNIT = 24.0
NUM = re.compile(r"[-+]?(?:\d*\.\d+|\d+\.?)(?:[eE][-+]?\d+)?")
CMD = "MmLlHhVvCcSsQqTtAaZz"


def parse(d):
    """→ list of (cmd, [numbers]) """
    out, i, n = [], 0, len(d)
    while i < n:
        c = d[i]
        if c in CMD:
            j = i + 1
            nums = []
            while j < n and d[j] not in CMD:
                m = NUM.match(d, j)
                if not m:
                    j += 1
                    continue
                nums.append(float(m.group()))
                j = m.end()
            out.append((c, nums))
            i = j
        else:
            i += 1
    return out


ARITY = {"M": 2, "L": 2, "H": 1, "V": 1, "C": 6, "S": 4, "Q": 4, "T": 2, "A": 7, "Z": 0}


def absolute(d):
    """→ list of absolute segments [(cmd, [x,y,...])] with H/V/C/S/Q/T expanded."""
    segs = []
    cur = (0.0, 0.0)
    start = (0.0, 0.0)
    prev_c2 = None      # last cubic control point (for S)
    prev_q = None       # last quadratic control point (for T)
    for cmd, nums in parse(d):
        up = cmd.upper()
        rel = cmd.islower()
        step = ARITY[up]
        if up == "Z":
            segs.append(("Z", []))
            cur = start
            prev_c2 = prev_q = None
            continue
        k = 0
        while k + step <= len(nums):
            a = nums[k:k + step]
            k += step
            if up == "M":
                x, y = a
                if rel:
                    x, y = cur[0] + x, cur[1] + y
                cur = (x, y)
                start = cur
                segs.append(("M", [x, y]))
                prev_c2 = prev_q = None
                up = "L"          # implicit lineto for extra pairs
                step = 2
            elif up == "L":
                x, y = a
                if rel:
                    x, y = cur[0] + x, cur[1] + y
                cur = (x, y)
                segs.append(("L", [x, y]))
                prev_c2 = prev_q = None
            elif up == "H":
                x = a[0] + (cur[0] if rel else 0)
                cur = (x, cur[1])
                segs.append(("L", [x, cur[1]]))
            elif up == "V":
                y = a[0] + (cur[1] if rel else 0)
                cur = (cur[0], y)
                segs.append(("L", [cur[0], y]))
            elif up == "C":
                pts = []
                for i in range(3):
                    x, y = a[2 * i], a[2 * i + 1]
                    if rel:
                        x, y = cur[0] + x, cur[1] + y
                    pts += [x, y]
                segs.append(("C", pts))
                prev_c2 = (pts[2], pts[3])
                cur = (pts[4], pts[5])
                prev_q = None
            elif up == "S":
                if prev_c2:
                    c1 = (2 * cur[0] - prev_c2[0], 2 * cur[1] - prev_c2[1])
                else:
                    c1 = cur
                x, y = a[0], a[1]
                x2, y2 = a[2], a[3]
                if rel:
                    x, y = cur[0] + x, cur[1] + y
                    x2, y2 = cur[0] + x2, cur[1] + y2
                segs.append(("C", [c1[0], c1[1], x, y, x2, y2]))
                prev_c2 = (x, y)
                cur = (x2, y2)
                prev_q = None
            elif up == "Q":
                x, y = a[0], a[1]
                x2, y2 = a[2], a[3]
                if rel:
                    x, y = cur[0] + x, cur[1] + y
                    x2, y2 = cur[0] + x2, cur[1] + y2
                segs.append(("Q", [x, y, x2, y2]))
                prev_q = (x, y)
                cur = (x2, y2)
                prev_c2 = None
            elif up == "T":
                if prev_q:
                    q = (2 * cur[0] - prev_q[0], 2 * cur[1] - prev_q[1])
                else:
                    q = cur
                x, y = a[0], a[1]
                if rel:
                    x, y = cur[0] + x, cur[1] + y
                segs.append(("Q", [q[0], q[1], x, y]))
                prev_q = q
                cur = (x, y)
                prev_c2 = None
            elif up == "A":
                rx, ry, rot, laf, sf, x, y = a
                if rel:
                    x, y = cur[0] + x, cur[1] + y
                segs.append(("A", [rx, ry, rot, laf, sf, x, y]))
                cur = (x, y)
                prev_c2 = prev_q = None
    return segs


def bez(p0, p1, p2, p3, n=12):
    out = []
    for i in range(n + 1):
        t = i / n
        mt = 1 - t
        out.append((mt ** 3 * p0[0] + 3 * mt * mt * t * p1[0] + 3 * mt * t * t * p2[0] + t ** 3 * p3[0],
                    mt ** 3 * p0[1] + 3 * mt * mt * t * p1[1] + 3 * mt * t * t * p2[1] + t ** 3 * p3[1]))
    return out


def bbox(segs):
    xs, ys = [], []
    cur = (0.0, 0.0)
    for cmd, a in segs:
        if cmd == "Z":
            continue
        if cmd in ("M", "L"):
            xs.append(a[0]); ys.append(a[1]); cur = (a[0], a[1])
        elif cmd == "C":
            pts = bez(cur, (a[0], a[1]), (a[2], a[3]), (a[4], a[5]))
            xs += [p[0] for p in pts]; ys += [p[1] for p in pts]
            cur = (a[4], a[5])
        elif cmd == "Q":
            pts = bez(cur, (a[0], a[1]), (a[0], a[1]), (a[2], a[3]))
            xs += [p[0] for p in pts]; ys += [p[1] for p in pts]
            cur = (a[2], a[3])
        elif cmd == "A":
            xs += [a[5], cur[0] - a[0], cur[0] + a[0]]
            ys += [a[6], cur[1] - a[1], cur[1] + a[1]]
            cur = (a[5], a[6])
    return min(xs), min(ys), max(xs), max(ys)


def normalise(d):
    segs = absolute(d)
    x0, y0, x1, y1 = bbox(segs)
    s = UNIT / GRID
    w, h = (x1 - x0) * s, (y1 - y0) * s

    def fx(v):
        return round((v - x0) * s, 3)

    def fy(v):
        return round((v - y0) * s, 3)

    def num(v):
        r = round(v, 3)
        return ("%g" % r)

    out = []
    for cmd, a in segs:
        if cmd == "Z":
            out.append("Z")
        elif cmd == "M":
            out.append(f"M{num(fx(a[0]))} {num(fy(a[1]))}")
        elif cmd == "L":
            out.append(f"L{num(fx(a[0]))} {num(fy(a[1]))}")
        elif cmd == "C":
            out.append("C%s %s %s %s %s %s" % (num(fx(a[0])), num(fy(a[1])),
                                               num(fx(a[2])), num(fy(a[3])),
                                               num(fx(a[4])), num(fy(a[5]))))
        elif cmd == "Q":
            out.append("Q%s %s %s %s" % (num(fx(a[0])), num(fy(a[1])),
                                         num(fx(a[2])), num(fy(a[3]))))
        elif cmd == "A":
            out.append("A%s %s %s %s %s %s %s" % (num(a[0] * s), num(a[1] * s),
                                                  num(a[2]), num(a[3]), num(a[4]),
                                                  num(fx(a[5])), num(fy(a[6]))))
    return {"d": " ".join(out), "w": round(w, 3), "h": round(h, 3)}


if __name__ == "__main__":
    src = json.load(open(os.path.join(HERE, "icons.json")))
    out = {}
    for k, v in src.items():
        out[k] = normalise(v)
    json.dump(out, open(os.path.join(HERE, "icons24.json"), "w"), indent=0)
    print(len(out), "icons normalised")
    for k in ["home", "search", "key", "graphic_eq"]:
        print(k, out[k]["w"], out[k]["h"], out[k]["d"][:80])