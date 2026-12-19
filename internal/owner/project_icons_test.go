package owner

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	machinev1 "github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1"
	"github.com/hermeshai/hermesh/internal/machine"
	"github.com/hermeshai/hermesh/pkg/identity"
	"github.com/hermeshai/hermesh/pkg/relay"
)

// Over a real relay: another machine's project shows its icon, its picture
// is read once and stays readable here while that machine is off, and a
// choice is kept there.
func TestRemoteProjectIcon(t *testing.T) {
	dir := t.TempDir()
	st, err := relay.OpenStore(filepath.Join(dir, "relay.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	root, _ := identity.GenerateKey()
	rootPub := identity.MarshalPublicKey(root.Public())
	ownerID := identity.OwnerID(rootPub)
	rc, _ := identity.Sign(&identityv1.RootCert{OwnerId: ownerID, Version: 1, IssuedAt: timestamppb.Now(),
		RootKeys: []*identityv1.RootKey{{PublicKey: rootPub, Label: "root"}}}, root)
	chain := &identityv1.RootChain{Certs: []*identityv1.Signed{rc}}
	devKey, _ := identity.GenerateKey()
	devCert, _ := identity.Sign(&identityv1.OwnerDeviceCert{OwnerId: ownerID, DevicePublicKey: identity.MarshalPublicKey(devKey.Public()), Label: "Mac", IssuedAt: timestamppb.Now()}, root)
	if err := st.SaveClaim(ownerID, chain, devCert); err != nil {
		t.Fatal(err)
	}
	mach, err := machine.Open(machine.Config{DataDir: filepath.Join(dir, "machine")})
	if err != nil {
		t.Fatal(err)
	}
	id := mach.MachineID()
	machCert, _ := identity.Sign(&identityv1.MachineCert{OwnerId: ownerID, MachineId: id, MachinePublicKey: mach.PublicKeySPKI(), IssuedAt: timestamppb.Now()}, root)
	if err := st.PutMachineCert(ownerID, id, machCert); err != nil {
		t.Fatal(err)
	}
	rs, err := relay.New(relay.Config{Backend: st})
	if err != nil {
		t.Fatal(err)
	}
	defer rs.Close()
	srv := httptest.NewServer(rs.Handler())
	defer srv.Close()
	if err := mach.Install(ownerID, srv.URL, chain, machCert); err != nil {
		t.Fatal(err)
	}

	// Its project, with a logo and a favicon.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	project := t.TempDir()
	for k, name := range []string{"logo.png", "favicon.png"} {
		img := image.NewNRGBA(image.Rect(0, 0, 64, 64))
		for i := range 64 * 64 {
			img.Set(i%64, i/64, color.NRGBA{uint8(90 * k), uint8(i), uint8(i / 16), 255})
		}
		var b bytes.Buffer
		png.Encode(&b, img)
		if err := os.WriteFile(filepath.Join(project, name), b.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := mach.Local().ApplySettings(ctx, func(c *identityv1.AdminCommand) {
		c.Command = &identityv1.AdminCommand_AddProject{AddProject: &identityv1.AddProject{ProjectId: "app", Path: project}}
	}); err != nil {
		t.Fatal(err)
	}
	runCtx, stopRun := context.WithCancel(context.Background())
	ran := make(chan struct{})
	go func() { defer close(ran); _ = mach.Run(runCtx) }()
	stop := func() { stopRun(); <-ran; mach.Close() }
	stopped := false
	defer func() {
		if !stopped {
			stop()
		}
	}()

	d, err := Open(Config{DataDir: filepath.Join(dir, "device"), NoLocalMachine: true})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	o := d.owner()
	if err := o.saveIdentity(ownerID, srv.URL, rootPub, chain, devKey, devCert, ""); err != nil {
		t.Fatal(err)
	}
	l := &localService{d: d}
	shown := func() *machinev1.ProjectIcon {
		res, err := l.ListProjects(ctx, &localv1.ListProjectsRequest{})
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range res.Projects {
			if p.ProjectId == "app" {
				return p.Icon
			}
		}
		return nil
	}
	for shown().GetPicture() == "" {
		if ctx.Err() != nil {
			t.Fatal("no icon shown")
		}
		time.Sleep(50 * time.Millisecond)
	}
	list, err := l.ListProjectPictures(ctx, &localv1.ListProjectPicturesRequest{MachineId: id, ProjectId: "app"})
	if err != nil || len(list.Pictures) != 2 {
		t.Fatalf("choices %v, %v", list, err)
	}
	other := list.Pictures[1]
	if _, err := l.SetProjectIcon(ctx, &localv1.SetProjectIconRequest{MachineId: id, ProjectId: "app", Icon: &machinev1.ProjectIcon{Picture: other.Picture}}); err != nil {
		t.Fatal(err)
	}
	icon := shown()
	if icon.Picture != other.Picture || icon.ChosenAt == nil {
		t.Fatalf("shows %v, chose %s", icon, other.Picture)
	}
	get := &localv1.GetProjectPictureRequest{MachineId: id, ProjectId: "app", Picture: icon.Picture}
	if p, err := l.GetProjectPicture(ctx, get); err != nil || !bytes.Equal(p.Data, other.Data) {
		t.Fatalf("the picture: %v", err)
	}

	stop()
	stopped = true
	if p, err := l.GetProjectPicture(ctx, get); err != nil || !bytes.Equal(p.Data, other.Data) {
		t.Fatalf("the picture while its machine is off: %v", err)
	}
	short, done := context.WithTimeout(ctx, 5*time.Second)
	defer done()
	if _, err := l.SetProjectIcon(short, &localv1.SetProjectIconRequest{MachineId: id, ProjectId: "app"}); err == nil {
		t.Fatal("changed while its machine is off")
	} else {
		t.Logf("changing it while its machine is off: %v (%v)", err, connect.CodeOf(err))
	}
}
