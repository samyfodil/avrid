package kern

// paethLead is the pixels of the first row UnfilterPaethRows does before
// its kernel: row k of four starts the kernel at pixel paethLead-k, which
// leaves the pixel to its left and the two above-left in the row.
const paethLead = 4

// UnfilterPaethRows reverses PNG filter type 4 in place on rows (1 to 4)
// rows of len(prev) bytes, stride bytes apart in buf from buf[0]: each
// row was filtered against the one above it, and the first against prev.
//
// Paeth needs the reconstructed pixels left of and above each pixel, so a
// row is one long chain of dependent steps. With 3- or 4-byte pixels the
// kernel runs the rows' chains side by side instead, each row a pixel
// behind the one above it, in one vector of four pixels: the pixel above
// each is the one the row above finished on the step before.
func UnfilterPaethRows(buf []byte, stride, rows int, prev []byte, bpp int) {
	n := len(prev)
	if rows < 1 || rows > 4 || stride < n || len(buf) < (rows-1)*stride+n {
		panic("kern: UnfilterPaethRows outside its limits")
	}
	row := func(k int) []byte { return buf[k*stride : k*stride+n] }
	above := func(k int) []byte {
		if k == 0 {
			return prev
		}
		return row(k - 1)
	}
	// The kernel loads 4 bytes a pixel, so with 3-byte pixels it stops a
	// pixel short of the end.
	last := n/bpp - 1
	if bpp == 3 {
		last--
	}
	m := last - paethLead + 1
	if !paethRowsAsm || rows == 1 || bpp != 3 && bpp != 4 || m < 1 {
		for k := range rows {
			UnfilterPaeth(row(k), above(k), bpp)
		}
		return
	}
	for k := range rows {
		paethRef(row(k), above(k), bpp, 0, (paethLead-k)*bpp)
	}
	// Rows past the last read and write junk instead, without moving.
	var junk [16]byte
	for i := 0; i < m; i += chunk {
		var p [4]*byte
		for k := range p {
			p[k] = &junk[8]
			if k < rows {
				p[k] = &buf[k*stride+(paethLead-k+i)*bpp]
			}
		}
		unfilterPaeth4(p[0], p[1], p[2], p[3], &prev[(paethLead+i)*bpp], rows, min(chunk, m-i), bpp)
	}
	for k := range rows {
		paethRef(row(k), above(k), bpp, (paethLead+m-k)*bpp, n)
	}
}
