package kernel

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"connectrpc.com/connect"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/kernel/store"
	"github.com/hermeshai/hermesh/internal/runtime"
)

const officeLimit = 64 << 20

// Resolve Office attachments identically for new turns, steering and context handoffs.
func (e *Engine) attachmentPath(session string) func(*sessionv1.AttachmentRef) string {
	return func(a *sessionv1.AttachmentRef) string {
		if session == "" || !runtime.IsOfficeFile(a.Name) {
			return e.st.BlobPath(a.BlobSha256)
		}
		e.officeMu.Lock()
		defer e.officeMu.Unlock()
		path, err := e.officeAttachment(session, a.BlobSha256, a.Name)
		if err != nil {
			e.log.Warn("Office attachment unavailable", "error", err)
			return ""
		}
		return path
	}
}

// The runtime and editor must resolve the same working file. Never hard-link
// it to a content-addressed blob: the agent may modify it in place.
func (e *Engine) officeAttachment(session, digest, name string) (string, error) {
	if !store.IsValidBlobDigest(digest) || !filepath.IsLocal(session) || filepath.Base(session) != session || !filepath.IsLocal(name) || filepath.Base(name) != name || strings.ContainsAny(name, "/\\:") || !runtime.IsOfficeFile(name) {
		return "", connect.NewError(connect.CodeInvalidArgument, errors.New("invalid Office attachment"))
	}
	dir := filepath.Join(e.cfg.DataDir, "sessions", session, "office", digest)
	path := filepath.Join(dir, name)
	if st, err := os.Lstat(path); err == nil {
		if !st.Mode().IsRegular() {
			return "", errFileOutside
		}
		return path, nil
	} else if !os.IsNotExist(err) {
		return "", err
	}
	data, _, _, err := e.st.GetBlob(digest)
	if err != nil {
		return "", err
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	return path, writeOffice(path, data, 0600)
}

func writeOffice(path string, data []byte, mode os.FileMode) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".office-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = f.Chmod(mode.Perm()); err == nil {
		_, err = f.Write(data)
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func (e *Engine) SyncOfficeFile(ctx context.Context, p *Principal, req *sessionv1.SyncOfficeFileRequest) (*sessionv1.SyncOfficeFileResponse, error) {
	if p == nil || p.Actor.GetKind() != sessionv1.ActorKind_ACTOR_KIND_OWNER || !runtime.IsOfficeFile(req.Path) {
		return nil, connect.NewError(connect.CodePermissionDenied, errFileOutside)
	}
	if len(req.Data) > officeLimit {
		return nil, connect.NewError(connect.CodeResourceExhausted, errors.New("Office file exceeds 64 MiB"))
	}
	var path string
	var err error
	if req.BlobSha256 == "" {
		scope, err := e.sessionFilesScope(ctx, p, req.SessionId, "")
		if err != nil {
			return nil, err
		}
		sub, asked, _ := scope.route(req.Path)
		rel, _, ok := sub.rel(asked)
		if !ok || sub.members != nil {
			return nil, errFileOutside
		}
		real, _, err := sub.now(ctx, rel)
		if err != nil {
			return nil, err
		}
		if !runtime.IsOfficeFile(real) {
			return nil, errFileOutside
		}
		path = real
	} else {
		sess, err := e.st.Session(req.SessionId)
		if err != nil || !p.canViewSession(sess) {
			return nil, connect.NewError(connect.CodePermissionDenied, errFileOutside)
		}
	}
	e.officeMu.Lock()
	defer e.officeMu.Unlock()
	if req.BlobSha256 != "" {
		path, err = e.officeAttachment(req.SessionId, req.BlobSha256, req.Path)
		if err != nil {
			return nil, err
		}
	}
	st, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Size() == 0 || st.Size() > officeLimit {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("invalid Office file or file exceeds 64 MiB"))
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(f, officeLimit+1))
	f.Close()
	if err != nil {
		return nil, err
	}
	if len(data) > officeLimit {
		return nil, connect.NewError(connect.CodeResourceExhausted, errors.New("Office file exceeds 64 MiB"))
	}
	res := &sessionv1.SyncOfficeFileResponse{Revision: fmt.Sprintf("%x", sha256.Sum256(data))}
	if len(req.Data) == 0 {
		if req.Revision != res.Revision {
			res.Data = data
		}
	} else if !bytes.Equal(req.Data, data) {
		if req.Revision != res.Revision {
			return nil, connect.NewError(connect.CodeAborted, errors.New("Office file changed"))
		}
		if st.Mode().Perm()&0222 == 0 {
			return nil, connect.NewError(connect.CodePermissionDenied, errors.New("read-only Office file"))
		}
		if err := writeOffice(path, req.Data, st.Mode()); err != nil {
			return nil, err
		}
		res.Revision = fmt.Sprintf("%x", sha256.Sum256(req.Data))
	}
	return res, nil
}
