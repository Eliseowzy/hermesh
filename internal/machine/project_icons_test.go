package machine

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	machinev1 "github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1"
	"github.com/hermeshai/hermesh/internal/kernel"
)

// drawIcon writes a 64-pixel icon to a file in a repository; a different
// seed is a different picture.
func drawIcon(t *testing.T, dir, name string, seed uint8) {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	for y := range 64 {
		for x := range 64 {
			img.Set(x, y, color.NRGBA{seed, uint8(x * 4), uint8(y) * seed, 255})
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if isRepoTop(dir) {
		if out, err := git(context.Background(), dir, "add", "-A"); err != nil {
			t.Fatal(out, err)
		}
	}
}

func shownIcon(t *testing.T, n *Machine, id string) *machinev1.ProjectIcon {
	t.Helper()
	res, err := n.Local().ListProjects(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range res.Projects {
		if p.ProjectId == id {
			return p.Icon
		}
	}
	t.Fatalf("no project %s", id)
	return nil
}

// looks is how many looks at projects so far found nothing touched, only an
// index touched, and an icon anew.
func looks() [3]int64 { return [3]int64{mIconSame.Value(), mIconIndex.Value(), mIconFound.Value()} }

// looked waits for the looks under way and returns what they came to.
func looked(n *Machine, before [3]int64) [3]int64 {
	n.icons().work.Wait()
	now := looks()
	return [3]int64{now[0] - before[0], now[1] - before[1], now[2] - before[2]}
}

func iconMachine(t *testing.T, dir string) *Machine {
	t.Helper()
	n, err := Open(Config{DataDir: dir, Discoverers: map[string]AgentDiscoverer{}})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// A project's icon is found when it is added, and kept: listing projects
// never looks at files, a restart finds it stored, and only a changed image
// has it found again.
func TestProjectIconIsFoundOnce(t *testing.T) {
	data := t.TempDir()
	n := iconMachine(t, data)
	repo := testRepo(t)
	drawIcon(t, repo, "assets/logo.png", 40)
	at := looks()
	if err := addProject(n, &identityv1.AddProject{ProjectId: "app", Path: repo}); err != nil {
		t.Fatal(err)
	}
	if got := looked(n, at); got != [3]int64{0, 0, 1} {
		t.Fatalf("adding it: %v", got)
	}
	first := shownIcon(t, n, "app")
	if first.GetPicture() == "" || first.ChosenAt != nil {
		t.Fatalf("shows %v", first)
	}
	pic, err := n.ProjectPicture("app", first.Picture)
	if err != nil || pic.MediaType != "image/png" || len(pic.Data) == 0 {
		t.Fatalf("picture %v, %v", pic, err)
	}

	at = looks()
	for range 100 {
		shownIcon(t, n, "app")
	}
	if got := looked(n, at); got != [3]int64{} {
		t.Fatalf("listing projects looked at files: %v", got)
	}
	n.icons().checkAll(false) // as a device that connects
	if got := looked(n, at); got != [3]int64{1, 0, 0} {
		t.Fatalf("nothing touched: %v", got)
	}

	if err := n.Close(); err != nil {
		t.Fatal(err)
	}
	n = iconMachine(t, data)
	defer func() { n.Close() }()
	if got := shownIcon(t, n, "app"); !proto.Equal(got, first) {
		t.Fatalf("after a restart %v, was %v", got, first)
	}
	at = looks()
	n.icons().checkAll(true)
	if got := looked(n, at); got != [3]int64{1, 0, 0} {
		t.Fatalf("hermeshd's start: %v", got)
	}

	os.WriteFile(filepath.Join(repo, "main.go"), []byte("package main\n"), 0o644)
	if out, err := git(context.Background(), repo, "add", "-A"); err != nil {
		t.Fatal(out, err)
	}
	at = looks()
	n.icons().check("app")
	if got := looked(n, at); got != [3]int64{0, 1, 0} {
		t.Fatalf("another file added: %v", got)
	}

	drawIcon(t, repo, "assets/logo.png", 200)
	from := n.changes().n
	n.icons().check("app")
	looked(n, at)
	second := shownIcon(t, n, "app")
	if second.Picture == "" || second.Picture == first.Picture || second.Color != first.Color {
		t.Fatalf("a new logo: %v, was %v", second, first)
	}
	if _, changed, _ := n.changes().since(from); len(changed) != 1 || changed[0] != "app" {
		t.Fatalf("watchers hear of %v", changed)
	}
	if _, err := n.ProjectPicture("app", first.Picture); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("the old picture: %v", err)
	}
}

// A folder without git is looked through when hermeshd starts and when the
// owner asks, not when a device connects.
func TestProjectIconWithoutGit(t *testing.T) {
	n := iconMachine(t, t.TempDir())
	defer n.Close()
	dir := t.TempDir()
	if err := addProject(n, &identityv1.AddProject{ProjectId: "notes", Path: dir, Workspace: identityv1.Workspace_WORKSPACE_IN_PLACE}); err != nil {
		t.Fatal(err)
	}
	looked(n, looks())
	if got := shownIcon(t, n, "notes"); got == nil || got.Picture != "" {
		t.Fatalf("shows %v", got)
	}
	drawIcon(t, dir, "logo.png", 40)
	n.icons().checkAll(false)
	looked(n, looks())
	if got := shownIcon(t, n, "notes"); got.Picture != "" {
		t.Fatalf("a device that connects had it looked through")
	}
	n.icons().checkAll(true)
	looked(n, looks())
	if got := shownIcon(t, n, "notes"); got.Picture == "" {
		t.Fatalf("not found at hermeshd's start")
	}
	drawIcon(t, dir, "logo.png", 90)
	was := shownIcon(t, n, "notes").Picture
	if _, err := n.ProjectPictures("notes", true); err != nil {
		t.Fatal(err)
	}
	if got := shownIcon(t, n, "notes"); got.Picture == was {
		t.Fatalf("not found when the owner asks")
	}
}

// What the owner chose stays through looking again, the file going, and a
// restart, until it is reset or the project removed.
func TestProjectIconChosen(t *testing.T) {
	data := t.TempDir()
	n := iconMachine(t, data)
	defer func() { n.Close() }()
	repo := testRepo(t)
	drawIcon(t, repo, "assets/logo.png", 40)
	drawIcon(t, repo, "web/public/favicon.png", 120)
	if err := addProject(n, &identityv1.AddProject{ProjectId: "app", Path: repo}); err != nil {
		t.Fatal(err)
	}
	looked(n, looks())
	found := shownIcon(t, n, "app")
	list, err := n.ProjectPictures("app", false)
	if err != nil || len(list.Pictures) != 2 || list.Pictures[0].Picture != found.Picture {
		t.Fatalf("choices %v, %v", list, err)
	}

	other := list.Pictures[1]
	got, err := n.SetProjectIcon("app", &machinev1.ProjectIcon{Picture: other.Picture, Color: 3, NoLetter: true})
	if err != nil || got.Picture != other.Picture || got.ChosenAt == nil || !proto.Equal(got, shownIcon(t, n, "app")) {
		t.Fatalf("chose %v, %v", got, err)
	}
	os.Remove(filepath.Join(repo, other.Path))
	git(context.Background(), repo, "add", "-A")
	n.icons().check("app")
	looked(n, looks())
	if err := n.Close(); err != nil {
		t.Fatal(err)
	}
	n = iconMachine(t, data)
	if now := shownIcon(t, n, "app"); !proto.Equal(now, got) {
		t.Fatalf("after a restart %v, chose %v", now, got)
	}
	if p, err := n.ProjectPicture("app", other.Picture); err != nil || !bytes.Equal(p.Data, other.Data) {
		t.Fatalf("the chosen picture after its file went: %v", err)
	}
	// Its colour and letter alone, the picture kept though its file went.
	if _, err := n.SetProjectIcon("app", &machinev1.ProjectIcon{Picture: other.Picture, Color: 4}); err != nil {
		t.Fatal(err)
	}

	for _, bad := range []struct {
		id   string
		icon *machinev1.ProjectIcon
		code connect.Code
	}{
		{"app", &machinev1.ProjectIcon{Color: iconColors}, connect.CodeInvalidArgument},
		{"app", &machinev1.ProjectIcon{Picture: "../../etc/passwd"}, connect.CodeNotFound},
		{"gone", &machinev1.ProjectIcon{}, connect.CodeNotFound},
	} {
		if _, err := n.SetProjectIcon(bad.id, bad.icon); connect.CodeOf(err) != bad.code {
			t.Errorf("%v: %v, want %v", bad.icon, err, bad.code)
		}
	}

	if got, err := n.SetProjectIcon("app", nil); err != nil || !proto.Equal(got, found) {
		t.Fatalf("reset to %v, %v; found was %v", got, err, found)
	}
	n.SetProjectIcon("app", &machinev1.ProjectIcon{Color: 5})
	if got, err := n.SetProjectIcon("app", &machinev1.ProjectIcon{Picture: found.Picture, Color: 5}); err != nil || !proto.Equal(got, found) {
		t.Fatalf("chose what is found: %v, %v", got, err)
	}
	n.SetProjectIcon("app", &machinev1.ProjectIcon{Color: 5})
	if err := removeProject(n, "app"); err != nil {
		t.Fatal(err)
	}
	if err := addProject(n, &identityv1.AddProject{ProjectId: "app", Path: repo}); err != nil {
		t.Fatal(err)
	}
	looked(n, looks())
	if got := shownIcon(t, n, "app"); !proto.Equal(got, found) {
		t.Fatalf("removed and added again: %v", got)
	}
}

// Projects get different colours while there are enough; a project group is
// a colour block, with its members' icons to choose from; the temporary
// workspace has no icon.
func TestProjectIconColorsAndGroups(t *testing.T) {
	n := iconMachine(t, t.TempDir())
	defer n.Close()
	api, web := testRepo(t), testRepo(t)
	drawIcon(t, api, "logo.png", 40)
	drawIcon(t, web, "logo.png", 120)
	for id, dir := range map[string]string{"api": api, "web": web} {
		if err := addProject(n, &identityv1.AddProject{ProjectId: id, Path: dir}); err != nil {
			t.Fatal(err)
		}
	}
	if err := setGroup(n, "shop", "api", "web"); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"p1", "p2", "p3", "p4", "p5", "p6"} {
		if err := addProject(n, &identityv1.AddProject{ProjectId: id, Path: t.TempDir(), Workspace: identityv1.Workspace_WORKSPACE_IN_PLACE}); err != nil {
			t.Fatal(err)
		}
	}
	looked(n, looks())
	used := map[uint32]int{}
	res, _ := n.Local().ListProjects(context.Background())
	for _, p := range res.Projects {
		if p.ProjectId == kernel.ScratchProjectID {
			if p.Icon != nil {
				t.Errorf("the temporary workspace shows %v", p.Icon)
			}
			continue
		}
		used[p.Icon.Color]++
	}
	if len(used) != iconColors {
		t.Errorf("9 projects in %d colours: %v", len(used), used)
	}

	if got := shownIcon(t, n, "shop"); got.Picture != "" {
		t.Errorf("the group shows %v by itself", got)
	}
	list, err := n.ProjectPictures("shop", true)
	if err != nil || len(list.Pictures) != 2 || list.Pictures[0].Path != "api/logo.png" || list.Pictures[1].Path != "web/logo.png" {
		t.Fatalf("the group's choices: %v, %v", list, err)
	}
	if got, err := n.SetProjectIcon("shop", &machinev1.ProjectIcon{Picture: list.Pictures[1].Picture}); err != nil || got.Picture != shownIcon(t, n, "web").Picture {
		t.Fatalf("chose %v, %v", got, err)
	}
}

// A finished turn has its project looked at; only the owner's devices are
// told of icons and may ask for them.
func TestProjectIconAfterATurnAndForWhom(t *testing.T) {
	w := newShareWorld(t, nil)
	if got := shownIcon(t, w.n, "demo"); got == nil || got.Picture != "" {
		t.Fatalf("shows %v", got)
	}
	p, _ := w.n.st.Project("demo")
	drawIcon(t, p.Path, "logo.png", 40)
	id := w.start("hello")
	w.wait(id, idle)
	waitFor(t, "the icon", func() bool { return shownIcon(t, w.n, "demo").Picture != "" })

	agent := &Principal{Kind: PrincipalClient, Grant: &identityv1.Grant{ProjectIds: []string{"*"}}}
	res, err := (&machineService{n: w.n}).projects(context.Background(), agent, false)
	if err != nil || len(res.Projects) == 0 {
		t.Fatal(res, err)
	}
	for _, pr := range res.Projects {
		if pr.Icon != nil {
			t.Errorf("an agent is told of %v", pr.Icon)
		}
	}
	for name, p := range map[string]*Principal{"an agent": agent, "a visitor": {Kind: PrincipalVisitor}} {
		ctx := context.WithValue(context.Background(), principalKey{}, p)
		a := &adminService{n: w.n}
		_, e1 := a.ListProjectPictures(ctx, &machinev1.ListProjectPicturesRequest{ProjectId: "demo"})
		_, e2 := a.GetProjectPicture(ctx, &machinev1.GetProjectPictureRequest{ProjectId: "demo"})
		_, e3 := a.SetProjectIcon(ctx, &machinev1.SetProjectIconRequest{ProjectId: "demo"})
		for _, err := range []error{e1, e2, e3} {
			if connect.CodeOf(err) != connect.CodePermissionDenied {
				t.Errorf("%s: %v", name, err)
			}
		}
	}
	watch, err := w.mustVisit(w.share("sh1", id, nil)).machine.Watch(context.Background(), &machinev1.WatchRequest{})
	if err != nil {
		t.Fatal(err)
	}
	defer watch.Close()
	if !watch.Receive() || len(watch.Msg().Projects) != 1 || watch.Msg().Projects[0].Icon != nil {
		t.Errorf("a visitor is sent %v, %v", watch.Msg().GetProjects(), watch.Err())
	}
}
