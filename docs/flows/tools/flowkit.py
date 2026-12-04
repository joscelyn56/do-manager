#!/usr/bin/env python3
"""flowkit — renders a System Flows spec into .md, .html and .excalidraw.

Each flow is one Python dict (see flows.py). Rendering all three formats from the
same spec keeps them from drifting apart: edit the spec, then run

    python3 docs/flows/tools/flowkit.py

from the repository root. It rewrites docs/flows/<NN-slug>/<slug>.{md,html,excalidraw}.

The page CSS and the diagram palette come from the datalyzer project's System Flows
series so both projects' docs look the same. Inline text in specs uses a small
markdown subset: `code`, **bold**, *em*.
"""

import html
import json
import os
import re
import sys
import textwrap

HERE = os.path.dirname(os.path.abspath(__file__))
FLOWS_DIR = os.path.dirname(HERE)
PROJECT = "DO Manager"
BRANCH = "develop"

# ---------------------------------------------------------------- inline markup


def inline_html(s):
    """Escape, then turn the markdown subset into HTML. Code spans are cut out
    first so ** or * inside code stays literal."""
    parts = re.split(r"(`[^`]+`)", s)
    out = []
    for p in parts:
        if p.startswith("`") and p.endswith("`") and len(p) > 1:
            out.append("<code>" + html.escape(p[1:-1]) + "</code>")
            continue
        p = html.escape(p, quote=False)
        p = re.sub(r"\*\*(.+?)\*\*", r"<b>\1</b>", p)
        p = re.sub(r"(?<![\w*])\*(?!\s)(.+?)(?<!\s)\*(?![\w*])", r"<em>\1</em>", p)
        out.append(p)
    return "".join(out)


def wrap_md(s, width=116):
    """Hard-wrap a paragraph for readable markdown source without breaking code spans."""
    return textwrap.fill(s, width=width, break_long_words=False, break_on_hyphens=False)


# ---------------------------------------------------------------- markdown


def render_md(f):
    L = [f"# {f['title']} — {f['subtitle']}", "", wrap_md(f["lede"]), ""]
    for k, v in f["meta"]:
        L.append(f"- **{k}:** {v}")
    L += ["", f"Diagram: [`{f['slug']}.excalidraw`]({f['slug']}.excalidraw) · styled page: "
          f"[`{f['slug']}.html`]({f['slug']}.html)", ""]
    for i, sec in enumerate(f["sections"]):
        if i:
            L += ["---", ""]
        L += [f"## {sec['heading']}", ""]
        for b in sec["blocks"]:
            L += md_block(b)
    return "\n".join(L).rstrip() + "\n"


def md_block(b):
    kind = b[0]
    if kind == "p":
        return [wrap_md(b[1]), ""]
    if kind == "callout":
        return ["> " + line for line in wrap_md(b[1], 112).split("\n")] + [""]
    if kind == "bullets":
        out = []
        for item in b[1]:
            w = wrap_md("- " + item).split("\n")
            out += [w[0]] + ["  " + x for x in w[1:]]
        return out + [""]
    if kind == "table":
        hdr, rows = b[1], b[2]
        out = ["| " + " | ".join(hdr) + " |", "| " + " | ".join("---" for _ in hdr) + " |"]
        out += ["| " + " | ".join(c.replace("|", "\\|") for c in r) + " |" for r in rows]
        return out + [""]
    if kind == "pre":
        return ["```" + b[2] if len(b) > 2 else "```", b[1].rstrip(), "```", ""]
    if kind == "stages":
        out = []
        for st in b[1]:
            who = f" — *{st['who']}*" if st.get("who") else ""
            out += [f"### {st['no']} · {st['title']}{who}", "", wrap_md(st["body"]), ""]
            for k, v in st.get("facts", []):
                out += [wrap_md(f"- **{k}:** {v}")]
            if st.get("facts"):
                out.append("")
        return out
    if kind == "e2e":
        return [wrap_md(" → ".join(b[1])), ""]
    raise ValueError(kind)


# ---------------------------------------------------------------- html

CSS = r"""
  :root {
    --bg: #f5f7f6; --surface: #ffffff; --surface-2: #fafbfa;
    --ink: #16211f; --muted: #55635f; --faint: #859390;
    --line: #e3e8e6; --line-strong: #cfd8d5;
    --accent: %(a)s; --accent-ink: %(ai)s; --accent-soft: %(as)s;
    --co: #1d7a56; --fn: #9a6413; --s-failed: #9f1239;
    --mono: ui-monospace, "SF Mono", "SFMono-Regular", "JetBrains Mono", "Menlo", monospace;
    --sans: ui-sans-serif, system-ui, -apple-system, "Segoe UI", Roboto, "Helvetica Neue", sans-serif;
    --radius: 12px; --maxw: 940px;
  }
  @media (prefers-color-scheme: dark) {
    :root {
      --bg: #0d1412; --surface: #131c1a; --surface-2: #101816;
      --ink: #e7efec; --muted: #9bada8; --faint: #6d7f7a;
      --line: #21302d; --line-strong: #2c3e3a;
      --accent: %(da)s; --accent-ink: %(dai)s; --accent-soft: %(das)s;
      --co: #4fc78e; --fn: #d6a54f; --s-failed: #ee6f8c;
    }
  }
  * { box-sizing: border-box; }
  body { margin: 0; background: var(--bg); color: var(--ink); font-family: var(--sans);
    line-height: 1.6; -webkit-font-smoothing: antialiased; }
  .wrap { max-width: var(--maxw); margin: 0 auto; padding: 56px 24px 96px; }
  code, .mono { font-family: var(--mono); font-size: 0.86em; }
  code { background: var(--surface-2); border: 1px solid var(--line);
    padding: 0.08em 0.36em; border-radius: 5px; color: var(--accent-ink); }
  a { color: var(--accent-ink); }
  .eyebrow { font-family: var(--mono); font-size: 12px; letter-spacing: 0.14em;
    text-transform: uppercase; color: var(--accent); display: flex; gap: 10px; align-items: center; }
  .eyebrow .num { background: var(--accent); color: var(--bg); border-radius: 5px;
    padding: 1px 7px; font-weight: 600; }
  h1 { font-size: clamp(30px, 5vw, 46px); line-height: 1.08; letter-spacing: -0.02em;
    margin: 18px 0 0; text-wrap: balance; font-weight: 680; }
  .lede { font-size: clamp(17px, 2.4vw, 20px); color: var(--muted); max-width: 62ch; margin: 18px 0 0; }
  .lede b { color: var(--ink); font-weight: 620; }
  .meta { margin-top: 26px; display: flex; flex-wrap: wrap; gap: 8px 10px;
    font-family: var(--mono); font-size: 12.5px; }
  .meta .chip { background: var(--surface); border: 1px solid var(--line);
    border-radius: 999px; padding: 5px 12px; color: var(--muted); }
  .meta .chip b { color: var(--ink); font-weight: 600; }
  .meta .chip code { background: none; border: 0; padding: 0; color: inherit; }
  .rule { height: 1px; background: var(--line); border: 0; margin: 44px 0; }
  h2 { font-size: 13px; font-family: var(--mono); letter-spacing: 0.12em;
    text-transform: uppercase; color: var(--faint); margin: 0 0 20px;
    display: flex; align-items: center; gap: 12px; }
  h2::after { content: ""; flex: 1; height: 1px; background: var(--line); }
  section > p { color: var(--muted); max-width: 70ch; margin: 0 0 18px; }
  section > p b { color: var(--ink); }
  .spine { position: relative; margin: 8px 0 18px; padding-left: 30px; }
  .spine::before { content: ""; position: absolute; left: 8px; top: 6px; bottom: 6px;
    width: 2px; background: linear-gradient(var(--accent), var(--co)); border-radius: 2px; }
  .spine.final::before { background: var(--fn); } .spine.final .stage { --dot: var(--fn); }
  .stage { position: relative; padding: 4px 0 26px; }
  .stage::before { content: ""; position: absolute; left: -30px; top: 6px;
    width: 18px; height: 18px; border-radius: 50%%; background: var(--surface);
    border: 2px solid var(--dot, var(--accent)); }
  .stage .no { font-family: var(--mono); font-size: 11px; color: var(--dot, var(--accent));
    position: absolute; left: -30px; top: 9px; width: 18px; text-align: center;
    font-weight: 700; letter-spacing: -0.03em; }
  .stage h4 { margin: 0; font-size: 17px; font-weight: 620; }
  .stage h4 .who { font-family: var(--mono); font-size: 11px; font-weight: 500;
    color: var(--faint); margin-left: 8px; }
  .stage p { margin: 7px 0 0; color: var(--muted); font-size: 15px; max-width: 68ch; }
  .stage .facts { margin: 12px 0 0; display: grid; gap: 5px; font-family: var(--mono); font-size: 12.5px; }
  .stage .facts div { display: grid; grid-template-columns: 74px 1fr; gap: 10px; align-items: baseline; }
  .stage .facts .k { color: var(--faint); text-transform: uppercase; letter-spacing: 0.06em;
    font-size: 10.5px; padding-top: 2px; }
  .stage .facts .v { color: var(--muted); }
  .tablewrap { overflow-x: auto; border: 1px solid var(--line); border-radius: var(--radius);
    background: var(--surface); margin: 0 0 18px; }
  table { border-collapse: collapse; width: 100%%; font-size: 14px; min-width: 520px; }
  th, td { text-align: left; padding: 11px 15px; border-bottom: 1px solid var(--line); vertical-align: top; }
  thead th { font-family: var(--mono); font-size: 11px; letter-spacing: 0.07em;
    text-transform: uppercase; color: var(--faint); background: var(--surface-2);
    font-weight: 600; white-space: nowrap; }
  tbody tr:last-child td { border-bottom: 0; }
  td code { font-size: 12.5px; }
  .callout { border: 1px solid var(--line); border-left: 3px solid var(--accent);
    background: var(--surface); border-radius: 10px; padding: 15px 18px; margin: 0 0 12px; }
  .callout b { color: var(--ink); }
  .callout p { margin: 0; color: var(--muted); font-size: 14.5px; }
  .callout.warn { border-left-color: var(--s-failed); }
  ul.list { margin: 0 0 18px; padding-left: 20px; color: var(--muted); }
  ul.list li { margin: 0 0 9px; } ul.list b { color: var(--ink); }
  pre { background: var(--surface-2); border: 1px solid var(--line); border-radius: 10px;
    padding: 14px 16px; overflow-x: auto; font-size: 13px; margin: 0 0 18px; }
  pre code { border: 0; background: none; padding: 0; color: var(--ink); }
  .e2e { border: 1px dashed var(--line-strong); border-radius: var(--radius);
    background: var(--surface-2); padding: 20px 22px; font-family: var(--mono);
    font-size: 13px; line-height: 1.9; color: var(--muted); overflow-x: auto; }
  .e2e b { color: var(--accent-ink); }
  .e2e .arr { color: var(--faint); padding: 0 4px; }
  .e2e code { background: none; border: 0; padding: 0; }
  .foot { margin-top: 44px; padding-top: 20px; border-top: 1px solid var(--line);
    font-family: var(--mono); font-size: 12px; color: var(--faint);
    display: flex; justify-content: space-between; flex-wrap: wrap; gap: 8px; }
  @media (max-width: 720px) { .stage .facts div { grid-template-columns: 64px 1fr; } }
  @media print { body { background: #fff; } .wrap { padding: 0; }
    .tablewrap, .callout, .e2e { break-inside: avoid; } }
"""


def html_block(b):
    kind = b[0]
    if kind == "p":
        return f"<p>{inline_html(b[1])}</p>"
    if kind == "callout":
        cls = "callout warn" if len(b) > 2 and b[2] else "callout"
        return f'<div class="{cls}"><p>{inline_html(b[1])}</p></div>'
    if kind == "bullets":
        return '<ul class="list">' + "".join(f"<li>{inline_html(i)}</li>" for i in b[1]) + "</ul>"
    if kind == "table":
        hdr = "".join(f"<th>{inline_html(h)}</th>" for h in b[1])
        rows = "".join("<tr>" + "".join(f"<td>{inline_html(c)}</td>" for c in r) + "</tr>" for r in b[2])
        return f'<div class="tablewrap"><table><thead><tr>{hdr}</tr></thead><tbody>{rows}</tbody></table></div>'
    if kind == "pre":
        return f"<pre><code>{html.escape(b[1].rstrip())}</code></pre>"
    if kind == "stages":
        cls = "spine final" if len(b) > 2 and b[2] == "final" else "spine"
        out = [f'<div class="{cls}">']
        for st in b[1]:
            who = f'<span class="who">{html.escape(st["who"])}</span>' if st.get("who") else ""
            facts = "".join(f'<div><span class="k">{html.escape(k)}</span><span class="v">{inline_html(v)}</span></div>'
                            for k, v in st.get("facts", []))
            facts = f'<div class="facts">{facts}</div>' if facts else ""
            out.append(f'<div class="stage"><span class="no">{html.escape(str(st["no"]))}</span>'
                       f'<h4>{inline_html(st["title"])}{who}</h4><p>{inline_html(st["body"])}</p>{facts}</div>')
        return "\n".join(out) + "</div>"
    if kind == "e2e":
        return '<div class="e2e">' + '<span class="arr">→</span>'.join(inline_html(s) for s in b[1]) + "</div>"
    raise ValueError(kind)


def render_html(f):
    a = f["accent"]
    css = CSS % {"a": a[0], "ai": a[1], "as": a[2], "da": a[3], "dai": a[4], "das": a[5]}
    meta = "".join(f'<span class="chip"><b>{html.escape(k)}</b> &nbsp;{inline_html(v)}</span>' for k, v in f["meta"])
    secs = []
    for sec in f["sections"]:
        body = "\n".join(html_block(b) for b in sec["blocks"])
        secs.append(f"<section>\n<h2>{html.escape(sec['heading'])}</h2>\n{body}\n</section>")
    return f"""<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8" />
<meta name="viewport" content="width=device-width, initial-scale=1" />
<title>{html.escape(f['title'])} — {PROJECT} System Flows {f['num']}</title>
<style>{css}</style>
</head>
<body>
<div class="wrap">
  <header>
    <div class="eyebrow"><span class="num">{f['num']}</span> {PROJECT} · System Flows</div>
    <h1>{html.escape(f['title'])}</h1>
    <p class="lede">{inline_html(f['lede'])}</p>
    <div class="meta">{meta}</div>
  </header>
  <hr class="rule" />
{(chr(10) + '  <hr class="rule" />' + chr(10)).join(secs)}
  <div class="foot">
    <span>{PROJECT} · System Flows · {f['num']} — {html.escape(f['title'])}</span>
    <span>traced from source · branch {BRANCH}</span>
  </div>
</div>
</body>
</html>
"""


# ---------------------------------------------------------------- excalidraw

# Node colours by kind (stroke, fill) — the datalyzer series' palette, so a kind
# means the same thing in every diagram.
KIND = {
    "source": ("#3f5a6b", "#e7edf1"),
    "process": ("#3a5f8a", "#eaf0f6"),
    "store": ("#1d7a56", "#e2f2ea"),
    "decision": ("#5b4b8a", "#efeaf6"),
    "external": ("#9a6413", "#f6efe0"),
    "terminal": ("#7a2c3a", "#f6e6ea"),
}
INK, GREY = "#17202e", "#5c6773"
NODE_W, COL_GAP, ROW_GAP, TOP = 218, 70, 26, 110


class Scene:
    """Collects excalidraw elements with deterministic ids and seeds, so
    regenerating an unchanged spec produces an identical file."""

    def __init__(self):
        self.els, self.n = [], 0

    def _id(self, p):
        self.n += 1
        return f"{p}{self.n:09d}"

    def _base(self, kind, x, y, w, h, stroke, bg="transparent"):
        return {"id": self._id(kind[0] if kind != "text" else "t"), "type": kind, "x": x, "y": y,
                "width": w, "height": h, "angle": 0, "strokeColor": stroke, "backgroundColor": bg,
                "fillStyle": "solid", "strokeWidth": 1.5, "strokeStyle": "solid", "roughness": 0,
                "opacity": 100, "groupIds": [], "frameId": None, "roundness": None, "seed": self.n * 7 + 3,
                "version": 1, "versionNonce": self.n * 13 + 5, "isDeleted": False, "boundElements": [],
                "updated": 1, "link": None, "locked": False}

    def text(self, x, y, s, size=13, color=INK, container=None, w=None, align="left"):
        lines = s.split("\n")
        width = w if w is not None else max(len(l) for l in lines) * size * 0.6
        e = self._base("text", x, y, width, len(lines) * size * 1.25, color)
        e.update({"text": s, "fontSize": size, "fontFamily": 1, "textAlign": align,
                  "verticalAlign": "middle" if container else "top", "containerId": container,
                  "originalText": s, "lineHeight": 1.25, "baseline": size})
        self.els.append(e)
        return e

    def box(self, x, y, w, h, label, kind):
        stroke, fill = KIND[kind]
        r = self._base("rectangle", x, y, w, h, stroke, fill)
        r["roundness"] = {"type": 3}
        self.els.append(r)
        t = self.text(x + 8, y + 8, label, 13, INK, container=r["id"], w=w - 16, align="center")
        t["y"] = y + (h - t["height"]) / 2
        r["boundElements"].append({"type": "text", "id": t["id"]})
        return r

    def arrow(self, path, label=None, dashed=False):
        """A straight or elbow arrow through the absolute points in path. The
        label sits beside the middle segment so it never covers a box."""
        (x0, y0) = path[0]
        xs, ys = [p[0] for p in path], [p[1] for p in path]
        a = self._base("arrow", x0, y0, max(xs) - min(xs), max(ys) - min(ys), GREY)
        a.update({"roundness": None if len(path) > 2 else {"type": 2},
                  "points": [[px - x0, py - y0] for px, py in path], "lastCommittedPoint": None,
                  "startBinding": None, "endBinding": None, "startArrowhead": None, "endArrowhead": "arrow",
                  "strokeStyle": "dashed" if dashed else "solid"})
        self.els.append(a)
        if label:
            i = (len(path) - 1) // 2
            (ax, ay), (bx, by) = path[i], path[i + 1]
            if ax == bx:  # vertical segment: label to its right
                self.text(ax + 6, (ay + by) / 2 - 7, label, 11, GREY)
            else:  # horizontal or diagonal: label above
                self.text((ax + bx) / 2 - len(label) * 3.3, (ay + by) / 2 - 16, label, 11, GREY)

    def dump(self, path):
        doc = {"type": "excalidraw", "version": 2, "source": "do-manager", "elements": self.els,
               "appState": {"gridSize": None, "viewBackgroundColor": "#ffffff"}, "files": {}}
        with open(path, "w") as fh:
            json.dump(doc, fh, indent=1)
            fh.write("\n")


def render_diagram(spec, out):
    """Column-stacking layout: each node sits in its column, stacked in spec
    order; height grows with the wrapped label. Edges are routed so they never
    pass through a box (see the routing comment below)."""
    sc = Scene()
    sc.text(40, 20, spec["title"], 21)
    if spec.get("subtitle"):
        sc.text(40, 52, spec["subtitle"], 13, GREY)
    pos, next_y = {}, {}
    for i, col in enumerate(spec["columns"]):
        x = 40 + i * (NODE_W + COL_GAP)
        sc.text(x, TOP - 26, col.upper(), 12, GREY)
        next_y[i] = TOP
    for n in spec["nodes"]:
        label = "\n".join(textwrap.wrap(n["label"], 25, break_long_words=False))
        h = max(50, 22 + 16.25 * (label.count("\n") + 1))
        x, y = 40 + n["col"] * (NODE_W + COL_GAP), next_y[n["col"]]
        sc.box(x, y, NODE_W, h, label, n["kind"])
        pos[n["id"]] = (x, y, NODE_W, h, n["col"])
        next_y[n["col"]] = y + h + ROW_GAP
    # Edge routing. Straight lines only where nothing can be in the way:
    # adjacent nodes in one column, or adjacent columns. Anything that would
    # cross a box takes an elbow: same-column skips and back-edges loop out to
    # the right of the column; edges that skip columns or go backwards run in
    # a lane under all the nodes. Each detour gets its own lane offset.
    col_nodes = {}
    for n in spec["nodes"]:
        col_nodes.setdefault(n["col"], []).append(n["id"])
    nodes_bottom = max(next_y.values()) - ROW_GAP
    side_lanes, under_lanes = {}, 0
    for e in spec["edges"]:
        x1, y1, w1, h1, c1 = pos[e["from"]]
        x2, y2, w2, h2, c2 = pos[e["to"]]
        lab, dash = e.get("label"), e.get("dashed", False)
        if c1 == c2:
            ids = col_nodes[c1]
            between = abs(ids.index(e["to"]) - ids.index(e["from"])) > 1
            if y2 > y1 and not between:
                path = [(x1 + w1 / 2, y1 + h1), (x2 + w2 / 2, y2)]
            else:
                k = side_lanes.get(c1, 0)
                side_lanes[c1] = k + 1
                lx = x1 + w1 + 14 + 9 * k
                path = [(x1 + w1, y1 + h1 / 2), (lx, y1 + h1 / 2), (lx, y2 + h2 / 2), (x2 + w2, y2 + h2 / 2)]
                dash = dash or y2 < y1
        elif c2 == c1 + 1:
            path = [(x1 + w1, y1 + h1 / 2), (x2, y2 + h2 / 2)]
        else:
            # Verticals run in the column gaps (never through a box), the
            # horizontal leg in a lane under every node.
            ly = nodes_bottom + 18 + 10 * under_lanes
            under_lanes += 1
            if c2 > c1:
                sx, tx = x1 + w1 + 22 + 6 * under_lanes, x2 - 22 - 6 * under_lanes
                path = [(x1 + w1, y1 + h1 / 2), (sx, y1 + h1 / 2), (sx, ly), (tx, ly),
                        (tx, y2 + h2 / 2), (x2, y2 + h2 / 2)]
            else:
                sx, tx = x1 - 22 - 6 * under_lanes, x2 + w2 + 22 + 6 * under_lanes
                path = [(x1, y1 + h1 / 2), (sx, y1 + h1 / 2), (sx, ly), (tx, ly),
                        (tx, y2 + h2 / 2), (x2 + w2, y2 + h2 / 2)]
        sc.arrow(path, lab, dash)
    next_y = {c: max(v, nodes_bottom + ROW_GAP + 18 + 10 * under_lanes) for c, v in next_y.items()}
    bottom = max(next_y.values()) + 10
    for i, note in enumerate(spec.get("notes", [])):
        sc.text(40, bottom + i * 20, "• " + note, 12, GREY)
    legend_y = bottom + len(spec.get("notes", [])) * 20 + 16
    for i, (k, (stroke, fill)) in enumerate(KIND.items()):
        sc.box(40 + i * 120, legend_y, 108, 30, k, k)
    sc.dump(out)


# ---------------------------------------------------------------- main


def main():
    sys.path.insert(0, HERE)
    from flows import FLOWS  # noqa: E402  (spec module lives next to this file)

    for f in FLOWS:
        folder = os.path.join(FLOWS_DIR, f"{f['num']}-{f['slug']}")
        os.makedirs(folder, exist_ok=True)
        base = os.path.join(folder, f["slug"])
        with open(base + ".md", "w") as fh:
            fh.write(render_md(f))
        with open(base + ".html", "w") as fh:
            fh.write(render_html(f))
        render_diagram(f["diagram"], base + ".excalidraw")
        print("wrote", os.path.relpath(base, os.path.dirname(os.path.dirname(FLOWS_DIR))) + ".{md,html,excalidraw}")


if __name__ == "__main__":
    main()
