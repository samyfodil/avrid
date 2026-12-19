package webrtc

import (
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

var fingerprintLine = regexp.MustCompile(`a=fingerprint:sha-256 [0-9A-F:]+`)

func chromeOffer(t *testing.T, name string) (string, *Session) {
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	s, _, perr := Parse(string(b))
	if perr != nil {
		t.Fatal(perr)
	}
	return string(b), s
}

func newTestPC(t *testing.T, chrome *Session) *PeerConnection {
	cert, err := NewCertificate(0, DefaultCertLifetime, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	pc := NewPeerConnection(cert)
	c := chrome.Contents[0]
	pc.SessionID, pc.Ufrag, pc.Pwd = chrome.ID, c.Transport.Ufrag, c.Transport.Pwd
	for _, c := range chrome.Contents {
		if len(c.Streams) > 0 {
			pc.Cname = c.Streams[0].Cname
		}
	}
	return pc
}

func sameOffer(t *testing.T, got, want string) {
	t.Helper()
	got = fingerprintLine.ReplaceAllString(got, "a=fingerprint:X")
	want = fingerprintLine.ReplaceAllString(want, "a=fingerprint:X")
	if got == want {
		return
	}
	g, w := strings.Split(got, "\r\n"), strings.Split(want, "\r\n")
	for i := range max(len(g), len(w)) {
		var a, b string
		if i < len(g) {
			a = g[i]
		}
		if i < len(w) {
			b = w[i]
		}
		if a != b {
			t.Fatalf("line %d:\n got %q\nwant %q", i+1, a, b)
		}
	}
}

func TestOfferDataChannel(t *testing.T) {
	want, chrome := chromeOffer(t, "chrome-dc-offer.sdp")
	pc := newTestPC(t, chrome)
	pc.WantData = true
	sameOffer(t, pc.CreateOffer(false).Serialize(), want)
}

func TestOfferAudioVideo(t *testing.T) {
	want, chrome := chromeOffer(t, "chrome-av-offer.sdp")
	pc := newTestPC(t, chrome)
	for _, c := range chrome.Contents {
		tr := NewTransceiver(c.Kind, SendRecv)
		st := c.Streams[0]
		tr.TrackID, tr.StreamIDs, tr.Ssrc = st.ID, st.StreamIDs, st.Ssrcs[0]
		tr.RtxSsrc = 0
		if len(st.Ssrcs) > 1 {
			tr.RtxSsrc = st.Ssrcs[1]
		}
		pc.Transceivers = append(pc.Transceivers, tr)
	}
	sameOffer(t, pc.CreateOffer(false).Serialize(), want)
}

func TestOfferMixed(t *testing.T) {
	want, chrome := chromeOffer(t, "chrome-mixed-offer.sdp")
	pc := newTestPC(t, chrome)
	for _, c := range chrome.Contents {
		if c.Kind == Data {
			pc.WantData = true
			continue
		}
		tr := NewTransceiver(c.Kind, SendRecv)
		st := c.Streams[0]
		tr.TrackID, tr.StreamIDs, tr.Ssrc = st.ID, st.StreamIDs, st.Ssrcs[0]
		tr.RtxSsrc = 0
		if len(st.Ssrcs) > 1 {
			tr.RtxSsrc = st.Ssrcs[1]
		}
		pc.Transceivers = append(pc.Transceivers, tr)
	}
	sameOffer(t, pc.CreateOffer(false).Serialize(), want)
}

func TestAnswers(t *testing.T) {
	for _, n := range []string{"1", "2", "3"} {
		t.Run(n, func(t *testing.T) {
			offer, _ := chromeOffer(t, "chrome-offer"+n+".sdp")
			want, chrome := chromeOffer(t, "chrome-answer"+n+".sdp")
			o, _, perr := Parse(offer)
			if perr != nil {
				t.Fatal(perr)
			}
			pc := newTestPC(t, chrome)
			if _, err := pc.SetRemote(Offer, o); err != nil {
				t.Fatal(err)
			}
			for _, c := range chrome.Contents {
				if c.Kind == Data {
					continue
				}
				tr := pc.byMid(c.Mid)
				if n != "1" {
					tr.Direction = SendRecv
				}
				if len(c.Streams) > 0 {
					st := c.Streams[0]
					tr.TrackID, tr.StreamIDs, tr.Ssrc = st.ID, st.StreamIDs, st.Ssrcs[0]
					tr.RtxSsrc = 0
					if len(st.Ssrcs) > 1 {
						tr.RtxSsrc = st.Ssrcs[1]
					}
				}
			}
			sameOffer(t, pc.CreateAnswer().Serialize(), want)
		})
	}
}
