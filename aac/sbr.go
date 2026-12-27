package aac

// sbrContext is one element's spectral band replication state.
type sbrContext struct{}

func newSBR(typ int) *sbrContext { return &sbrContext{} }

func (s *sbrContext) decodeExtension(m *m4aConfig, r *bitReader, crc bool, cnt, idAAC int) {}

func (s *sbrContext) apply(m *m4aConfig, idAAC int, l, r []float32) {}
