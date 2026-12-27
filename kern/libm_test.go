package kern

import (
	"math"
	"testing"
)

// TestLibmGlibc checks Cbrtf, Atan2f, Sinf, Cosf and Powf against glibc
// 2.39's cbrtf, atan2f, sinf, cosf and powf (the last three as x86-64
// runs them with FMA), at inputs among them where those are not correctly
// rounded.
func TestLibmGlibc(t *testing.T) {
	f := math.Float32frombits
	for _, c := range [...][2]uint32{
		{0x3ed30eb1, 0x3f3e8633},
		{0x3db4d7ec, 0x3ee3ff05},
		{0x3f800000, 0x3f800000},
		{0x41000000, 0x40000000},
		{0xc1d80000, 0xc0400000},
		{0x3a83126f, 0x3dcccccd},
		{0x0da24260, 0x2edbe6ff},
		{0x72177617, 0x5056e974},
		{0x3fec9911, 0x3f9d1695},
		{0x3fa13ffe, 0x3f8a3df0},
		{0x3fa76778, 0x3f8bfa8e},
		{0x3f84e551, 0x3f819c8f},
		{0x3f6a2724, 0x3f788004},
		{0x3f0e6b5e, 0x3f528c1c},
		{0x3ed6c029, 0x3f3fa10c},
		{0x3f4b7b36, 0x3f6d2360},
	} {
		if got := math.Float32bits(Cbrtf(f(c[0]))); got != c[1] {
			t.Errorf("Cbrtf(%v) = %#x, want %#x", f(c[0]), got, c[1])
		}
	}
	for _, c := range [...][3]uint32{
		{0x3f800000, 0x3f800000, 0x3f490fdb},
		{0xbf800000, 0xbf800000, 0xc016cbe4},
		{0x3f000000, 0xc0000000, 0x40396220},
		{0x00000000, 0xbf800000, 0x40490fdb},
		{0x40400000, 0x00000000, 0x3fc90fdb},
		{0x0da24260, 0x7149f2ca, 0x00000000},
		{0x3f181334, 0xbf25075f, 0x401968d0},
		{0xbf0393cf, 0x3e4f6de7, 0xbf9901d8},
		{0xbe836004, 0xbdbfa8dc, 0xbff5d3af},
		{0x3f6b13b3, 0xbd055421, 0x3fcd98ee},
		{0x3e18b8cf, 0x3f3ba941, 0x3e4d8830},
		{0x3ef52bab, 0x3f617cc0, 0x3efef38d},
		{0x3e459020, 0xbed385af, 0x402d19a2},
		{0x3f55b03c, 0xbf179015, 0x400c038e},
		{0xbf778382, 0xbeec586d, 0xc00109f6},
		{0xbd118664, 0x3eec07aa, 0xbd9d86b4},
	} {
		if got := math.Float32bits(Atan2f(f(c[0]), f(c[1]))); got != c[2] {
			t.Errorf("Atan2f(%v, %v) = %#x, want %#x", f(c[0]), f(c[1]), got, c[2])
		}
	}
	for _, c := range [...][3]uint32{
		{0xbec49809, 0xbebfcc70, 0x3f6d5bec},
		{0xbea9c91f, 0xbea6b0df, 0x3f720d81},
		{0x3e685696, 0x3e665992, 0x3f797051},
		{0x3fe61aad, 0x3f797051, 0xbe66598f},
		{0x4051ff7e, 0xbe0e8366, 0xbf7d8235},
		{0xbfb2b8c2, 0xbf7c1c5c, 0x3e31d0d7},
		{0x3f9a25c1, 0x3f6eff20, 0x3eb77c02},
		{0x3727c5ac, 0x3727c5ac, 0x3f800000},
		{0x3f000000, 0x3ef57744, 0x3f60a940},
		{0x42c80000, 0xbf01a12e, 0x3f5cc0ee},
		{0x447a0000, 0x3f53ae61, 0x3f0ff813},
		{0x49742400, 0xbeb33259, 0x3f6fcefd},
		{0xcf32d05e, 0xbf7cac5a, 0xbe248bfc},
		{0x3f490fdb, 0x3f3504f3, 0x3f3504f3},
	} {
		x := f(c[0])
		if got := math.Float32bits(Sinf(x)); got != c[1] {
			t.Errorf("Sinf(%v) = %#x, want %#x", x, got, c[1])
		}
		if got := math.Float32bits(Cosf(x)); got != c[2] {
			t.Errorf("Cosf(%v) = %#x, want %#x", x, got, c[2])
		}
	}
	for _, c := range [...][3]uint32{
		{0x3f8b95c2, 0x435c0000, 0x4d350512},
		{0x3f8b95c2, 0xc3740000, 0x303504d1},
		{0x3f9837f0, 0x42ec0000, 0x4e3504c7},
		{0x3f9837f0, 0xc3fa8000, 0x00d745de},
		{0x41200000, 0xbf200000, 0x3e72d424},
		{0x40000000, 0xc0400000, 0x3e000000},
	} {
		if got := math.Float32bits(Powf(f(c[0]), f(c[1]))); got != c[2] {
			t.Errorf("Powf(%v, %v) = %#x, want %#x", f(c[0]), f(c[1]), got, c[2])
		}
	}
}
