#!/bin/bash
# Makes the test clips and their per-frame MD5s with ffmpeg and libvpx:
# run from this directory. The MD5s are what libvpx decodes
# (ffmpeg -c:v libvpx-vp9 -f framemd5).
set -e

clip() {
	local name=$1 size=$2 n=$3
	shift 3
	ffmpeg -hide_banner -loglevel error -y -f lavfi -i "testsrc2=s=$size:r=25,noise=alls=10:allf=t+u" \
		-frames:v "$n" -c:v libvpx-vp9 "$@" -f ivf "$name.ivf"
	ffmpeg -hide_banner -loglevel error -y -threads 1 -c:v libvpx-vp9 -i "$name.ivf" -fps_mode passthrough -f framemd5 "$name.md5"
}

clip intra 64x64 1 -b:v 200k
clip basic 176x144 10 -b:v 300k -g 30 -deadline good -cpu-used 4
clip odd 98x62 8 -b:v 200k -deadline good -cpu-used 2
clip q_low 96x64 6 -crf 4 -b:v 0 -cpu-used 4
clip q_high 96x64 6 -crf 63 -b:v 0 -cpu-used 4
clip rt 160x96 12 -b:v 200k -deadline realtime -cpu-used 8
clip slow 128x80 8 -b:v 200k -deadline good -cpu-used 0
clip altref 128x96 20 -b:v 250k -auto-alt-ref 1 -lag-in-frames 12 -cpu-used 4
clip errres 128x96 10 -b:v 200k -error-resilient 1 -cpu-used 4
clip parallel 128x96 10 -b:v 200k -frame-parallel 1 -cpu-used 4
clip lossless 64x48 4 -lossless 1 -cpu-used 4
clip tiles 528x96 6 -b:v 400k -tile-columns 2 -tile-rows 2 -threads 4 -cpu-used 5
clip rowmt 528x80 6 -b:v 400k -tile-columns 1 -row-mt 1 -threads 4 -cpu-used 5
clip aq1 128x96 8 -b:v 200k -aq-mode 1 -cpu-used 4
clip aq3 160x96 12 -b:v 200k -aq-mode 3 -deadline realtime -cpu-used 6
clip screen 128x96 8 -b:v 200k -tune-content 1 -cpu-used 4
clip p1_422 96x64 6 -b:v 200k -pix_fmt yuv422p -cpu-used 4
clip p1_440 96x64 6 -b:v 200k -pix_fmt yuv440p -cpu-used 4
clip p1_444 96x64 6 -b:v 200k -pix_fmt yuv444p -cpu-used 4
clip p2_10 96x64 6 -b:v 200k -pix_fmt yuv420p10le -cpu-used 4
clip p2_12 96x64 6 -b:v 200k -pix_fmt yuv420p12le -cpu-used 4
clip p3_422_10 96x64 6 -b:v 200k -pix_fmt yuv422p10le -cpu-used 4
clip p3_444_12 90x58 6 -b:v 200k -pix_fmt yuv444p12le -cpu-used 4
clip p3_440_10 96x64 6 -b:v 200k -pix_fmt yuv440p10le -cpu-used 4
clip lossless_444 48x32 3 -lossless 1 -pix_fmt yuv444p -cpu-used 4
clip lossless_10 48x32 3 -lossless 1 -pix_fmt yuv420p10le -cpu-used 4
clip wide 16384x16 2 -b:v 100k -deadline realtime -cpu-used 8
