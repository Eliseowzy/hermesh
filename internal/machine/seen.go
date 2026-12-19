package machine

import (
	"context"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
)

// What the owner has seen of a session (Session.seen_turns) is for the
// owner's devices: an agent, or a person the session is shared with, does
// not learn when they looked (docs/notifications.md §4.2).

var (
	sessionDesc   = (&sessionv1.Session{}).ProtoReflect().Descriptor()
	seenTurnsDesc = sessionDesc.Fields().ByName("seen_turns")
)

// withoutSeen is m without what the owner has seen of the sessions in it,
// at any of the places an RPC puts one: m itself, its fields, and theirs
// (a projection's, a search hit's). What it changes it copies, shallowly:
// the sessions are the kernel's, and shared.
func withoutSeen(m proto.Message) proto.Message {
	out, _ := hideSeen(m.ProtoReflect(), 2)
	return out.Interface()
}

func hideSeen(m protoreflect.Message, depth int) (protoreflect.Message, bool) {
	if m.Descriptor() == sessionDesc {
		if !m.Has(seenTurnsDesc) {
			return m, false
		}
		out := shallowCopy(m)
		out.Clear(seenTurnsDesc)
		return out, true
	}
	if depth == 0 {
		return m, false
	}
	out, changed := m, false
	set := func(fd protoreflect.FieldDescriptor, v protoreflect.Value) {
		if !changed {
			out, changed = shallowCopy(m), true
		}
		out.Set(fd, v)
	}
	m.Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		switch {
		case fd.Message() == nil || fd.IsMap() || depth == 1 && fd.Message() != sessionDesc:
		case fd.IsList():
			list, hidden := v.List(), m.NewField(fd).List()
			any := false
			for i := range list.Len() {
				e, c := hideSeen(list.Get(i).Message(), depth-1)
				hidden.Append(protoreflect.ValueOfMessage(e))
				any = any || c
			}
			if any {
				set(fd, protoreflect.ValueOfList(hidden))
			}
		default:
			if e, c := hideSeen(v.Message(), depth-1); c {
				set(fd, protoreflect.ValueOfMessage(e))
			}
		}
		return true
	})
	return out, changed
}

func shallowCopy(m protoreflect.Message) protoreflect.Message {
	out := m.New()
	m.Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		out.Set(fd, v)
		return true
	})
	out.SetUnknown(m.GetUnknown())
	return out
}

// hideSeenFrom answers the callers hide picks without what the owner has
// seen.
type hideSeenFrom struct {
	hide func(context.Context) bool
}

func (i hideSeenFrom) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc {
	return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
		res, err := next(ctx, req)
		if err != nil || !i.hide(ctx) {
			return res, err
		}
		if m, ok := res.Any().(proto.Message); ok {
			if out, changed := hideSeen(m.ProtoReflect(), 2); changed {
				proto.Reset(m)
				out.Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
					m.ProtoReflect().Set(fd, v)
					return true
				})
			}
		}
		return res, nil
	}
}

func (i hideSeenFrom) WrapStreamingClient(next connect.StreamingClientFunc) connect.StreamingClientFunc {
	return next
}

func (i hideSeenFrom) WrapStreamingHandler(next connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	return func(ctx context.Context, conn connect.StreamingHandlerConn) error {
		if i.hide(ctx) {
			conn = seenHidingConn{conn}
		}
		return next(ctx, conn)
	}
}

type seenHidingConn struct{ connect.StreamingHandlerConn }

func (c seenHidingConn) Send(m any) error {
	if pm, ok := m.(proto.Message); ok {
		m = withoutSeen(pm)
	}
	return c.StreamingHandlerConn.Send(m)
}
