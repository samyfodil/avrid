package host

import (
	"reflect"
	"testing"
)

// TestDialogFilters checks the filters a dialog offers: its types' by
// their names or extensions, then all files unless NoAllFiles, which a
// dialog with no types of its own still offers.
func TestDialogFilters(t *testing.T) {
	text := []FileFilter{{Name: "Text", Types: ".txt,.md"}}
	for _, c := range []struct {
		d    FileDialog
		want []dialogFilter
	}{
		{FileDialog{Filters: text}, []dialogFilter{{"Text", []string{"md", "txt"}}, {"All files", nil}}},
		{FileDialog{Filters: text, NoAllFiles: true}, []dialogFilter{{"Text", []string{"md", "txt"}}}},
		{FileDialog{NoAllFiles: true}, []dialogFilter{{"All files", nil}}},
	} {
		if got := dialogFilters(c.d); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%+v: %+v, want %+v", c.d, got, c.want)
		}
	}
}
