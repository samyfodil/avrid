package vp9

import "testing"

// TestTxRows checks that the first eob coefficients of every scan lie in
// the rows txRows gives.
func TestTxRows(t *testing.T) {
	for tx := range 4 {
		n := 4 << tx
		for txType := range 4 {
			scan, _ := scanOf(tx, txType)
			last := 0
			for eob := 1; eob <= n*n; eob++ {
				last = max(last, int(scan[eob-1])/n)
				if k := txRows(tx, txType, eob); last >= k {
					t.Fatalf("tx %d type %d eob %d: row %d, txRows %d", tx, txType, eob, last, k)
				}
			}
		}
	}
}
