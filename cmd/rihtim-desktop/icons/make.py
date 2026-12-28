#!/usr/bin/env python3
"""The app's icon: the title bar's logo, a dark anchor (--on-accent) on a lime rounded square (--accent).

Writes, next to this script, the SVG sources and every file the platforms take:
  icon.svg, icon-small.svg, icon-mac.svg   the sources (the small one with thicker strokes, for 32 px and less)
  icon-tray.svg                            the tray's: a blue anchor on a dark square
  icon.icns                                macOS (the .app bundle the release builds), on Apple's grid with its shadow
  png/rihtim-<n>.png                       Linux (hicolor sizes, for a .desktop entry)
  ../winres/icon.png                       256 px: the window's icon on Linux
  ../winres/icon-tray.png                  256 px of the tray's one: its icons, 16 to 64 px
  ../winres/icon.ico                       Windows: the executable's icon (winres.json)
  ../../../installer/windows/images/*.bmp  the Windows setup's pictures, one for each scale of the screen

The tray's anchor is #6aa6ff and nothing else in it is blue: the tray paints it in the stack's state
(internal/tray), so that blue is never seen.

Run: pip install cairosvg pillow && python3 cmd/rihtim-desktop/icons/make.py
"""
import io
import os
import struct

import cairosvg
from PIL import Image

HERE = os.path.dirname(os.path.abspath(__file__))
WINRES = os.path.join(HERE, "..", "winres")
DARK = "#11200a"  # --on-accent of the dark theme (style.css)
LIME = ("#b4e36f", "#93c94c")  # around its --accent, #a3d65c
TRAY = "#6aa6ff"  # internal/tray's anchorColor
SQUARE = ("#1f232d", "#11141a")


def anchor(cx, top, s, w, color):
    """The anchor in units of a 1000-wide box, from its ring's top at `top`, scaled by s, strokes w wide."""

    def p(x, y):
        return f"{cx + x * s:.1f} {top + y * s:.1f}"

    W = w * s
    r = 50 + w * 0.4
    stroke = f'stroke="{color}" stroke-width="{W:.1f}" fill="none"'
    out = [
        f'<circle cx="{cx}" cy="{top + r * s:.1f}" r="{r * s:.1f}" {stroke}/>',
        f'<path d="M {p(0, 2 * r - w * 0.1)} L {p(0, 560)}" {stroke}/>',
        f'<path d="M {p(-120, 200)} L {p(120, 200)}" {stroke} stroke-linecap="round"/>',
        f'<path d="M {p(-220, 370)} C {p(-215, 500)} {p(-120, 575)} {p(0, 575)} '
        f'C {p(120, 575)} {p(215, 500)} {p(220, 370)}" {stroke}/>',
    ]
    for x in (-220, 220):  # the flukes, pointing up
        h, b = 55 + w * 0.75, 38 + w * 0.55
        out.append(
            f'<path d="M {p(x, 370 - h)} L {p(x + b, 395)} L {p(x - b, 395)} Z" fill="{color}" '
            f'stroke="{color}" stroke-width="{W * 0.25:.1f}" stroke-linejoin="round"/>'
        )
    return "\n  ".join(out)


# The square's inset and corner, the anchor's scale and stroke, on a 1024 canvas.
KINDS = {
    "icon": dict(inset=40, radius=212, scale=1.0, stroke=64, shadow=False, color=DARK, square=LIME),
    "icon-small": dict(inset=16, radius=210, scale=1.12, stroke=88, shadow=False, color=DARK, square=LIME),
    "icon-mac": dict(inset=100, radius=185, scale=0.84, stroke=64, shadow=True, color=DARK, square=LIME),
    "icon-tray": dict(inset=16, radius=210, scale=1.12, stroke=88, shadow=False, color=TRAY, square=SQUARE),
}


def svg(inset, radius, scale, stroke, shadow, color, square):
    size = 1024 - 2 * inset
    top = 512 - 581 * scale / 2
    shadow_attr = ' filter="url(#shadow)"' if shadow else ""
    return f"""<svg xmlns="http://www.w3.org/2000/svg" width="1024" height="1024" viewBox="0 0 1024 1024">
  <defs>
    <linearGradient id="bg" x1="0" y1="0" x2="0" y2="1">
      <stop offset="0" stop-color="{square[0]}"/>
      <stop offset="1" stop-color="{square[1]}"/>
    </linearGradient>
    <filter id="shadow" x="-20%" y="-20%" width="140%" height="140%">
      <feGaussianBlur in="SourceAlpha" stdDeviation="14"/>
      <feOffset dy="10"/>
      <feComponentTransfer><feFuncA type="linear" slope="0.45"/></feComponentTransfer>
      <feMerge><feMergeNode/><feMergeNode in="SourceGraphic"/></feMerge>
    </filter>
  </defs>
  <rect x="{inset}" y="{inset}" width="{size}" height="{size}" rx="{radius}" fill="url(#bg)"{shadow_attr}/>
  <rect x="{inset + 3}" y="{inset + 3}" width="{size - 6}" height="{size - 6}" rx="{radius - 3}" fill="none" stroke="#ffffff" stroke-opacity="{0.07 if square == SQUARE else 0.25}" stroke-width="6"/>
  {anchor(512, top, scale, stroke, color)}
</svg>
"""


def render(name, px):
    return cairosvg.svg2png(url=os.path.join(HERE, name + ".svg"), output_width=px, output_height=px)


def save(data, path):
    with open(path, "wb") as f:
        f.write(data)


def ico(path):
    # Each size drawn at that size; the small anchor up to 32 px. PNG entries (Vista and later).
    sizes = [16, 20, 24, 32, 40, 48, 64, 128, 256]
    images = [render("icon-small" if n <= 32 else "icon", n) for n in sizes]
    out = struct.pack("<HHH", 0, 1, len(sizes))
    offset = 6 + 16 * len(sizes)
    for n, data in zip(sizes, images):
        out += struct.pack("<BBBBHHII", n % 256, n % 256, 0, 0, 1, 32, len(data), offset)
        offset += len(data)
    save(out + b"".join(images), path)


def icns(path):
    entries = [
        (b"icp4", 16), (b"icp5", 32), (b"ic11", 32), (b"icp6", 64), (b"ic12", 64),
        (b"ic07", 128), (b"ic08", 256), (b"ic13", 256), (b"ic09", 512), (b"ic14", 512), (b"ic10", 1024),
    ]
    body = b""
    for kind, px in entries:
        data = render("icon-mac", px)
        body += kind + struct.pack(">I", 8 + len(data)) + data
    save(b"icns" + struct.pack(">I", 8 + len(body)) + body, path)


def png8(data):
    # 8 bits a channel: the Go side reads both, this is half the size.
    buf = io.BytesIO()
    Image.open(io.BytesIO(data)).convert("RGBA").save(buf, "PNG")
    return buf.getvalue()


def setup_images(folder):
    # Without transparency, which only newer Inno Setups draw: the logo stands on the wizard's white.
    os.makedirs(folder, exist_ok=True)

    def logo(px):
        return Image.open(io.BytesIO(render("icon", px))).convert("RGBA")

    for n in (58, 77, 97, 124, 159):
        img = Image.new("RGB", (n, n), "#ffffff")
        img.paste(logo(n), (0, 0), logo(n))
        img.save(os.path.join(folder, f"logo-{n:03}.bmp"))
    top, bottom = ((0x1F, 0x23, 0x2D), (0x11, 0x14, 0x1A))  # SQUARE
    for w, h in ((164, 314), (240, 459), (336, 643), (430, 824)):
        img = Image.new("RGB", (1, h))
        for y in range(h):
            img.putpixel((0, y), tuple(round(a + (b - a) * y / (h - 1)) for a, b in zip(top, bottom)))
        img = img.resize((w, h))
        n = round(w * 0.6)
        img.paste(logo(n), ((w - n) // 2, round(h * 0.38 - n / 2)), logo(n))
        img.save(os.path.join(folder, f"side-{w}.bmp"))


def main():
    for name, kind in KINDS.items():
        with open(os.path.join(HERE, name + ".svg"), "w") as f:
            f.write(svg(**kind))
    os.makedirs(os.path.join(HERE, "png"), exist_ok=True)
    for n in (16, 24, 32, 48, 64, 128, 256, 512):
        save(png8(render("icon-small" if n <= 32 else "icon", n)), os.path.join(HERE, "png", f"rihtim-{n}.png"))
    save(png8(render("icon", 256)), os.path.join(WINRES, "icon.png"))
    save(png8(render("icon-tray", 256)), os.path.join(WINRES, "icon-tray.png"))
    ico(os.path.join(WINRES, "icon.ico"))
    icns(os.path.join(HERE, "icon.icns"))
    setup_images(os.path.join(HERE, "..", "..", "..", "installer", "windows", "images"))


if __name__ == "__main__":
    main()
