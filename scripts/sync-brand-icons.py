#!/usr/bin/env python3
"""
Generate canonical Nisoo Warm-Window House ('oo') raster icons from the single
neutral-charcoal / warm-paper palette matching go/webui/public/favicon.svg.

Outputs:
  - desktop/assets/nisoo.ico (multi-size 16..256px Windows app & tray icon)
  - desktop/assets/erdai.ico (synced copy so legacy paths never show old '二' glyph)
  - desktop/build/appicon.png (512x512 Wails app icon if directory exists or created)
"""
from pathlib import Path
from PIL import Image, ImageDraw

REPO_ROOT = Path(__file__).resolve().parent.parent


def render_warm_window_icon(size: int = 512) -> Image.Image:
    # Render at 4x supersampling for crisp anti-aliased edges at small tray sizes
    scale = 4
    w = size * scale
    img = Image.new("RGBA", (w, w), (0, 0, 0, 0))
    draw = ImageDraw.Draw(img)

    def u(val: float) -> float:
        return val / 64.0 * w

    # 1. Neutral charcoal rounded tile (no indigo/purple)
    pad = u(2)
    radius = u(16)
    draw.rounded_rectangle(
        [pad, pad, w - pad, w - pad],
        radius=radius,
        fill=(26, 24, 21, 255),
        outline=(64, 58, 50, 255),
        width=max(2, int(round(u(1.6)))),
    )

    # Subtle top-left warm paper sheen overlay
    sheen = Image.new("RGBA", (w, w), (0, 0, 0, 0))
    sdraw = ImageDraw.Draw(sheen)
    sdraw.ellipse([u(-10), u(-14), u(48), u(36)], fill=(239, 230, 213, 18))
    mask = Image.new("L", (w, w), 0)
    ImageDraw.Draw(mask).rounded_rectangle([pad, pad, w - pad, w - pad], radius=radius, fill=255)
    img.paste(sheen, (0, 0), mask)
    draw = ImageDraw.Draw(img)

    # 2. Warm-paper roof gable
    roof_w = max(4, int(round(u(4.4))))
    p1 = (u(13), u(31.5))
    p2 = (u(32), u(14.5))
    p3 = (u(51), u(31.5))
    draw.line([p1, p2, p3], fill=(239, 230, 213, 255), width=roof_w, joint="curve")
    cap_r = roof_w / 2.0
    for px, py in (p1, p2, p3):
        draw.ellipse([px - cap_r, py - cap_r, px + cap_r, py + cap_r], fill=(239, 230, 213, 255))

    # 3. Cozy house body
    draw.rounded_rectangle(
        [u(17.5), u(30), u(46.5), u(50.5)],
        radius=u(7.5),
        fill=(31, 27, 23, 255),
        outline=(200, 188, 171, 255),
        width=max(2, int(round(u(2.2)))),
    )

    # 4. Warm glowing double circular windows ("oo")
    for cx in (26.5, 37.5):
        cy = 40.2
        # Soft outer glow ring
        gr = u(6.2)
        draw.ellipse([u(cx) - gr, u(cy) - gr, u(cx) + gr, u(cy) + gr], fill=(245, 158, 11, 55))
        # Amber body
        r = u(4.6)
        draw.ellipse([u(cx) - r, u(cy) - r, u(cx) + r, u(cy) + r], fill=(245, 166, 35, 255))
        # Bright warm cream core
        r2 = u(3.3)
        draw.ellipse([u(cx - 0.4) - r2, u(cy - 0.4) - r2, u(cx - 0.4) + r2, u(cy - 0.4) + r2], fill=(253, 230, 138, 255))
        # Crisp specular highlight dot
        hr = u(1.2)
        draw.ellipse([u(cx - 1.3) - hr, u(cy - 1.3) - hr, u(cx - 1.3) + hr, u(cy - 1.3) + hr], fill=(255, 255, 255, 255))

    return img.resize((size, size), Image.Resampling.LANCZOS)


def main() -> None:
    master = render_warm_window_icon(512)
    ico_sizes = [(16, 16), (24, 24), (32, 32), (48, 48), (64, 64), (128, 128), (256, 256)]

    assets_dir = REPO_ROOT / "desktop" / "assets"
    assets_dir.mkdir(parents=True, exist_ok=True)
    for name in ("nisoo.ico", "erdai.ico"):
        out = assets_dir / name
        master.save(out, format="ICO", sizes=ico_sizes)
        print(f"wrote {out.relative_to(REPO_ROOT)} ({out.stat().st_size} bytes)")

    wails_build_dir = REPO_ROOT / "desktop" / "build"
    wails_build_dir.mkdir(parents=True, exist_ok=True)
    appicon_png = wails_build_dir / "appicon.png"
    master.save(appicon_png, format="PNG")
    print(f"wrote {appicon_png.relative_to(REPO_ROOT)} ({appicon_png.stat().st_size} bytes)")


if __name__ == "__main__":
    main()
