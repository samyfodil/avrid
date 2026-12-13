package kern

const unindexAsm = true

// selectAsm is false: the select predictor, mode 11, is faster in Go on
// the M4 than through vector lanes.
const selectAsm = false
