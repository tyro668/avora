#!/usr/bin/env python3
"""Render the shared SVG mark into desktop, macOS, and Windows icon resources.

Requires rsvg-convert and Pillow (plus iconutil on macOS for AppIcon.icns).
Run from any working directory.
"""

from copy import deepcopy
from io import BytesIO
from pathlib import Path
import shutil
import subprocess
import tempfile
import xml.etree.ElementTree as ET

from PIL import Image


ROOT = Path(__file__).resolve().parents[1]
BRAND = ROOT / "desktop/assets/brand"
SOURCE = BRAND / "avora.svg"
MAC_ICNS = ROOT / "packaging/macos/AppIcon.icns"
WINDOWS_ICO = ROOT / "packaging/windows/app_icon.ico"
SVG_NS = "http://www.w3.org/2000/svg"


def render(svg: bytes, size: int) -> bytes:
    return subprocess.run(
        ["rsvg-convert", "--width", str(size), "--height", str(size)],
        input=svg,
        capture_output=True,
        check=True,
    ).stdout


def template_svg(source: bytes) -> bytes:
    ET.register_namespace("", SVG_NS)
    root = ET.fromstring(source)
    mark = root.find(f"{{{SVG_NS}}}g[@id='mark']")
    if mark is None:
        raise ValueError("logo SVG has no mark group")
    output = ET.Element(f"{{{SVG_NS}}}svg", {"viewBox": "0 0 128 128"})
    copied = deepcopy(mark)
    for element in copied.iter():
        for key in ("fill", "stroke"):
            if element.get(key) == "#FFFFFF":
                element.set(key, "#000000")
    output.append(copied)
    return ET.tostring(output, encoding="utf-8", xml_declaration=True)


def save_ico(source: bytes, destination: Path, sizes: list[int]) -> None:
    image = Image.open(BytesIO(render(source, 512))).convert("RGBA")
    destination.parent.mkdir(parents=True, exist_ok=True)
    image.save(destination, format="ICO", sizes=[(size, size) for size in sizes])


def save_icns(source: bytes, destination: Path) -> None:
    if shutil.which("iconutil") is None:
        return
    with tempfile.TemporaryDirectory() as tmp:
        iconset = Path(tmp) / "AppIcon.iconset"
        iconset.mkdir()
        entries = [
            ("icon_16x16.png", 16),
            ("icon_16x16@2x.png", 32),
            ("icon_32x32.png", 32),
            ("icon_32x32@2x.png", 64),
            ("icon_128x128.png", 128),
            ("icon_128x128@2x.png", 256),
            ("icon_256x256.png", 256),
            ("icon_256x256@2x.png", 512),
            ("icon_512x512.png", 512),
            ("icon_512x512@2x.png", 1024),
        ]
        rendered: dict[int, bytes] = {}
        for filename, size in entries:
            data = rendered.setdefault(size, render(source, size))
            (iconset / filename).write_bytes(data)
        destination.parent.mkdir(parents=True, exist_ok=True)
        subprocess.run(
            ["iconutil", "-c", "icns", str(iconset), "-o", str(destination)],
            check=True,
        )


def main() -> None:
    source = SOURCE.read_bytes()
    mark = template_svg(source)

    (BRAND / "tray_mark.svg").write_bytes(mark)
    (BRAND / "tray_mark@2x.png").write_bytes(render(mark, 36))
    (BRAND / "avora_mark.png").write_bytes(render(source, 128))
    (BRAND / "app_icon_512.png").write_bytes(render(source, 512))

    save_icns(source, MAC_ICNS)
    save_ico(source, WINDOWS_ICO, [16, 24, 32, 48, 64, 128, 256])


if __name__ == "__main__":
    main()
