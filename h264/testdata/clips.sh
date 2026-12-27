#!/bin/bash
# Makes the test clips and their per-frame MD5s with ffmpeg and libx264:
# run from this directory. The MD5s are what FFmpeg's own decoder gives.
set -e

clip() {
	local name=$1 size=$2 n=$3 opts=$4
	shift 4
	ffmpeg -hide_banner -loglevel error -y -f lavfi -i "testsrc2=s=$size:r=25,noise=alls=12:allf=t+u" \
		-frames:v "$n" "$@" -c:v libx264 -x264-params "$opts" \
		-bsf:v h264_metadata=aud=insert -f h264 "$name.264"
	ffmpeg -hide_banner -loglevel error -y -threads 1 -i "$name.264" -fps_mode passthrough -f framemd5 "$name.md5"
}

clip base 176x144 12 "keyint=6:bframes=0:cabac=0:ref=1:weightp=0:8x8dct=0" -profile:v baseline
clip base_refs 160x96 20 "keyint=30:bframes=0:cabac=0:ref=4:weightp=0:8x8dct=0" -profile:v baseline
clip base_slices 160x96 8 "keyint=30:bframes=0:cabac=0:ref=2:slices=3:weightp=0:8x8dct=0" -profile:v baseline
clip base_odd 98x62 8 "keyint=30:bframes=0:cabac=0:ref=1:weightp=0:8x8dct=0" -profile:v baseline
clip base_nodeblock 128x96 8 "keyint=30:bframes=0:cabac=0:ref=1:no-deblock=1:weightp=0:8x8dct=0" -profile:v baseline
clip base_deblock 128x96 8 "keyint=30:bframes=0:cabac=0:ref=1:deblock=3,-2:weightp=0:8x8dct=0:qp=36" -profile:v baseline

clip main_p 112x80 10 "keyint=8:bframes=0:cabac=1:ref=1:weightp=0:8x8dct=0" -profile:v main
clip main_refs 112x80 16 "keyint=16:bframes=0:cabac=1:ref=4:weightp=0:8x8dct=0" -profile:v main
clip main_slices 112x80 8 "keyint=8:bframes=0:cabac=1:ref=2:slices=3:8x8dct=0" -profile:v main
clip main_odd 98x62 8 "keyint=8:bframes=0:cabac=1:ref=1:8x8dct=0" -profile:v main
clip main_b 112x80 13 "keyint=13:bframes=2:b-pyramid=none:cabac=1:ref=2:weightb=0:weightp=0:direct=spatial:8x8dct=0" -profile:v main
clip main_btemporal 112x80 13 "keyint=13:bframes=2:b-pyramid=none:cabac=1:ref=2:weightb=0:weightp=0:direct=temporal:8x8dct=0" -profile:v main
clip main_bpyramid 112x80 17 "keyint=17:bframes=3:b-pyramid=normal:cabac=1:ref=3:weightb=1:weightp=2:direct=auto:8x8dct=0" -profile:v main
clip main_weightp 112x80 10 "keyint=10:bframes=0:cabac=1:ref=3:weightp=2:8x8dct=0" -profile:v main -vf "fade=in:0:8"
clip cavlc_b 112x80 13 "keyint=13:bframes=2:b-pyramid=normal:cabac=0:ref=3:weightb=1:direct=temporal:8x8dct=0" -profile:v main
clip high_8x8 112x80 13 "keyint=13:bframes=2:cabac=1:ref=3:8x8dct=1:weightb=1" -profile:v high
clip high_cavlc8x8 112x80 13 "keyint=13:bframes=2:cabac=0:ref=3:8x8dct=1:weightb=1" -profile:v high
clip high_cqm 112x80 10 "keyint=10:bframes=2:cabac=1:ref=2:8x8dct=1:cqm=jvt" -profile:v high
clip high_cqmcavlc 112x80 10 "keyint=10:bframes=2:cabac=0:ref=2:8x8dct=1:cqm=jvt" -profile:v high
clip high_irefresh 112x80 16 "keyint=8:bframes=0:cabac=1:ref=1:8x8dct=1:intra-refresh=1" -profile:v high
clip high_mbaff 112x96 9 "keyint=9:bframes=2:cabac=1:ref=3:8x8dct=1:interlaced=1:weightb=1" -profile:v high
clip main_mbaffcavlc 112x96 9 "keyint=9:bframes=2:cabac=0:ref=2:interlaced=1:bff=1:direct=temporal:8x8dct=0" -profile:v main

clip high10 112x80 13 "keyint=13:bframes=2:cabac=1:ref=3:8x8dct=1:weightp=2" -pix_fmt yuv420p10le
clip high422 112x80 10 "keyint=10:bframes=2:cabac=1:ref=2:8x8dct=1" -pix_fmt yuv422p
clip high422_10 112x80 10 "keyint=10:bframes=2:cabac=0:ref=2:8x8dct=1" -pix_fmt yuv422p10le
clip high444 112x80 13 "keyint=13:bframes=2:cabac=1:ref=3:8x8dct=1:weightb=1" -pix_fmt yuv444p
clip high444_cavlc 112x80 13 "keyint=13:bframes=2:cabac=0:ref=3:8x8dct=1" -pix_fmt yuv444p
clip high444_10 112x80 8 "keyint=8:bframes=1:cabac=1:ref=2" -pix_fmt yuv444p10le
clip lossless 64x48 5 "keyint=5:bframes=1:cabac=0:qp=0:8x8dct=0" -pix_fmt yuv420p
clip lossless444 64x48 5 "keyint=5:bframes=1:cabac=1:qp=0:8x8dct=1" -pix_fmt yuv444p
clip gray 112x80 10 "keyint=10:bframes=2:cabac=1:ref=2" -pix_fmt gray
