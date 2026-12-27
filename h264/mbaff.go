package h264

func (d *Decoder) fillNeighboursMBAFF() { d.loadCaches() }

func (s *slice) diagonalMBAFF(idx, part, l int) (int8, mvec) {
	return refNA, mvec{}
}
