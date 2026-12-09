package js

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"errors"
	"io"

	wjs "github.com/samyfodil/warp/js"
)

// zstream is the state of a CompressionStream or DecompressionStream:
// the compressor writing to out, or the input a decompressor read, how
// much of its output it gave, and how much input it had when it last
// read it.
type zstream struct {
	format string
	w      io.WriteCloser
	out    bytes.Buffer
	in     []byte
	gave   int
	tried  int
}

func (z *zstream) reader(in io.Reader) (io.Reader, error) {
	switch z.format {
	case "deflate":
		return zlib.NewReader(in)
	case "gzip":
		r, err := gzip.NewReader(in)
		if err != nil {
			return nil, err
		}
		r.Multistream(false)
		return r, nil
	}
	return flate.NewReader(in), nil
}

// inflate decompresses the input, giving the output not given before. It
// reports whether the input ended before the compressed data did, and for
// input after their end, where they ended.
func (z *zstream) inflate() (out []byte, short bool, end int, err error) {
	z.tried = len(z.in)
	src := bytes.NewReader(z.in)
	r, err := z.reader(src)
	var got bytes.Buffer
	if err == nil {
		_, err = io.Copy(&got, r)
	}
	switch {
	case errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF):
		short, err = true, nil
	case err != nil:
		return nil, false, 0, err
	case src.Len() > 0:
		return nil, false, len(z.in) - src.Len(), errJunk
	}
	if got.Len() > z.gave {
		out = bytes.Clone(got.Bytes()[z.gave:])
		z.gave = got.Len()
	}
	return out, short, 0, nil
}

var errJunk = errors.New("Junk found after end of compressed data.")

// zlibMessage is what zlib says of err, as Chrome reports it.
func zlibMessage(err error) string {
	switch {
	case errors.Is(err, errJunk):
		return err.Error()
	case errors.Is(err, zlib.ErrHeader), errors.Is(err, gzip.ErrHeader):
		return "The compressed data was not valid: incorrect header check."
	case errors.Is(err, zlib.ErrChecksum), errors.Is(err, gzip.ErrChecksum):
		return "The compressed data was not valid: incorrect data check."
	case errors.Is(err, zlib.ErrDictionary):
		return "The compressed data was not valid: need dictionary."
	}
	return "The compressed data was not valid: invalid block type."
}

// compressionHost adds the host functions of CompressionStream and
// DecompressionStream: zNew(format, decompress) numbers a stream, zWrite
// gives it a chunk, returning its output, and zEnd ends it, returning the
// rest; zFree drops one not ended.
func (r *Runtime) compressionHost(set func(string, func(c wjs.FunctionCall) (wjs.Value, error)), bytesOf func(wjs.FunctionCall, int) []byte, buffer func([]byte) (wjs.Value, error)) {
	undef := wjs.Value{}
	id := func(c wjs.FunctionCall) int {
		n, _ := c.Argument(0).ToNumber()
		return int(n)
	}
	stream := func(c wjs.FunctionCall) *zstream { return r.zstreams[id(c)] }
	set("zNew", func(c wjs.FunctionCall) (wjs.Value, error) {
		z := &zstream{format: c.Argument(0).String()}
		if !c.Argument(1).ToBoolean() {
			switch z.format {
			case "deflate":
				z.w, _ = zlib.NewWriterLevel(&z.out, 6)
			case "gzip":
				g, _ := gzip.NewWriterLevel(&z.out, 6)
				g.OS = 3
				z.w = g
			default:
				z.w, _ = flate.NewWriter(&z.out, 6)
			}
		}
		if r.zstreams == nil {
			r.zstreams = map[int]*zstream{}
		}
		r.zNext++
		r.zstreams[r.zNext] = z
		return r.val(r.zNext), nil
	})
	set("zWrite", func(c wjs.FunctionCall) (wjs.Value, error) {
		z := stream(c)
		if z == nil {
			return undef, nil
		}
		in := bytesOf(c, 1)
		if z.w != nil {
			z.w.Write(in)
			b := bytes.Clone(z.out.Bytes())
			z.out.Reset()
			return buffer(b)
		}
		z.in = append(z.in, in...)
		if len(z.in) < 2*z.tried {
			return buffer(nil)
		}
		out, _, end, err := z.inflate()
		if err != nil {
			delete(r.zstreams, id(c))
			msg := zlibMessage(err)
			// Chrome reports input written after the data ended as an
			// error of the write.
			if errors.Is(err, errJunk) && end <= len(z.in)-len(in) {
				msg = "Failed to execute 'write' on 'WritableStreamDefaultWriter': " + msg
			}
			return undef, r.throw("TypeError", msg)
		}
		return buffer(out)
	})
	set("zEnd", func(c wjs.FunctionCall) (wjs.Value, error) {
		z := stream(c)
		if z == nil {
			return undef, nil
		}
		delete(r.zstreams, id(c))
		if z.w != nil {
			z.w.Close()
			return buffer(z.out.Bytes())
		}
		out, short, _, err := z.inflate()
		switch {
		case err != nil:
			return undef, r.throw("TypeError", zlibMessage(err))
		case short && len(z.in) == 0:
			return undef, r.throw("TypeError", "Compressed input was truncated.")
		case short:
			return undef, r.throw("TypeError", "Failed to execute 'close' on 'WritableStreamDefaultWriter': Compressed input was truncated.")
		}
		return buffer(out)
	})
	set("zFree", func(c wjs.FunctionCall) (wjs.Value, error) {
		delete(r.zstreams, id(c))
		return undef, nil
	})
}
