#!/bin/sh
# Regenerates testdata/images/jpeg, gif and bench with ImageMagick
# and Pillow (whose libjpeg-turbo also writes each JPEG's reference decode,
# NAME.ref.png). Run from this directory.
set -e
rm -rf jpeg gif src bench && mkdir -p jpeg gif src bench
convert -size 640x480 -seed 1 plasma: src/plasma.png
convert rose: -resize 200% src/rose.png
convert logo: -resize 25% src/logo.png
convert wizard: -resize 50% src/wizard.png
python3 -I - <<'PY'
from PIL import Image
import random
random.seed(1)
w, h = 61, 37
im = Image.new("RGB", (w, h))
im.putdata([((x * 255) // w, (y * 255) // h, random.randrange(256) if (x // 8 + y // 8) % 2 else 128) for y in range(h) for x in range(w)])
im.save("src/odd.png")
Image.new("RGB", (1, 1), (200, 30, 90)).save("src/one.png")
im.resize((9, 7)).save("src/tiny.png")
PY
python3 -I - <<'PY'
from PIL import Image
def save(name, src, mode="RGB", **kw):
    im = Image.open("src/" + src).convert(mode)
    im.save("jpeg/" + name + ".jpg", **kw)
for src in ["rose", "logo", "odd"]:
    for ss, tag in [(0, "444"), (1, "422"), (2, "420")]:
        save(f"{src}-{tag}", src + ".png", quality=90, subsampling=ss)
        save(f"{src}-{tag}-prog", src + ".png", quality=90, subsampling=ss, progressive=True)
for q in [1, 10, 50, 75, 95, 100]:
    save(f"rose-q{q}", "rose.png", quality=q)
save("rose-gray", "rose.png", "L", quality=85)
save("rose-gray-prog", "rose.png", "L", quality=85, progressive=True)
save("odd-gray", "odd.png", "L", quality=85)
save("rose-cmyk", "rose.png", "CMYK", quality=90)
save("rose-optimized", "rose.png", quality=80, optimize=True)
save("rose-rst-blocks", "rose.png", quality=80, restart_marker_blocks=3)
save("rose-rst-rows-prog", "rose.png", quality=80, subsampling=0, progressive=True, restart_marker_rows=1)
for ss, tag in [(0, "444"), (2, "420")]:
    for prog in [False, True]:
        Image.open("src/plasma.png").save(f"bench/{tag}{'-prog' if prog else ''}.jpg", quality=85, subsampling=ss, progressive=prog)
save("logo-rst-420-prog", "logo.png", quality=70, subsampling=2, progressive=True, restart_marker_blocks=5)
save("one", "one.png", quality=90)
save("tiny-420", "tiny.png", quality=90, subsampling=2)
save("tiny-420-prog", "tiny.png", quality=90, subsampling=2, progressive=True)
save("wizard-420", "wizard.png", quality=85)
PY
convert src/rose.png -quality 85 -sampling-factor 1x2 jpeg/rose-440.jpg
convert src/odd.png -quality 85 -sampling-factor 1x2 jpeg/odd-440.jpg
convert src/rose.png -quality 85 -sampling-factor 4x1 jpeg/rose-411.jpg
convert src/odd.png -quality 85 -sampling-factor 4x2 jpeg/odd-4x2.jpg
convert src/logo.png -quality 85 -sampling-factor 2x2 -interlace JPEG jpeg/logo-420-im-prog.jpg
convert src/rose.png -quality 90 -colorspace CMYK jpeg/rose-ycck.jpg
python3 -I - <<'PY'
from PIL import Image, ImageFile
import glob
ImageFile.LOAD_TRUNCATED_IMAGES = True
d = open("jpeg/rose-420.jpg", "rb").read()
open("jpeg/rose-420-cut.jpg", "wb").write(d[: len(d) * 6 // 10])
for f in sorted(glob.glob("jpeg/*.jpg")):
    Image.open(f).convert("RGB").save(f[:-4] + ".ref.png")
PY
convert src/wizard.png gif/wizard.gif
convert src/wizard.png -interlace GIF gif/wizard-interlaced.gif
convert src/logo.png -transparent white gif/logo-transparent.gif
convert src/rose.png -colors 16 gif/rose-16.gif
convert src/rose.png -colors 2 gif/rose-2.gif
convert src/odd.png -colors 64 -interlace GIF gif/odd-interlaced.gif
convert -dispose previous -delay 10 \( src/tiny.png -set page 140x92+30+20 \) \( src/rose.png -set page 140x92+0+0 \) -loop 0 gif/offset-anim.gif
rm -rf src
