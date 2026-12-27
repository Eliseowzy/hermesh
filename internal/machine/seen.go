package machine

import (
	"context"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
)

// hidden is what some callers are not told: some fields of some
// messages, and how deep in an answer those messages are.
type hidden struct {
	fields map[protoreflect.MessageDescriptor][]protoreflect.FieldDescriptor
	depth  int
}

var (
	// What the owner has seen of a session (Session.seen_turns) is for the
	// owner's devices: an agent, or a person the session is shared with, does
	// not learn when they looked (docs/notifications.md §4.2). An answer
	// carries a session itself, in its fields, or in theirs (a projection's,
	// a search hit's).
	hiddenSeen = hidden{depth: 2, fields: fieldsOf(seenTurns, sideChat)}
	// A person a session is shared with is not told, besides, where on the
	// owner's machine it works (docs/collaboration.md §4.4.2): the session's
	// worktree, and the folder in its workspace step. Both are one message
	// further in.
	hiddenFromVisitor = hidden{depth: 3, fields: fieldsOf(seenTurns, sideChat,
		fieldOf(&sessionv1.WorkspaceStrategy{}, "worktree_path"), fieldOf(&sessionv1.WorkspaceStep{}, "path"))}

	seenTurns = fieldOf(&sessionv1.Session{}, "seen_turns")
	// Nor do they learn that the owner asks about it on the side (docs/side-chat.md §5).
	sideChat = fieldOf(&sessionv1.Session{}, "side_chat")
)

func fieldOf(m proto.Message, name protoreflect.Name) protoreflect.FieldDescriptor {
	return m.ProtoReflect().Descriptor().Fields().ByName(name)
}

func fieldsOf(fds ...protoreflect.FieldDescriptor) map[protoreflect.MessageDescriptor][]protoreflect.FieldDescriptor {
	out := map[protoreflect.MessageDescriptor][]protoreflect.FieldDescriptor{}
	for _, fd := range fds {
		out[fd.ContainingMessage()] = append(out[fd.ContainingMessage()], fd)
	}
	return out
}

// without is m without the fields h hides. What it changes it copies,
// shallowly: the sessions and items are the kernel's, and shared.
func (h hidden) without(m proto.Message) proto.Message {
	out, _ := h.hide(m.ProtoReflect(), h.depth)
	return out.Interface()
}

func (h hidden) hide(m protoreflect.Message, depth int) (protoreflect.Message, bool) {
	out, changed := m, false
	edit := func() protoreflect.Message {
		if !changed {
			out, changed = shallowCopy(m), true
		}
		return out
	}
	for _, fd := range h.fields[m.Descriptor()] {
		if m.Has(fd) {
			edit().Clear(fd)
		}
	}
	if depth == 0 {
		return out, changed
	}
	m.Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		switch {
		case fd.Message() == nil || fd.IsMap() || depth == 1 && h.fields[fd.Message()] == nil:
		case fd.IsList():
			list, kept := v.List(), m.NewField(fd).List()
			any := false
			for i := range list.Len() {
				e, c := h.hide(list.Get(i).Message(), depth-1)
				kept.Append(protoreflect.ValueOfMessage(e))
				any = any || c
			}
			if any {
				edit().Set(fd, protoreflect.ValueOfList(kept))
			}
		default:
			if e, c := h.hide(v.Message(), depth-1); c {
				edit().Set(fd, protoreflect.ValueOfMessage(e))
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
// seen, and those visitor picks without the rest a visitor is not told.
type hideSeenFrom struct {
	hide    func(context.Context) bool
	visitor func(context.Context) bool
}

func (i hideSeenFrom) from(ctx context.Context) hidden {
	switch {
	case i.visitor != nil && i.visitor(ctx):
		return hiddenFromVisitor
	case i.hide(ctx):
		return hiddenSeen
	}
	return hidden{}
}

func (i hideSeenFrom) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc {
	return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
		res, err := next(ctx, req)
		h := i.from(ctx)
		if err != nil || h.fields == nil {
			return res, err
		}
		if m, ok := res.Any().(proto.Message); ok {
			if out, changed := h.hide(m.ProtoReflect(), h.depth); changed {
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
		if h := i.from(ctx); h.fields != nil {
			conn = hidingConn{conn, h}
		}
		return next(ctx, conn)
	}
}

type hidingConn struct {
	connect.StreamingHandlerConn
	h hidden
}

func (c hidingConn) Send(m any) error {
	if pm, ok := m.(proto.Message); ok {
		m = c.h.without(pm)
	}
	return c.StreamingHandlerConn.Send(m)
}
