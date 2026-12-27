package h264

// cabac is the arithmetic decoding engine of 9.3.1.2 and 9.3.3.2.
type cabac struct {
	b        []byte
	pos      int
	rng, val uint32
}

func (d *Decoder) cabacStart(r *bitReader) bool { return false }

func (d *Decoder) decodeMBCabac() bool { return false }

func (c *cabac) terminate() bool { return true }

func (c *cabac) overread() bool { return true }

func (d *Decoder) cabacTransform8x8() bool { return false }

func (d *Decoder) cabacQPDelta() int { return 0 }

func (d *Decoder) cabacPredMode() int { return -1 }

func (d *Decoder) cabacChromaPred() int { return -1 }

func (d *Decoder) cabacSubType() int { return -1 }

func (d *Decoder) cabacRefIdx(l, idx int) int { return -1 }

func (d *Decoder) cabacMVD(l, idx int) (int, int, bool) { return 0, 0, false }

func (d *Decoder) cabacCBP() int { return -1 }

func (d *Decoder) cabacResidual() bool { return false }
