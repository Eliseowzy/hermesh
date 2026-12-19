package owner

import (
	"context"

	"google.golang.org/protobuf/proto"

	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	machinev1 "github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1"
)

// Projects' icons (docs/project-icons.md): this device's own machine is read
// in process; another's picture is read once and kept here, so it also shows
// while that machine is offline.

const kProjectPicture = "project_picture:" // + machine/project: the machinev1.ProjectPicture last read

func (o *Owner) ProjectPictures(ctx context.Context, req *localv1.ListProjectPicturesRequest) (*machinev1.ListProjectPicturesResponse, error) {
	if l := o.local(); l != nil && l.MachineID() == req.MachineId {
		return l.ProjectPictures(req.ProjectId, req.Again)
	}
	n, err := o.machineClient(ctx, req.MachineId)
	if err != nil {
		return nil, err
	}
	return n.Admin.ListProjectPictures(ctx, &machinev1.ListProjectPicturesRequest{ProjectId: req.ProjectId, Again: req.Again})
}

func (o *Owner) ProjectPicture(ctx context.Context, req *localv1.GetProjectPictureRequest) (*machinev1.ProjectPicture, error) {
	if l := o.local(); l != nil && l.MachineID() == req.MachineId {
		return l.ProjectPicture(req.ProjectId, req.Picture)
	}
	key := kProjectPicture + req.MachineId + "/" + req.ProjectId
	kept := &machinev1.ProjectPicture{}
	if b, err := o.st.get(key); err == nil && proto.Unmarshal(b, kept) == nil && kept.Picture == req.Picture && req.Picture != "" {
		return kept, nil
	}
	n, err := o.machineClient(ctx, req.MachineId)
	if err != nil {
		return nil, err
	}
	p, err := n.Admin.GetProjectPicture(ctx, &machinev1.GetProjectPictureRequest{ProjectId: req.ProjectId, Picture: req.Picture})
	if err != nil {
		return nil, err
	}
	b, err := proto.Marshal(p)
	if err == nil {
		err = o.st.set(key, b)
	}
	if err != nil {
		o.log.Warn("a project's picture was not kept", "err", err)
	}
	return p, nil
}

func (o *Owner) SetProjectIcon(ctx context.Context, req *localv1.SetProjectIconRequest) (*machinev1.SetProjectIconResponse, error) {
	if l := o.local(); l != nil && l.MachineID() == req.MachineId {
		icon, err := l.SetProjectIcon(req.ProjectId, req.Icon)
		return &machinev1.SetProjectIconResponse{Icon: icon}, err
	}
	n, err := o.machineClient(ctx, req.MachineId)
	if err != nil {
		return nil, err
	}
	return n.Admin.SetProjectIcon(ctx, &machinev1.SetProjectIconRequest{ProjectId: req.ProjectId, Icon: req.Icon})
}
