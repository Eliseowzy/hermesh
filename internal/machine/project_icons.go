package machine

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"path"
	"sync"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	machinev1 "github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1"
	"github.com/hermeshai/hermesh/internal/kernel"
	"github.com/hermeshai/hermesh/internal/kernel/vcs"
	"github.com/hermeshai/hermesh/internal/projecticon"
	"github.com/hermeshai/hermesh/pkg/metrics"
)

// Projects' icons (docs/project-icons.md). Listing projects only reads what
// is held in memory. Looking at their files happens apart from it, when a
// project is added, hermeshd starts, a device connects or a turn ends.

const (
	kProjectIcon       = "project_icon:"        // + project: iconFound
	kProjectIconChosen = "project_icon_chosen:" // + project: iconChosen
	iconColors         = 8
	iconChoices        = 12
)

// What looking at a project came to: nothing touched since the last look; its
// index touched, the images in it the same; or its icon found anew.
var (
	mIconSame   = metrics.Default.Counter(`hermesh_project_icon_looks_total{result="same"}`)
	mIconIndex  = metrics.Default.Counter(`hermesh_project_icon_looks_total{result="index"}`)
	mIconFound  = metrics.Default.Counter(`hermesh_project_icon_looks_total{result="found"}`)
	mIconLooked = metrics.Default.Histogram("hermesh_project_icon_look_seconds")
)

// iconFound is what a project shows by itself, as stored.
type iconFound struct {
	Seen    projecticon.Seen
	Color   uint32 // given once, when the project is first seen
	Picture []byte `json:",omitempty"`
}

// iconChosen is what the owner chose, as stored: with the picture itself,
// for the file it came from may go.
type iconChosen struct {
	At       time.Time
	Color    uint32
	NoLetter bool
	Picture  []byte `json:",omitempty"`
}

func (c iconChosen) icon() *machinev1.ProjectIcon {
	return &machinev1.ProjectIcon{Picture: pictureName(c.Picture), Color: c.Color, NoLetter: c.NoLetter, ChosenAt: timestamppb.New(c.At)}
}

// heldIcon is a project's icon in memory, its pictures by name only. The
// messages in it are never changed, only replaced.
type heldIcon struct {
	seen   projecticon.Seen
	found  *machinev1.ProjectIcon
	chosen *machinev1.ProjectIcon // nil: found is shown
}

func (i *heldIcon) shown() *machinev1.ProjectIcon { return cmp.Or(i.chosen, i.found) }

type projectIcons struct {
	n *Machine

	mu     sync.Mutex
	held   map[string]*heldIcon // by project; nil before the first use
	todo   map[string]bool      // projects to look at; true: even without a sign of change
	busy   bool                 // a goroutine is at them
	closed bool
	work   sync.WaitGroup
}

// icons is the machine's project icons, made on first use.
func (n *Machine) icons() *projectIcons {
	n.iconsOnce.Do(func() { n.projectIcons = &projectIcons{n: n, todo: map[string]bool{}} })
	return n.projectIcons
}

func (s *projectIcons) close() {
	s.mu.Lock()
	s.closed = true
	clear(s.todo)
	s.mu.Unlock()
	s.work.Wait()
}

// icon is what p is told to show for a project: only the owner's devices
// show icons, and the temporary workspace has none.
func (s *projectIcons) icon(p *Principal, id string) *machinev1.ProjectIcon {
	if p.Kind != PrincipalOwner || id == kernel.ScratchProjectID {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.heldLocked(id).shown()
}

// heldLocked is a project's icon; a project first seen gets a colour no
// other here has, while there is one.
func (s *projectIcons) heldLocked(id string) *heldIcon {
	if s.held == nil {
		s.held = map[string]*heldIcon{}
		all, _ := s.n.st.Projects()
		for _, p := range all {
			var f iconFound
			if !s.stored(kProjectIcon+p.ID, &f) {
				continue
			}
			i := &heldIcon{seen: f.Seen, found: &machinev1.ProjectIcon{Picture: pictureName(f.Picture), Color: f.Color}}
			var c iconChosen
			if s.stored(kProjectIconChosen+p.ID, &c) {
				i.chosen = c.icon()
			}
			s.held[p.ID] = i
		}
	}
	if i := s.held[id]; i != nil {
		return i
	}
	var used [iconColors]bool
	for _, i := range s.held {
		used[i.found.Color] = true
	}
	h := fnv.New32a()
	h.Write([]byte(id))
	color := h.Sum32() % iconColors
	for k := range uint32(iconColors) {
		if c := (color + k) % iconColors; !used[c] {
			color = c
			break
		}
	}
	i := &heldIcon{found: &machinev1.ProjectIcon{Color: color}}
	s.held[id] = i
	s.store(kProjectIcon+id, iconFound{Color: color})
	return i
}

func (s *projectIcons) stored(key string, v any) bool {
	b, err := s.n.st.Get(key)
	return err == nil && b != nil && json.Unmarshal(b, v) == nil
}

func (s *projectIcons) store(key string, v any) error {
	b, err := json.Marshal(v)
	if err == nil {
		err = s.n.st.Set(key, b)
	}
	if err != nil {
		s.n.log.Warn("a project's icon was not kept", "err", err)
	}
	return err
}

func pictureName(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	return projecticon.Hash(b)
}

// forget drops a removed project's icon, with what the owner chose.
func (s *projectIcons) forget(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.held, id)
	delete(s.todo, id)
	_ = s.n.st.Delete(kProjectIcon + id)
	_ = s.n.st.Delete(kProjectIconChosen + id)
}

// check has projects looked at soon, one at a time; it returns at once.
func (s *projectIcons) check(ids ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.checkLocked(false, ids...)
}

func (s *projectIcons) checkLocked(again bool, ids ...string) {
	if s.closed || len(ids) == 0 {
		return
	}
	for _, id := range ids {
		s.todo[id] = s.todo[id] || again
	}
	if !s.busy {
		s.busy = true
		s.work.Go(s.lookAll)
	}
}

// checkAll has every project looked at; at hermeshd's start, those without
// git too, which show no sign of what changed.
func (s *projectIcons) checkAll(start bool) {
	all, err := s.n.st.Projects()
	if err != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range all {
		if p.ID == kernel.ScratchProjectID {
			continue
		}
		s.checkLocked(start && !p.Group() && s.heldLocked(p.ID).seen.IndexLen == 0, p.ID)
	}
}

func (s *projectIcons) lookAll() {
	for {
		s.mu.Lock()
		var id string
		var again bool
		for id, again = range s.todo {
			break
		}
		if len(s.todo) == 0 {
			s.busy = false
			s.mu.Unlock()
			return
		}
		delete(s.todo, id)
		s.mu.Unlock()
		s.look(id, again)
	}
}

// look looks at a project's files, and tells those who watch if it shows
// another icon by itself now.
func (s *projectIcons) look(id string, again bool) {
	p, err := s.n.st.Project(id)
	if err != nil || p == nil || id == kernel.ScratchProjectID {
		return
	}
	if p.Group() { // a colour block by itself; a turn in it may have changed its members
		s.check(p.Members...)
		return
	}
	s.mu.Lock()
	last := s.heldLocked(id).seen
	s.mu.Unlock()
	t0 := time.Now()
	icon, now, changed := projecticon.Look(s.folder(id, p.Path), last, again)
	mIconLooked.Since(t0)
	switch {
	case changed:
		mIconFound.Inc()
	case now != last:
		mIconIndex.Inc()
	default:
		mIconSame.Inc()
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.held[id]
	if i == nil {
		return // removed meanwhile
	}
	i.seen = now
	if !changed {
		return // not stored: after a restart this costs one more look at the index
	}
	f := iconFound{Seen: now, Color: i.found.Color}
	if icon != nil {
		f.Picture = icon.Picture
	}
	s.store(kProjectIcon+id, f)
	if name := pictureName(f.Picture); name != i.found.Picture {
		i.found = &machinev1.ProjectIcon{Picture: name, Color: f.Color}
		s.n.changes().project(id)
	}
}

func (s *projectIcons) folder(id, dir string) projecticon.Project {
	return projecticon.Project{
		Root: dir,
		Names: func() []string {
			return []string{id, path.Base(vcs.ProbeRepoFingerprint(context.Background(), dir).CanonicalRemote)}
		},
		Git: func(args ...string) (string, error) { return git(context.Background(), dir, args...) },
	}
}

// choices is the icons in a project's files, best first; of a group, those
// of its root folder and its members, each one's best before any's second.
func (s *projectIcons) choices(p *Project) ([]projecticon.Icon, error) {
	if !p.Group() {
		return projecticon.Choices(s.folder(p.ID, p.Path), iconChoices), nil
	}
	var lists [][]projecticon.Icon
	if p.Path != "" {
		lists = append(lists, projecticon.Choices(s.folder(p.ID, p.Path), iconChoices))
	}
	for _, id := range p.Members {
		m, err := s.n.st.Project(id)
		if err != nil {
			return nil, err
		}
		if m == nil {
			continue
		}
		list := projecticon.Choices(s.folder(id, m.Path), iconChoices)
		for i := range list {
			list[i].Path = id + "/" + list[i].Path
		}
		lists = append(lists, list)
	}
	var out []projecticon.Icon
	have := map[string]bool{}
	for k := range iconChoices {
		for _, l := range lists {
			if k < len(l) && len(out) < iconChoices && !have[pictureName(l[k].Picture)] {
				have[pictureName(l[k].Picture)] = true
				out = append(out, l[k])
			}
		}
	}
	return out, nil
}

func (s *projectIcons) project(id string) (*Project, error) {
	p, err := s.n.st.Project(id)
	if err == nil && p == nil {
		err = connect.NewError(connect.CodeNotFound, fmt.Errorf("this machine has no project %q", id))
	}
	return p, err
}

// ProjectPictures is the icons to choose from for a project, read now; with
// again, what it shows by itself is found anew first.
func (n *Machine) ProjectPictures(id string, again bool) (*machinev1.ListProjectPicturesResponse, error) {
	s := n.icons()
	p, err := s.project(id)
	if err != nil {
		return nil, err
	}
	if again {
		s.look(id, true)
	}
	list, err := s.choices(p)
	if err != nil {
		return nil, err
	}
	out := &machinev1.ListProjectPicturesResponse{}
	for _, i := range list {
		out.Pictures = append(out.Pictures, &machinev1.ProjectPicture{Picture: pictureName(i.Picture), MediaType: projecticon.MediaType(i.Picture), Data: i.Picture, Path: i.Path})
	}
	return out, nil
}

// ProjectPicture is a picture that a project shows, or would by itself.
func (n *Machine) ProjectPicture(id, name string) (*machinev1.ProjectPicture, error) {
	var f iconFound
	var c iconChosen
	s := n.icons()
	s.stored(kProjectIcon+id, &f)
	if b := f.Picture; name != "" && pictureName(b) == name {
		return &machinev1.ProjectPicture{Picture: name, MediaType: projecticon.MediaType(b), Data: b}, nil
	}
	s.stored(kProjectIconChosen+id, &c)
	if b := c.Picture; name != "" && pictureName(b) == name {
		return &machinev1.ProjectPicture{Picture: name, MediaType: projecticon.MediaType(b), Data: b}, nil
	}
	return nil, connect.NewError(connect.CodeNotFound, errors.New("the project shows another icon now"))
}

// SetProjectIcon keeps what the owner chose for a project. Choosing what is
// found by itself, or nil, is no choice: what is found is shown from then on.
func (n *Machine) SetProjectIcon(id string, icon *machinev1.ProjectIcon) (*machinev1.ProjectIcon, error) {
	s := n.icons()
	p, err := s.project(id)
	if err != nil {
		return nil, err
	}
	if icon.GetColor() >= iconColors {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("a project's colour is 0 to %d", iconColors-1))
	}
	// The picture must be one this project has, so that no other file is ever read for it.
	var picture []byte
	if name := icon.GetPicture(); name != "" {
		if has, err := n.ProjectPicture(id, name); err == nil {
			picture = has.Data
		} else {
			list, err := s.choices(p)
			if err != nil {
				return nil, err
			}
			for _, c := range list {
				if pictureName(c.Picture) == name {
					picture = c.Picture
				}
			}
		}
		if picture == nil {
			return nil, connect.NewError(connect.CodeNotFound, errors.New("the project's files no longer hold that icon"))
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.heldLocked(id)
	if f := i.found; icon == nil || !icon.NoLetter && icon.Picture == f.Picture && (f.Picture != "" || icon.Color == f.Color) {
		if err := n.st.Delete(kProjectIconChosen + id); err != nil {
			return nil, err
		}
		i.chosen = nil
	} else {
		c := iconChosen{At: time.Now(), Color: icon.Color, NoLetter: icon.NoLetter, Picture: picture}
		if err := s.store(kProjectIconChosen+id, c); err != nil {
			return nil, err
		}
		i.chosen = c.icon()
	}
	n.changes().project(id)
	return i.shown(), nil
}

func (s *adminService) ListProjectPictures(ctx context.Context, req *machinev1.ListProjectPicturesRequest) (*machinev1.ListProjectPicturesResponse, error) {
	if principalFrom(ctx).Kind != PrincipalOwner {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("owner only"))
	}
	return s.n.ProjectPictures(req.ProjectId, req.Again)
}

func (s *adminService) GetProjectPicture(ctx context.Context, req *machinev1.GetProjectPictureRequest) (*machinev1.ProjectPicture, error) {
	if principalFrom(ctx).Kind != PrincipalOwner {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("owner only"))
	}
	return s.n.ProjectPicture(req.ProjectId, req.Picture)
}

func (s *adminService) SetProjectIcon(ctx context.Context, req *machinev1.SetProjectIconRequest) (*machinev1.SetProjectIconResponse, error) {
	if principalFrom(ctx).Kind != PrincipalOwner {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("owner only"))
	}
	icon, err := s.n.SetProjectIcon(req.ProjectId, req.Icon)
	return &machinev1.SetProjectIconResponse{Icon: icon}, err
}

// CheckProjectIcons has every project's icon checked, as when a device
// connects; it returns at once.
func (l *Local) CheckProjectIcons() { go l.n.icons().checkAll(false) }

func (l *Local) ProjectPictures(id string, again bool) (*machinev1.ListProjectPicturesResponse, error) {
	return l.n.ProjectPictures(id, again)
}

func (l *Local) ProjectPicture(id, name string) (*machinev1.ProjectPicture, error) {
	return l.n.ProjectPicture(id, name)
}

func (l *Local) SetProjectIcon(id string, icon *machinev1.ProjectIcon) (*machinev1.ProjectIcon, error) {
	return l.n.SetProjectIcon(id, icon)
}
