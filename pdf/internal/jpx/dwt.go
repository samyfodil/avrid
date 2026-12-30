package jpx

// The inverse discrete wavelet transforms (T.800 Annex F): at each
// resolution, rows then columns (2D_SR, F.3.2), each by lifting over a
// signal extended symmetrically (F.3.7). A signal of n samples, its low
// ones at parity cas, is lifted interleaved in t: sample j at
// t[(j+1)*g:], g signals side by side, with room for one mirrored sample
// at each end.

const colGroup = 8

// 9/7 lifting constants (T.800 Table F.4).
const (
	alpha97 = -1.586134342059924
	beta97  = -0.052980118572961
	gamma97 = 0.882911075530934
	delta97 = 0.443506852043971
	k97     = 1.230174104914001

	highScale97 = 1.625732422
)

type sample interface{ ~int32 | ~float32 }

// load puts n samples of g signals, nl low then the high, from src rows
// of stride st into t in interleaved order.
func load[T sample](t, src []T, n, nl, cas, g, st int) {
	for y := range n {
		j := cas + 2*y
		if y >= nl {
			j = 1 - cas + 2*(y-nl)
		}
		copy(t[(j+1)*g:(j+2)*g], src[y*st:y*st+g])
	}
}

func ext[T sample](t []T, n, g int) {
	copy(t[:g], t[2*g:3*g])
	copy(t[(n+1)*g:(n+2)*g], t[(n-1)*g:n*g])
}

func inter53(t []int32, n, cas, g int) {
	if n == 1 {
		if cas == 1 {
			for k := range g {
				t[g+k] /= 2
			}
		}
		return
	}
	ext(t, n, g)
	for j := cas; j < n; j += 2 {
		a, c, e := t[j*g:(j+1)*g], t[(j+1)*g:(j+2)*g], t[(j+2)*g:(j+3)*g]
		for k := range c {
			c[k] -= (a[k] + e[k] + 2) >> 2
		}
	}
	ext(t, n, g)
	for j := 1 - cas; j < n; j += 2 {
		a, c, e := t[j*g:(j+1)*g], t[(j+1)*g:(j+2)*g], t[(j+2)*g:(j+3)*g]
		for k := range c {
			c[k] += (a[k] + e[k]) >> 1
		}
	}
}

func lift97(t []float32, n, j0, g int, c float32) {
	ext(t, n, g)
	for j := j0; j < n; j += 2 {
		a, m, e := t[j*g:(j+1)*g], t[(j+1)*g:(j+2)*g], t[(j+2)*g:(j+3)*g]
		for k := range m {
			m[k] -= float32(c * (a[k] + e[k]))
		}
	}
}

func inter97(t []float32, n, cas, g int) {
	if n == 1 {
		if cas == 1 {
			for k := range g {
				t[g+k] /= 2
			}
		}
		return
	}
	for j := range n {
		// OpenJPEG scales the high band by this, not 2/K, with the band
		// gains left out of its step sizes (opj_v8dwt_decode); Chrome
		// shows its rounding.
		s := float32(highScale97)
		if (j+cas)&1 == 0 {
			s = k97
		}
		m := t[(j+1)*g : (j+2)*g]
		for k := range m {
			m[k] *= s
		}
	}
	lift97(t, n, cas, g, delta97)
	lift97(t, n, 1-cas, g, gamma97)
	lift97(t, n, cas, g, beta97)
	lift97(t, n, 1-cas, g, alpha97)
}

// idwt inverts the transform of tile-component tc in buf, of stride st.
func idwt[T sample](ts *tileState, buf []T, st int, tc *tcomp, inter func([]T, int, int, int)) {
	var tmp []T
	for r := 1; r <= tc.cp.nl; r++ {
		rs, lr := &ts.res[tc.res0+r], &ts.res[tc.res0+r-1]
		w, h := int(rs.x1-rs.x0), int(rs.y1-rs.y0)
		lw, lh := int(lr.x1-lr.x0), int(lr.y1-lr.y0)
		if w == 0 || h == 0 {
			continue
		}
		if n := (max(w, h) + 2) * colGroup; cap(tmp) < n {
			tmp = make([]T, n)
		}
		cx, cy := int(rs.x0&1), int(rs.y0&1)
		t := tmp[:w+2]
		for y := range h {
			row := buf[y*st : y*st+w]
			if w == 1 {
				t[1] = row[0]
			} else {
				for i := range lw {
					t[1+cx+2*i] = row[i]
				}
				for i := range w - lw {
					t[2-cx+2*i] = row[lw+i]
				}
			}
			inter(t, w, cx, 1)
			copy(row, t[1:w+1])
		}
		for x := 0; x < w; x += colGroup {
			g := min(colGroup, w-x)
			t := tmp[:(h+2)*g]
			load(t, buf[x:], h, lh, cy, g, st)
			inter(t, h, cy, g)
			for y := range h {
				copy(buf[y*st+x:y*st+x+g], t[(y+1)*g:(y+2)*g])
			}
		}
	}
}

func idwt53(ts *tileState, buf []int32, st int, tc *tcomp) { idwt(ts, buf, st, tc, inter53) }

func idwt97(ts *tileState, buf []float32, st int, tc *tcomp) { idwt(ts, buf, st, tc, inter97) }
