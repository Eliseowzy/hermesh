package kernel

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/kernel/policy"
	"github.com/hermeshai/hermesh/internal/kernel/store"
	"github.com/hermeshai/hermesh/internal/kernel/vcs"
	"github.com/hermeshai/hermesh/internal/runtime"
)

// Importing the conversations an agent keeps itself (docs/session-import.md).
const (
	importMaxTurns    = 100              // a conversation's latest turns shown
	importMaxListed   = 5000             // conversations read from the agent at most
	importFolderFirst = 5                // a folder's latest conversations listed with it
	importPageMax     = 100              // a folder's page at most
	importListTimeout = 30 * time.Second // reading the agent's list
	importOneTimeout  = 2 * time.Minute  // importing one conversation
	importCacheFor    = 30 * time.Second // a list read, reused for pages and imports
)

// importState is the engine's: the lists it read lately, and its latest import job.
type importState struct {
	mu    sync.Mutex
	lists map[string]*nativeList // instance id + window
	job   *importJob
	// Instances whose agent cannot be imported from, since when: not asked again for a while
	// (asking starts the agent).
	notImportable map[string]time.Time
}

// importNotAgain is how long an agent that cannot be imported from is not asked again.
const importNotAgain = 10 * time.Minute

type nativeList struct {
	at     time.Time
	all    []runtime.NativeSession
	capped bool
}

func importSince(w sessionv1.ImportWindow) time.Time {
	switch w {
	case sessionv1.ImportWindow_IMPORT_WINDOW_90_DAYS:
		return time.Now().AddDate(0, 0, -90)
	case sessionv1.ImportWindow_IMPORT_WINDOW_ALL:
		return time.Time{}
	default:
		return time.Now().AddDate(0, 0, -30)
	}
}

// importer resolves an instance whose driver lists and reads its agent's own conversations.
// Only the owner imports: the conversations are theirs, kept outside Hermesh.
func (e *Engine) importer(p *Principal, instanceID string) (*sessionv1.ProviderInstanceConfig, runtime.SessionImporter, error) {
	if p == nil {
		return nil, nil, connect.NewError(connect.CodeUnauthenticated, errors.New("missing principal"))
	}
	if p.Actor.GetKind() != sessionv1.ActorKind_ACTOR_KIND_OWNER {
		return nil, nil, connect.NewError(connect.CodePermissionDenied, errors.New("only the owner imports sessions"))
	}
	instCfg, drv, err := e.resolveInstanceConfig(p, "", instanceID)
	if err != nil {
		return nil, nil, err
	}
	imp, ok := drv.(runtime.SessionImporter)
	if !ok {
		return nil, nil, connect.NewError(connect.CodeUnimplemented, fmt.Errorf("%s sessions cannot be imported", instCfg.Driver))
	}
	return instCfg, imp, nil
}

// natives reads the agent's conversations in the window, or reuses a list read in the last
// 30 seconds.
func (e *Engine) natives(ctx context.Context, instCfg *sessionv1.ProviderInstanceConfig, imp runtime.SessionImporter, w sessionv1.ImportWindow) (*nativeList, error) {
	key := instCfg.InstanceId + "|" + w.String()
	e.imports.mu.Lock()
	l := e.imports.lists[key]
	since, refused := e.imports.notImportable[instCfg.InstanceId]
	e.imports.mu.Unlock()
	if refused && time.Since(since) < importNotAgain {
		return nil, connect.NewError(connect.CodeUnimplemented, runtime.ErrNotImportable)
	}
	if l != nil && time.Since(l.at) < importCacheFor {
		return l, nil
	}
	ctx, cancel := context.WithTimeout(ctx, importListTimeout)
	defer cancel()
	all, capped, err := imp.ListNativeSessions(ctx, instCfg, runtime.NativeListOptions{Since: importSince(w), Max: importMaxListed})
	if errors.Is(err, runtime.ErrNotImportable) {
		e.imports.mu.Lock()
		if e.imports.notImportable == nil {
			e.imports.notImportable = map[string]time.Time{}
		}
		e.imports.notImportable[instCfg.InstanceId] = time.Now()
		e.imports.mu.Unlock()
		return nil, connect.NewError(connect.CodeUnimplemented, err)
	}
	if err != nil {
		if ctx.Err() != nil {
			return nil, connect.NewError(connect.CodeDeadlineExceeded, fmt.Errorf("%s did not answer in %s: %w", instCfg.Driver, importListTimeout, err))
		}
		return nil, connect.NewError(connect.CodeUnavailable, err)
	}
	l = &nativeList{at: time.Now(), all: all, capped: capped}
	e.imports.mu.Lock()
	if e.imports.lists == nil {
		e.imports.lists = map[string]*nativeList{}
	}
	e.imports.lists[key] = l
	e.imports.mu.Unlock()
	return l, nil
}

// bound is what Hermesh already has of a driver's conversations: those imported (native id to
// session) and its own (begun in Hermesh, or a copy an imported session went on in), never offered.
type bound struct {
	imported map[string]string
	own      map[string]bool
}

// offered: a conversation not Hermesh's own.
func (b bound) offered(id string) bool { return !b.own[id] }

// importAgent is the agent an instance runs, as an import records it: an ACP instance's flavor
// (Qoder, not "acp").
func importAgent(instCfg *sessionv1.ProviderInstanceConfig) string {
	if instCfg.GetDriver() == "acp" {
		return cmp.Or(instCfg.GetAcpFlavor(), instCfg.GetInstanceId())
	}
	return instCfg.GetDriver()
}

func (e *Engine) importedSessions(instCfg *sessionv1.ProviderInstanceConfig) (bound, error) {
	driver, agent := instCfg.GetDriver(), importAgent(instCfg)
	b := bound{imported: map[string]string{}, own: map[string]bool{}}
	sessions, err := e.st.QuerySessions(store.SessionFilter{IncludeArchived: true, IncludeSide: true})
	if err != nil {
		return b, err
	}
	for _, s := range sessions {
		from := s.GetImportedFrom()
		if from.GetDriver() == agent && from.GetNativeId() != "" {
			b.imported[from.GetNativeId()] = s.SessionId
		}
		pss, _ := e.st.ProviderSessions(s.SessionId)
		for _, ps := range pss {
			if ps.Driver != driver {
				continue
			}
			for _, ref := range []string{ps.GetNativeSessionId(), ps.ResumeCursor} {
				if ref != "" && ref != from.GetNativeId() {
					b.own[ref] = true
				}
			}
		}
	}
	return b, nil
}

// realDir is a folder as the file system has it (symbolic links resolved), to compare folders
// named differently: /tmp and /private/tmp on macOS.
func realDir(dir string) string {
	if r, err := filepath.EvalSymlinks(dir); err == nil {
		return r
	}
	return filepath.Clean(dir)
}

// projectsByDir maps each project's folder to it.
func (e *Engine) projectsByDir() (map[string]string, error) {
	wss, err := e.st.Workspaces()
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, ws := range wss {
		if ws.ProjectID != ScratchProjectID && ws.Path != "" {
			out[realDir(ws.Path)] = ws.ProjectID
		}
	}
	return out, nil
}

// temporaryRoots are the folders whose conversations are not places of work: the system's
// temporary folders, and the worktrees the agent or Hermesh made. (A variable for tests, whose
// folders are temporary ones.)
var temporaryRoots = func(e *Engine) []string {
	roots := []string{os.TempDir(), "/tmp", "/private/tmp", "/var/folders", "/private/var/folders", filepath.Join(e.cfg.DataDir, "worktrees"), filepath.Join(e.cfg.DataDir, "scratch_workspace")}
	if e.cfg.WorktreesDir != "" {
		roots = append(roots, e.cfg.WorktreesDir)
	}
	if home, err := os.UserHomeDir(); err == nil {
		roots = append(roots, filepath.Join(home, ".codex", "worktrees"))
	}
	return roots
}

func dirExists(dir string) bool {
	_, err := os.Stat(dir)
	return err == nil
}

// temporaryDir: a conversation's folder that is gone, under temporaryRoots, one the Codex app
// made for a chat outside a project (~/Documents/Codex/<date>/<name>), or another program's
// data under a hidden folder of the home (~/.name/...).
func (e *Engine) temporaryDir(dir string) bool {
	if !dirExists(dir) {
		return true
	}
	real := realDir(dir)
	under := func(root string) bool {
		r := realDir(root)
		return real == r || strings.HasPrefix(real, r+string(filepath.Separator))
	}
	for _, root := range temporaryRoots(e) {
		if under(root) {
			return true
		}
	}
	// A worktree an agent made for a session of its own (<repo>/.claude/worktrees/<name>, .qoder's).
	sep := string(filepath.Separator)
	for _, agent := range []string{".claude", ".qoder"} {
		if strings.Contains(real+sep, sep+filepath.Join(agent, "worktrees")+sep) {
			return true
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		// The Codex and Qoder apps' chats outside a project, a folder each (~/Documents/Codex/<date>/<name>).
		if under(filepath.Join(home, "Documents", "Codex")) || under(filepath.Join(home, "Documents", "Qoder")) {
			return true
		}
		if rel, err := filepath.Rel(realDir(home), real); err == nil && strings.HasPrefix(rel, ".") && !strings.HasPrefix(rel, "..") {
			return true
		}
	}
	return false
}

func importable(n runtime.NativeSession, imported map[string]string) *sessionv1.ImportableSession {
	return &sessionv1.ImportableSession{
		NativeId:  n.ID,
		Title:     n.Title,
		Preview:   n.Preview,
		UpdatedAt: timestamppb.New(n.UpdatedAt),
		SessionId: imported[n.ID],
		Folder:    n.Cwd,
	}
}

func (e *Engine) ListImportableSessions(ctx context.Context, p *Principal, req *sessionv1.ListImportableSessionsRequest) (*sessionv1.ListImportableSessionsResponse, error) {
	instCfg, imp, err := e.importer(p, req.InstanceId)
	if err != nil {
		return nil, err
	}
	only := ""
	if req.ProjectId != "" {
		ws, err := e.st.Workspace(req.ProjectId)
		if err != nil {
			return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("project %q not found on machine", req.ProjectId))
		}
		only = realDir(ws.Path)
	}
	l, err := e.natives(ctx, instCfg, imp, req.Window)
	if err != nil {
		return nil, err
	}
	imported, err := e.importedSessions(instCfg)
	if err != nil {
		return nil, err
	}
	autos, err := e.st.AutoImports()
	if err != nil {
		return nil, err
	}
	res := &sessionv1.ListImportableSessionsResponse{Capped: l.capped}
	_, res.AutoImport = autos[instCfg.InstanceId]

	// The conversations in view, by folder; a folder is compared as the file system has it.
	byDir := map[string][]runtime.NativeSession{}
	var dirs []string
	for _, n := range l.all {
		d := realDir(n.Cwd)
		if !imported.offered(n.ID) || only != "" && d != only {
			continue
		}
		if _, ok := byDir[d]; !ok {
			dirs = append(dirs, d)
		}
		byDir[d] = append(byDir[d], n)
		res.Total++
	}

	switch {
	case strings.TrimSpace(req.Query) != "":
		q := strings.ToLower(strings.TrimSpace(req.Query))
		for _, d := range dirs {
			for _, n := range byDir[d] {
				if strings.Contains(strings.ToLower(n.Title+" "+n.Preview), q) && len(res.Sessions) < importPageMax {
					res.Sessions = append(res.Sessions, importable(n, imported.imported))
				}
			}
		}
		slices.SortStableFunc(res.Sessions, func(a, b *sessionv1.ImportableSession) int { return b.UpdatedAt.AsTime().Compare(a.UpdatedAt.AsTime()) })
	case req.Folder != "":
		list := byDir[realDir(req.Folder)]
		limit := int(cmp.Or(req.Limit, 20))
		limit = min(limit, importPageMax)
		for i := int(req.Offset); i < len(list) && i < int(req.Offset)+limit; i++ {
			res.Sessions = append(res.Sessions, importable(list[i], imported.imported))
		}
	default:
		projects, err := e.projectsByDir()
		if err != nil {
			return nil, err
		}
		for _, d := range dirs {
			list := byDir[d]
			f := &sessionv1.ImportableFolder{
				Path:      list[0].Cwd,
				Name:      filepath.Base(d),
				ProjectId: projects[d],
				Temporary: projects[d] == "" && e.temporaryDir(d),
				Missing:   !dirExists(d),
				Count:     uint32(len(list)),
				UpdatedAt: timestamppb.New(list[0].UpdatedAt),
			}
			for i, n := range list {
				if imported.imported[n.ID] != "" {
					f.Imported++
				}
				if i < importFolderFirst {
					f.Sessions = append(f.Sessions, importable(n, imported.imported))
				}
			}
			res.Folders = append(res.Folders, f)
		}
	}
	return res, nil
}

// ImportSession makes a session of one conversation the agent keeps itself.
func (e *Engine) ImportSession(ctx context.Context, p *Principal, req *sessionv1.ImportSessionRequest) (*sessionv1.ImportSessionResponse, error) {
	if strings.TrimSpace(req.NativeId) == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("native_id is required"))
	}
	instCfg, imp, err := e.importer(p, req.InstanceId)
	if err != nil {
		return nil, err
	}
	rKey := receiptKey(p, req.CommandId)
	defer e.lockCommand(rKey)()
	var cached sessionv1.ImportSessionResponse
	if ok, err := e.st.GetReceipt(rKey, "ImportSession", &cached); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	} else if ok {
		return &cached, nil
	}
	sess, already, err := e.importNative(ctx, p, instCfg, imp, req.ProjectId, req.NativeId)
	if err != nil {
		return nil, err
	}
	res := &sessionv1.ImportSessionResponse{Session: sess, AlreadyImported: already}
	if !already {
		_, err = e.st.Mutate(func(tx *store.Tx) error { return tx.PutReceipt(rKey, "ImportSession", res) })
	}
	return res, err
}

// importNative makes a session of a conversation the agent keeps itself, in the project whose
// folder it is in: bound to it, so the next message goes on with it natively (resumed by its
// id), and showing a copy of its latest turns (docs/session-import.md §4). A conversation
// imported before gives the session it is (already).
func (e *Engine) importNative(ctx context.Context, p *Principal, instCfg *sessionv1.ProviderInstanceConfig, imp runtime.SessionImporter, projectID, nativeID string) (sess *sessionv1.Session, already bool, err error) {
	ws, err := e.st.Workspace(projectID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, false, connect.NewError(connect.CodeNotFound, fmt.Errorf("project %q not found on machine", projectID))
	}
	if err != nil {
		return nil, false, err
	}
	if err := e.projectAllowsInstance(projectID, instCfg.InstanceId); err != nil {
		return nil, false, err
	}
	// One session per conversation, however many imports of it run at once.
	defer e.lockCommand("import:" + instCfg.Driver + ":" + nativeID)()
	imported, err := e.importedSessions(instCfg)
	if err != nil {
		return nil, false, err
	}
	if id := imported.imported[nativeID]; id != "" {
		sess, err := e.st.Session(id)
		return sess, true, err
	}
	if !imported.offered(nativeID) {
		return nil, false, connect.NewError(connect.CodeFailedPrecondition, errors.New("the conversation is one Hermesh began itself"))
	}

	conv, err := imp.ReadNativeSession(ctx, instCfg, nativeID, importMaxTurns)
	if err != nil {
		return nil, false, connect.NewError(connect.CodeUnavailable, err)
	}
	dir := ws.Path
	if dir == "" || realDir(conv.Cwd) != realDir(dir) {
		return nil, false, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("the conversation is in %s, not in the project's folder %s", conv.Cwd, dir))
	}
	// It goes on with the model it was using, when the agent recorded it; else the default.
	want := &sessionv1.ModelSelection{InstanceId: instCfg.InstanceId, Model: conv.Model}
	if conv.Model != "" && conv.Effort != "" {
		want.Options = map[string]*sessionv1.OptionValue{"reasoningEffort": {Kind: &sessionv1.OptionValue_StringValue{StringValue: conv.Effort}}}
	}
	sel, err := e.completeSelection(ctx, instCfg, dir, want)
	if err != nil && want.Model != "" {
		// A model the agent no longer offers: the default.
		sel, err = e.completeSelection(ctx, instCfg, dir, &sessionv1.ModelSelection{InstanceId: instCfg.InstanceId})
	}
	if err != nil {
		return nil, false, err
	}

	locale := runtime.ResolveLocale("")
	title := runtime.CleanTitle(conv.Title)
	if title == "" {
		first := conv.Preview
		if first == "" && len(conv.Turns) > 0 {
			first = conv.Turns[0].Prompt
		}
		title, _ = runtime.DeriveSeedTitle(first, nil, locale)
	}
	runtimeMode := defaultRuntimeModeFor(p, identityv1.RuntimeMode_RUNTIME_MODE_UNSPECIFIED)
	strategy := &sessionv1.WorkspaceStrategy{Mode: identityv1.Workspace_WORKSPACE_IN_PLACE, Branch: vcs.CurrentBranch(ctx, dir)}
	if len(ws.Members) > 0 {
		// Begun in a project group's root folder: an in-place session of the group, with all
		// its projects, each on its own branch (docs/project-groups.md §4.10 item 6).
		members, _, err := e.planGroup(ctx, projectID, dir, ws.Members)
		if err != nil {
			return nil, false, err
		}
		strategy = &sessionv1.WorkspaceStrategy{Mode: identityv1.Workspace_WORKSPACE_IN_PLACE, Members: members}
	}
	sessionID := e.newSessionID()
	ps := &sessionv1.ProviderSession{
		ProviderSessionId: newID("ps"),
		SessionId:         sessionID,
		InstanceId:        instCfg.InstanceId,
		Driver:            instCfg.Driver,
		NativeSessionId:   conv.ID,
		ResumeCursor:      conv.ID,
		SyncedRunOrdinal:  uint32(len(conv.Turns)),
	}
	// It keeps its times: it falls among the owner's sessions where it was.
	updatedAt := cmp.Or(conv.UpdatedAt, time.Now())
	sess = &sessionv1.Session{
		SessionId:            sessionID,
		MachineId:            e.currentMachineID(),
		ProjectId:            projectID,
		Title:                title,
		TitleLocale:          locale,
		TitleState:           sessionv1.TitleState_TITLE_STATE_FINAL,
		TitleSeq:             1,
		Status:               sessionv1.SessionStatus_SESSION_STATUS_IDLE,
		CreatedBy:            "owner",
		CreatedAt:            timestamppb.New(cmp.Or(conv.CreatedAt, updatedAt)),
		UpdatedAt:            timestamppb.New(updatedAt),
		ModelSelection:       sel,
		RuntimeMode:          runtimeMode,
		EffectiveRuntimeMode: policy.EffectiveMode(e.machineMax(), p.GrantCeiling, runtimeMode),
		MaxRuntimeMode:       policy.EffectiveCeiling(e.machineMax(), p.GrantCeiling),
		InteractionMode:      sessionv1.InteractionMode_INTERACTION_MODE_CODE,
		// It goes on where the conversation was: in the project's folder, on its branch.
		WorkspaceStrategy:       strategy,
		Actor:                   proto.Clone(p.Actor).(*sessionv1.Actor),
		Lineage:                 &sessionv1.SessionLineage{Relationship: "root", Controllable: true},
		Progress:                &sessionv1.SessionProgress{TurnCount: uint32(len(conv.Turns))},
		ActiveProviderSessionId: ps.ProviderSessionId,
		ImportedFrom:            &sessionv1.ImportedFrom{Driver: importAgent(instCfg), EarlierOmitted: conv.Earlier, NativeId: nativeID},
	}
	put := func(tx *store.Tx) error {
		syncSessionSummary(sess)
		return tx.PutSessionPreserveUpdatedAt(sess)
	}

	events, err := e.st.Mutate(func(tx *store.Tx) error {
		// First, for its items' sequence; again at the end, with its last reply.
		if err := put(tx); err != nil {
			return err
		}
		if err := tx.PutProviderSession(ps); err != nil {
			return err
		}
		for i, turn := range conv.Turns {
			startedAt := timestamppb.New(cmp.Or(turn.StartedAt, updatedAt))
			completedAt := timestamppb.New(cmp.Or(turn.CompletedAt, turn.StartedAt, updatedAt))
			run := &sessionv1.Run{
				RunId:             newID("run"),
				SessionId:         sessionID,
				Ordinal:           uint32(i + 1),
				Status:            turn.Status,
				Author:            proto.Clone(p.Actor).(*sessionv1.Actor),
				Prompt:            turn.Prompt,
				Intent:            sessionv1.DispatchIntent_DISPATCH_INTENT_START,
				ModelSelection:    proto.Clone(sel).(*sessionv1.ModelSelection),
				RuntimeMode:       sess.EffectiveRuntimeMode,
				InteractionMode:   sess.InteractionMode,
				ProviderSessionId: ps.ProviderSessionId,
				CreatedAt:         startedAt,
				StartedAt:         startedAt,
				CompletedAt:       completedAt,
				NativeUserItemId:  turn.ID,
				NativeLastItemId:  turn.ID,
			}
			if err := tx.PutRun(run); err != nil {
				return err
			}
			if err := tx.PutTurnItem(&sessionv1.TurnItem{
				ItemId:    newID("itm"),
				SessionId: sessionID,
				RunId:     run.RunId,
				Kind:      sessionv1.TurnItemKind_TURN_ITEM_KIND_USER_MESSAGE,
				Status:    "completed",
				Actor:     proto.Clone(p.Actor).(*sessionv1.Actor),
				Text:      turn.Prompt,
				CreatedAt: startedAt,
			}); err != nil {
				return err
			}
			for _, reply := range turn.Replies {
				if err := tx.PutTurnItem(&sessionv1.TurnItem{
					ItemId:    newID("itm"),
					SessionId: sessionID,
					RunId:     run.RunId,
					Kind:      sessionv1.TurnItemKind_TURN_ITEM_KIND_ASSISTANT_MESSAGE,
					Status:    "completed",
					Text:      reply,
					CreatedAt: completedAt,
				}); err != nil {
					return err
				}
				sess.Result = reply
				sess.Progress.LastMessageExcerpt = excerptText(reply, 240)
			}
		}
		if err := put(tx); err != nil {
			return err
		}
		return tx.AppendEvent(&sessionv1.SessionEvent{SessionId: sessionID, Type: "session.created", Session: sess})
	})
	if err != nil {
		return nil, false, err
	}
	e.publish(events, nil)
	return proto.Clone(sess).(*sessionv1.Session), false, nil
}
