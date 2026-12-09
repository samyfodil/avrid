package websocket

import (
	"bufio"
	"bytes"
	"net"
	"testing"
	"time"
)

// FuzzReadMessage checks a client reads any bytes a server sends, framed
// or not, compressed or not, as messages until it fails.
func FuzzReadMessage(f *testing.F) {
	for _, s := range [][]byte{
		{0x81, 0x05, 'h', 'e', 'l', 'l', 'o'},
		{0x01, 0x02, 'h', 'e', 0x80, 0x01, 'y'},
		{0x89, 0x00, 0x8a, 0x00, 0x82, 0x7e, 0x00, 0x02, 1, 2},
		{0xc1, 0x07, 0xf2, 0x48, 0xcd, 0xc9, 0xc9, 0x07, 0x00},
		{0x88, 0x02, 0x03, 0xe8},
		{0x81, 0x7f, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff},
	} {
		f.Add(s, false)
		f.Add(s, true)
	}
	f.Fuzz(func(t *testing.T, in []byte, compress bool) {
		c := &Conn{conn: sink{}, br: bufio.NewReader(bytes.NewReader(in)), client: true}
		if compress {
			d, err := parseDeflate(nil)
			if err != nil {
				t.Fatal(err)
			}
			c.deflate = &d
		}
		for range 64 {
			if _, _, err := c.ReadMessage(); err != nil {
				return
			}
		}
	})
}

// A sink is a connection that takes what is written to it and has nothing
// to read.
type sink struct{}

func (sink) Read([]byte) (int, error)         { return 0, net.ErrClosed }
func (sink) Write(p []byte) (int, error)      { return len(p), nil }
func (sink) Close() error                     { return nil }
func (sink) LocalAddr() net.Addr              { return nil }
func (sink) RemoteAddr() net.Addr             { return nil }
func (sink) SetDeadline(time.Time) error      { return nil }
func (sink) SetReadDeadline(time.Time) error  { return nil }
func (sink) SetWriteDeadline(time.Time) error { return nil }
