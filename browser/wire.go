package browser

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	browserv1 "github.com/samyfodil/avrid/gen/avrid/browser/v1"
	"github.com/samyfodil/avrid/js"
	"github.com/samyfodil/avrid/page"
)

// vtCodec is the protobuf codec of the calls between a context's parent
// and child processes, with vtprotobuf's generated marshaling.
type vtCodec struct{}

func (vtCodec) Name() string { return "proto" }

func (vtCodec) Marshal(v any) ([]byte, error) {
	if m, ok := v.(interface{ MarshalVT() ([]byte, error) }); ok {
		return m.MarshalVT()
	}
	m, ok := v.(proto.Message)
	if !ok {
		return nil, fmt.Errorf("browser: %T is not a protobuf message", v)
	}
	return proto.Marshal(m)
}

func (vtCodec) Unmarshal(b []byte, v any) error {
	if m, ok := v.(interface{ UnmarshalVT([]byte) error }); ok {
		return m.UnmarshalVT(b)
	}
	m, ok := v.(proto.Message)
	if !ok {
		return fmt.Errorf("browser: %T is not a protobuf message", v)
	}
	return proto.Unmarshal(b, m)
}

// The headers of a call to a child: the number the parent gave it, for
// Cancel, and the deadline of its context, in Unix nanoseconds; and of its
// answer, the number of events the child had sent by then, which the
// parent takes before the call returns, as the handlers of a page in
// process run before the call that caused them returns.
const (
	callHeader     = "Avrid-Call"
	deadlineHeader = "Avrid-Deadline"
	eventsHeader   = "Avrid-Events"
)

// kinds are the errors the kinds of Failure name.
var kinds = []struct {
	kind browserv1.Failure_Kind
	err  error
	code connect.Code
}{
	{browserv1.Failure_KIND_HUNG, ErrHung, connect.CodeUnavailable},
	{browserv1.Failure_KIND_CLOSED, ErrClosed, connect.CodeFailedPrecondition},
	{browserv1.Failure_KIND_STALE_REF, ErrStaleRef, connect.CodeFailedPrecondition},
	{browserv1.Failure_KIND_STRICT, ErrStrict, connect.CodeFailedPrecondition},
	{browserv1.Failure_KIND_STAYED, ErrStayed, connect.CodeAborted},
	{browserv1.Failure_KIND_DOWNLOAD_STARTING, ErrDownloadStarting, connect.CodeAborted},
	{browserv1.Failure_KIND_CONTEXT_DESTROYED, ErrContextDestroyed, connect.CodeAborted},
	{browserv1.Failure_KIND_DEADLINE_EXCEEDED, context.DeadlineExceeded, connect.CodeDeadlineExceeded},
	{browserv1.Failure_KIND_CANCELED, context.Canceled, connect.CodeCanceled},
}

// A hookRefusal is the error of a navigation the parent's hook refused,
// as its answer to question id.
type hookRefusal struct {
	id  uint64
	msg string
}

func (h *hookRefusal) Error() string { return h.msg }

// failure is err as the error of a call the child answers: a connect
// error with a Failure that names its kind.
func failure(err error) error {
	f := &browserv1.Failure{Message: err.Error()}
	code := connect.CodeUnknown
	var th *js.Thrown
	var hr *hookRefusal
	var ne *NetError
	switch {
	case errors.As(err, &th):
		f.Kind, f.Message, f.Stack = browserv1.Failure_KIND_THROWN, th.Message, th.Stack
	case errors.As(err, &hr):
		f.Kind, f.RefusedBy = browserv1.Failure_KIND_REFUSED, hr.id
		code = connect.CodeAborted
	case errors.As(err, &ne):
		f.Kind, f.NetCode = browserv1.Failure_KIND_NET, ne.Code
	default:
		for _, k := range kinds {
			if errors.Is(err, k.err) {
				f.Kind, code = k.kind, k.code
				break
			}
		}
	}
	e := connect.NewError(code, err)
	if d, derr := connect.NewErrorDetail(f); derr == nil {
		e.AddDetail(d)
	}
	return e
}

// A remoteError is an error a child gave, with its text, that is the
// sentinel is for errors.Is.
type remoteError struct {
	msg string
	is  error
}

func (e *remoteError) Error() string { return e.msg }
func (e *remoteError) Unwrap() error { return e.is }

// failed is the error err of a call to a child as the parent sees it, with
// the sentinel of its kind, or the hook's own error for a refusal, which
// refused gives by question; answered is false for an error the child did
// not give, such as its connection's.
func failed(err error, refused func(id uint64) error) (_ error, answered bool) {
	var ce *connect.Error
	if !errors.As(err, &ce) {
		return err, false
	}
	for _, d := range ce.Details() {
		v, derr := d.Value()
		f, ok := v.(*browserv1.Failure)
		if derr != nil || !ok {
			continue
		}
		switch f.Kind {
		case browserv1.Failure_KIND_THROWN:
			return &js.Thrown{Message: f.Message, Stack: f.Stack}, true
		case browserv1.Failure_KIND_REFUSED:
			if e := refused(f.RefusedBy); e != nil {
				return e, true
			}
			return errors.New(f.Message), true
		case browserv1.Failure_KIND_NET:
			return &remoteError{f.Message, &NetError{Code: f.NetCode}}, true
		}
		for _, k := range kinds {
			if f.Kind == k.kind {
				return &remoteError{f.Message, k.err}, true
			}
		}
		return errors.New(f.Message), true
	}
	return err, false
}

func toHeaders(h http.Header) []*browserv1.Header {
	out := make([]*browserv1.Header, 0, len(h))
	for k, v := range h {
		out = append(out, &browserv1.Header{Name: k, Values: v})
	}
	return out
}

func fromHeaders(hs []*browserv1.Header) http.Header {
	if hs == nil {
		return nil
	}
	h := make(http.Header, len(hs))
	for _, x := range hs {
		h[x.Name] = x.Values
	}
	return h
}

func toFetch(r *Request) *browserv1.FetchRequest {
	return &browserv1.FetchRequest{Url: r.URL, Kind: int32(r.Kind), Dest: r.Dest, Mode: r.Mode, User: r.User,
		Referrer: r.Referrer, ReferrerPolicy: r.ReferrerPolicy, Header: toHeaders(r.Header), Method: r.Method, Body: r.Body, Credentials: r.Credentials,
		WantsReply: r.Reply != nil}
}

func fromFetch(f *browserv1.FetchRequest) *Request {
	r := &Request{URL: f.Url, Kind: page.Kind(f.Kind), Dest: f.Dest, Mode: f.Mode, User: f.User, Referrer: f.Referrer, ReferrerPolicy: f.ReferrerPolicy,
		Header: fromHeaders(f.Header), Method: f.Method, Body: f.Body, Credentials: f.Credentials}
	if f.WantsReply {
		r.Reply = &Reply{}
	}
	return r
}
