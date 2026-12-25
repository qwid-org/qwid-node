#!/usr/bin/env python3
"""Makes the app's launcher icon from the website's mark (www2/brand.css,
.brand-mark: three dots and a larger clay one, joined, tilted -12 degrees) on
the site's paper ground. Run from anywhere; needs Pillow.

Writes, under mobile/app: the adaptive icon (vector foreground, monochrome
layer for themed icons, background colour) and its bitmap sizes for
Android, the iOS and macOS icon sets, the icons of the Windows program and the
Linux window, and store/icon-512.png for the store listing."""
import json
import os
from PIL import Image, ImageDraw

APP = os.path.join(os.path.dirname(os.path.abspath(__file__)), '..', 'app')
R = os.path.join(APP, 'android/app/src/main/res')
PAPER, INK, CLAY = '#EFE6D6', '#24201D', '#98472F'
# The mark in a unit square (the same numbers as BrandMark in lib/theme.dart).
BARS = [(0.18, 0.14, 0.24, 0.70), (0.18, 0.65, 0.74, 0.71)]
DOTS = [(0.20, 0.20, 0.15), (0.70, 0.20, 0.15), (0.20, 0.70, 0.15)]
CLAY_DOT = (0.75, 0.75, 0.20)

# Adaptive icon: a 108dp canvas, the mark in a 50dp box in the middle, inside
# the 66dp zone no launcher mask cuts.
B = 50.0
O = (108 - B) / 2


def circle(cx, cy, r):
    cx, cy, r = O + cx * B, O + cy * B, r * B
    return f"M{cx-r:.2f},{cy:.2f}a{r:.2f},{r:.2f} 0 1,0 {2*r:.2f},0a{r:.2f},{r:.2f} 0 1,0 {-2*r:.2f},0z"


def rect(x0, y0, x1, y1):
    return f"M{O+x0*B:.2f},{O+y0*B:.2f}H{O+x1*B:.2f}V{O+y1*B:.2f}H{O+x0*B:.2f}z"


def vector(dark, clay):
    d = " ".join([rect(*b) for b in BARS] + [circle(*c) for c in DOTS])
    return f'''<?xml version="1.0" encoding="utf-8"?>
<!-- The QWID mark of the website (www2/brand.css, .brand-mark): three dots
     and a larger clay one, joined, tilted. Made by mobile/build/icon.py. -->
<vector xmlns:android="http://schemas.android.com/apk/res/android"
    android:width="108dp" android:height="108dp"
    android:viewportWidth="108" android:viewportHeight="108">
    <group android:pivotX="54" android:pivotY="54" android:rotation="-12">
        <path android:fillColor="{dark}" android:pathData="{d}" />
        <path android:fillColor="{clay}" android:pathData="{circle(*CLAY_DOT)}" />
    </group>
</vector>
'''


def bitmap(size, box, radius):
    """Paper ground with corners rounded by `radius` of the side; the mark in a
    centred box of `box` of the side."""
    k = 4
    n = size * k
    mark = Image.new('RGBA', (n, n), (0, 0, 0, 0))
    d = ImageDraw.Draw(mark)
    b = n * box
    o = (n - b) / 2
    for x0, y0, x1, y1 in BARS:
        d.rectangle([o + x0 * b, o + y0 * b, o + x1 * b, o + y1 * b], fill=INK)
    for cx, cy, r in DOTS + [CLAY_DOT]:
        fill = CLAY if (cx, cy, r) == CLAY_DOT else INK
        d.ellipse([o + (cx - r) * b, o + (cy - r) * b, o + (cx + r) * b, o + (cy + r) * b], fill=fill)
    mark = mark.rotate(12, resample=Image.BICUBIC)  # PIL turns counter-clockwise: the site's -12deg
    ground = Image.new('RGBA', (n, n), (0, 0, 0, 0))
    ImageDraw.Draw(ground).rounded_rectangle([0, 0, n - 1, n - 1], radius=int(n * radius), fill=PAPER)
    return Image.alpha_composite(ground, mark).resize((size, size), Image.LANCZOS)


def write(path, text):
    os.makedirs(os.path.dirname(path), exist_ok=True)
    with open(path, 'w') as f:
        f.write(text)


write(f'{R}/drawable/ic_launcher_foreground.xml', vector(INK, CLAY))
write(f'{R}/drawable/ic_launcher_monochrome.xml', vector('#000000', '#000000'))
write(f'{R}/values/ic_launcher_background.xml',
      f'<?xml version="1.0" encoding="utf-8"?>\n<resources>\n    <color name="ic_launcher_background">{PAPER}</color>\n</resources>\n')
write(f'{R}/mipmap-anydpi-v26/ic_launcher.xml', '''<?xml version="1.0" encoding="utf-8"?>
<adaptive-icon xmlns:android="http://schemas.android.com/apk/res/android">
    <background android:drawable="@color/ic_launcher_background" />
    <foreground android:drawable="@drawable/ic_launcher_foreground" />
    <monochrome android:drawable="@drawable/ic_launcher_monochrome" />
</adaptive-icon>
''')
for name, px in [('mdpi', 48), ('hdpi', 72), ('xhdpi', 96), ('xxhdpi', 144), ('xxxhdpi', 192)]:
    bitmap(px, 0.62, 0.22).save(f'{R}/mipmap-{name}/ic_launcher.png')
# iOS: every size its asset catalog names, square and opaque (iOS rounds the
# corners itself and refuses an icon with transparency).
IOS = os.path.join(APP, 'ios/Runner/Assets.xcassets/AppIcon.appiconset')
with open(os.path.join(IOS, 'Contents.json')) as f:
    for image in json.load(f)['images']:
        px = round(float(image['size'].split('x')[0]) * int(image['scale'].rstrip('x')))
        bitmap(px, 0.62, 0.0).convert('RGB').save(os.path.join(IOS, image['filename']))
# macOS: every size its asset catalog names, with rounded corners of its own.
MACOS = os.path.join(APP, 'macos/Runner/Assets.xcassets/AppIcon.appiconset')
with open(os.path.join(MACOS, 'Contents.json')) as f:
    for image in json.load(f)['images']:
        px = round(float(image['size'].split('x')[0]) * int(image['scale'].rstrip('x')))
        bitmap(px, 0.62, 0.22).save(os.path.join(MACOS, image['filename']))
# Windows: one file with every size the system picks from.
SIZES = [16, 24, 32, 48, 64, 128, 256]
bitmap(256, 0.62, 0.22).save(os.path.join(APP, 'windows/runner/resources/app_icon.ico'),
                             sizes=[(n, n) for n in SIZES],
                             append_images=[bitmap(n, 0.62, 0.22) for n in SIZES[:-1]])
LINUX = os.path.join(APP, 'linux/runner/resources')
os.makedirs(LINUX, exist_ok=True)
bitmap(256, 0.62, 0.22).save(os.path.join(LINUX, 'app_icon.png'))
os.makedirs(os.path.join(APP, 'store'), exist_ok=True)
bitmap(512, 0.62, 0.0).convert('RGB').save(os.path.join(APP, 'store/icon-512.png'))  # square: the store rounds it
