// Package aac decodes MPEG-4 AAC as Chrome 143 does with its bundled
// FFmpeg's float aac decoder on x86-64: AAC Main, LC and LTP, HE-AAC
// (SBR), HE-AACv2 (PS), and ER AAC LD and ELD, from an
// AudioSpecificConfig or ADTS headers. Its arithmetic follows the order of
// the SSE, AVX and FMA3 code FFmpeg runs there, so the samples are
// Chrome's on every CPU.
package aac
