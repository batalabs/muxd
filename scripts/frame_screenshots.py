"""Put the README screenshots in a window frame.

Reads the unframed captures in assets/screenshots/raw/ and writes framed copies
to assets/screenshots/. Terminal captures get a terminal window; dashboard
captures get a browser window with an address bar. The frame has rounded
corners and a soft shadow on a transparent background, so it reads well on
GitHub's light and dark themes.

Usage: python scripts/frame_screenshots.py
Needs Pillow 10.1 or newer.
"""
from pathlib import Path

from PIL import Image, ImageDraw, ImageFilter, ImageFont

ROOT = Path(__file__).resolve().parent.parent
RAW = ROOT / "assets" / "screenshots" / "raw"
OUT = ROOT / "assets" / "screenshots"

DARK = {"bar": (40, 42, 47), "line": (62, 64, 70), "pill": (28, 30, 34), "text": (170, 172, 178)}
LIGHT = {"bar": (233, 233, 236), "line": (205, 205, 210), "pill": (255, 255, 255), "text": (95, 97, 104)}
LIGHTS = [(255, 95, 87), (254, 188, 46), (40, 200, 64)]


def font(size: int) -> ImageFont.ImageFont:
    for name in ("segoeui.ttf", "SFNS.ttf", "Inter-Regular.ttf", "DejaVuSans.ttf", "Arial.ttf"):
        try:
            return ImageFont.truetype(name, size)
        except OSError:
            continue
    return ImageFont.load_default(size)


def frame(shot: Image.Image, title: str, browser: bool, theme: dict) -> Image.Image:
    w, h = shot.size
    s = w / 1000  # scale the chrome with the capture's resolution
    bar = round(38 * s)
    radius = round(11 * s)
    pad = round(36 * s)
    win_w, win_h = w, h + bar

    window = Image.new("RGBA", (win_w, win_h), theme["bar"] + (255,))
    window.paste(shot.convert("RGBA"), (0, bar))
    draw = ImageDraw.Draw(window)
    draw.line([(0, bar - 1), (win_w, bar - 1)], fill=theme["line"], width=max(1, round(s)))
    r = round(6 * s)
    for i, color in enumerate(LIGHTS):
        cx, cy = round(20 * s) + i * round(20 * s), bar // 2
        draw.ellipse([cx - r, cy - r, cx + r, cy + r], fill=color)
    f = font(round(13 * s))
    if browser:
        pill_w, pill_h = round(360 * s), round(24 * s)
        x0, y0 = (win_w - pill_w) // 2, (bar - pill_h) // 2
        draw.rounded_rectangle([x0, y0, x0 + pill_w, y0 + pill_h], radius=pill_h // 2, fill=theme["pill"], outline=theme["line"])
        draw.text((win_w // 2, bar // 2), title, font=f, fill=theme["text"], anchor="mm")
    else:
        draw.text((win_w // 2, bar // 2), title, font=f, fill=theme["text"], anchor="mm")

    mask = Image.new("L", (win_w, win_h), 0)
    ImageDraw.Draw(mask).rounded_rectangle([0, 0, win_w - 1, win_h - 1], radius=radius, fill=255)
    window.putalpha(mask)
    edge = ImageDraw.Draw(window)
    edge.rounded_rectangle([0, 0, win_w - 1, win_h - 1], radius=radius, outline=theme["line"] + (255,), width=max(1, round(s)))

    canvas = Image.new("RGBA", (win_w + 2 * pad, win_h + 2 * pad), (0, 0, 0, 0))
    shadow = Image.new("RGBA", canvas.size, (0, 0, 0, 0))
    ImageDraw.Draw(shadow).rounded_rectangle(
        [pad, pad + round(8 * s), pad + win_w, pad + win_h + round(8 * s)], radius=radius, fill=(0, 0, 0, 110))
    canvas = Image.alpha_composite(canvas, shadow.filter(ImageFilter.GaussianBlur(round(14 * s))))
    canvas.alpha_composite(window, (pad, pad))
    return canvas


def main() -> None:
    shots = sorted(RAW.glob("*.png"))
    if not shots:
        raise SystemExit(f"no captures in {RAW}")
    for path in shots:
        name = path.stem
        browser = name.startswith("dashboard")
        theme = LIGHT if name.endswith("-light") else DARK
        title = "localhost:4097" if browser else "muxd"
        framed = frame(Image.open(path), title, browser, theme)
        framed.save(OUT / path.name, optimize=True)
        print(f"framed {path.name} -> {framed.size[0]}x{framed.size[1]}")


if __name__ == "__main__":
    main()
