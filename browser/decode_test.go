package browser

import (
	"context"
	"os"
	"strings"
	"testing"
)

// TestDecodeAudioData decodes audio files as a page in the browser does,
// off the page's goroutine, and checks the buffers against Chrome 143's,
// which js/testdata/media/decode.chrome holds.
func TestDecodeAudioData(t *testing.T) {
	pages := map[string]string{"/": "<!doctype html>"}
	for _, f := range []string{"s16.wav", "flac24.flac"} {
		b, err := os.ReadFile("../js/testdata/media/decode/" + f)
		if err != nil {
			t.Fatal(err)
		}
		pages["/"+f] = string(b)
	}
	want, err := os.ReadFile("../js/testdata/media/decode.chrome")
	if err != nil {
		t.Fatal(err)
	}
	p, srv := newAutomated(t, ContextOptions{}, pages)
	if _, err := p.Goto(context.Background(), srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	got := evalString(t, p, `async () => {
		const hex = b => [...new Uint8Array(b)].map(x => x.toString(16).padStart(2, '0')).join('');
		const out = [];
		for (const f of ['s16.wav', 'flac24.flac']) {
			const data = await (await fetch(f)).arrayBuffer();
			const b = await new OfflineAudioContext(1, 1, 48000).decodeAudioData(data);
			const sums = [];
			for (let c = 0; c < b.numberOfChannels; c++) sums.push(hex(await crypto.subtle.digest('SHA-256', b.getChannelData(c))).slice(0, 8));
			out.push('48000 ' + f + ' ' + b.sampleRate + ' ' + b.length + ' ' + b.numberOfChannels + ' ' + b.duration + ' ' + sums.join(':'));
		}
		return out.join('\n');
	}`, nil)
	for _, line := range strings.Split(got, "\n") {
		if !strings.Contains(string(want), line+" [") {
			t.Errorf("not Chrome's: %s", line)
		}
	}
}
