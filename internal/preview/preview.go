// Package preview tells what a signing request signs, from the exact bytes
// that will be signed (never from text hermeshd supplies), for a terminal
// signer: the Go port of the essentials of HermeshKit's SigningPreview
// (hermesh docs/onboarding.md §9.3). A request it cannot show in full is
// refused.
package preview

import (
	"bytes"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"google.golang.org/protobuf/proto"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	"github.com/hermeshai/hermesh/pkg/identity"
)

// Card is one request as the terminal shows it.
type Card struct {
	Title string
	// A verification code to compare with what the other side shows.
	Code    string
	Lines   []string
	Why     string
	Warning string
	// Own: this device's own (its setup, its join, its machine), signed
	// with its new key; a panel can tell such a batch in one line.
	Own bool
}

// Hints are names from hermeshd's lists; only ids come from the signed bytes.
type Hints struct {
	MachineNames map[string]string // machine id → name
	// Devices are the trusted devices (key id → name) before this request;
	// nil when they could not be listed.
	Devices map[string]string
}

// Refused: the request cannot be shown in full, so it is not signed.
type Refused struct{ Type, Why string }

func (r *Refused) Error() string { return fmt.Sprintf("can't show %s in full: %s", r.Type, r.Why) }

// told is a refusal said in the language Cards was asked for.
type told struct {
	r *Refused
	w words
}

func (t told) Error() string { return t.w.f("can't show %s in full: %s", t.r.Type, t.w.f(t.r.Why)) }
func (t told) Unwrap() error { return t.r }

// Cards tells a batch, in order, in lang (en, zh-CN); any request it can't
// show refuses all.
func Cards(reqs []*localv1.SigningRequest, h Hints, lang string) ([]Card, error) {
	reissue := isReissue(reqs, h)
	w := wordsFor(lang)
	var out []Card
	for _, r := range reqs {
		c, err := card(r, h, reissue, w)
		if refused, ok := err.(*Refused); ok {
			return nil, told{refused, w}
		}
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

// Match is the two digits to type on a device or machine that joins,
// which prove to it the approval is its owner's (docs/trusted-devices.md
// 4.2).
type Match struct {
	// Label is the device's name, "" for a machine or when the trusted
	// devices could not be listed.
	Label   string
	Digits  string
	Machine bool
}

// JoinMatch is the two digits a batch's signed bytes give, if it admits a
// device (a root cert that adds one) or a machine that asked for them;
// HermeshKit's SigningPreview.joinMatchCode.
func JoinMatch(reqs []*localv1.SigningRequest, h Hints) *Match {
	for _, r := range reqs {
		switch r.Type {
		case identity.MessageType(&identityv1.MachineCert{}):
			if r.ShowMatch {
				return &Match{Digits: identity.JoinMatchCode(r.Body), Machine: true}
			}
		case identity.MessageType(&identityv1.RootCert{}):
			c := &identityv1.RootCert{}
			// A device that scanned this device's join invite types none.
			if r.Invited || strict(r, c) != nil || c.Version < 2 {
				continue
			}
			if h.Devices == nil {
				return &Match{Digits: identity.JoinMatchCode(r.Body)}
			}
			for _, k := range c.RootKeys {
				if _, ok := h.Devices[identity.Fingerprint(k.PublicKey)]; !ok {
					return &Match{Label: k.Label, Digits: identity.JoinMatchCode(r.Body)}
				}
			}
		}
	}
	return nil
}

// strict parses the body as m and refuses one that does not re-serialize to
// exactly those bytes (an unknown field, or an encoding hermeshd would not
// produce): what is shown is then all that is signed.
func strict(r *localv1.SigningRequest, m proto.Message) error {
	if err := (proto.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(r.Body, m); err != nil {
		return &Refused{r.Type, "it can't be parsed"}
	}
	again, err := proto.MarshalOptions{Deterministic: true}.Marshal(m)
	if err != nil || !bytes.Equal(again, r.Body) {
		return &Refused{r.Type, "it holds something this signer doesn't know: the signer is older than Hermesh; update the signer"}
	}
	return nil
}

func card(r *localv1.SigningRequest, h Hints, reissue bool, w words) (Card, error) {
	if !bytes.Equal(r.Message, identity.SigningInput(r.Type, r.Body)) {
		return Card{}, &Refused{r.Type, "what would be signed isn't what would be shown"}
	}
	switch r.Type {
	case identity.MessageType(&identityv1.OwnerDeviceCert{}):
		m := &identityv1.OwnerDeviceCert{}
		if err := strict(r, m); err != nil {
			return Card{}, err
		}
		return Card{Title: w.f("Issue this computer a certificate for end-to-end connections"),
			Lines: []string{w.f("Device name: %s", m.Label), w.f("Fingerprint: %s", identity.ShortFingerprint(m.DevicePublicKey))},
			Why:   w.f("Hermesh here uses it for end-to-end encrypted connections to your machines."), Own: true}, nil
	case identity.MessageType(&identityv1.RootCert{}):
		m := &identityv1.RootCert{}
		if err := strict(r, m); err != nil {
			return Card{}, err
		}
		return root(m, h, r.Confirmed, w), nil
	case identity.MessageType(&identityv1.PairingRequest{}):
		m := &identityv1.PairingRequest{}
		if err := strict(r, m); err != nil {
			return Card{}, err
		}
		if m.Kind != identityv1.PairingKind_PAIRING_KIND_DEVICE {
			return Card{}, &Refused{r.Type, "only a device's own request is signed here"}
		}
		c := Card{Title: w.f("Add this computer to your Hermesh"), Lines: []string{w.f("Device name: %s", m.Label)},
			Why: w.f("This sends a join request to your existing devices. Check the same code on one of them and approve, and this computer becomes a trusted device."), Own: true}
		if m.OwnerId != "" {
			c.Code = identity.VerificationCode(m.Kind, m.SubjectPublicKey, m.OwnerId)
			c.Lines = append(c.Lines, w.f("Owner: %s", m.OwnerId))
		}
		return c, nil
	case identity.MessageType(&identityv1.MachineCert{}):
		m := &identityv1.MachineCert{}
		if err := strict(r, m); err != nil {
			return Card{}, err
		}
		return machineCard(m, h, reissue, r.Confirmed, w), nil
	case identity.MessageType(&identityv1.Grant{}):
		m := &identityv1.Grant{}
		if err := strict(r, m); err != nil {
			return Card{}, err
		}
		if _, ok := identityv1.TaskVisibility_name[int32(m.TaskVisibility)]; !ok {
			return Card{}, &Refused{r.Type, "an unknown visibility"}
		}
		if _, ok := identityv1.RuntimeMode_name[int32(m.MaxRuntimeMode)]; !ok {
			return Card{}, &Refused{r.Type, "an unknown approval mode"}
		}
		return grantCard(m, h, reissue, r.Confirmed, w), nil
	case identity.MessageType(&identityv1.AdminCommand{}):
		m := &identityv1.AdminCommand{}
		if err := strict(r, m); err != nil {
			return Card{}, err
		}
		return admin(m, h, r.Type, w)
	case identity.MessageType(&identityv1.Share{}):
		m := &identityv1.Share{}
		if err := strict(r, m); err != nil {
			return Card{}, err
		}
		if identity.ShareSupported(m) != nil {
			return Card{}, &Refused{r.Type, "a kind of share this signer doesn't know"}
		}
		return shareCard(m, h, w), nil
	case identity.MessageType(&identityv1.EraseOrder{}):
		m := &identityv1.EraseOrder{}
		if err := strict(r, m); err != nil {
			return Card{}, err
		}
		return Card{Title: w.f("Erase everything in your Hermesh"), Lines: []string{w.f("Owner identity ID: %s", m.OwnerId), w.f("Erase ID: %s", m.EraseId)},
			Why:     w.f("Hermesh on all your trusted devices and machines, this computer included, erases its keys, tasks and settings, and your agents are disconnected. This can't be undone."),
			Warning: w.f("Approve only if you started erasing everything yourself.")}, nil
	}
	return Card{}, &Refused{r.Type, "this signer doesn't know this kind of request: the signer is older than Hermesh; update the signer"}
}

// isReissue: a batch that removes a trusted device re-issues, unchanged,
// what that device signed. Told from the signed root cert.
func isReissue(reqs []*localv1.SigningRequest, h Hints) bool {
	if len(reqs) < 2 || h.Devices == nil {
		return false
	}
	for _, r := range reqs {
		c := &identityv1.RootCert{}
		if r.Type != identity.MessageType(c) || strict(r, c) != nil || c.Version < 2 {
			continue
		}
		keys := keyIDs(c)
		for id := range h.Devices {
			if !keys[id] {
				return true
			}
		}
	}
	return false
}

func keyIDs(c *identityv1.RootCert) map[string]bool {
	out := map[string]bool{}
	for _, k := range c.RootKeys {
		out[identity.Fingerprint(k.PublicKey)] = true
	}
	return out
}

func root(c *identityv1.RootCert, h Hints, confirmed bool, w words) Card {
	var names []string
	for _, k := range c.RootKeys {
		names = append(names, cmpOr(k.Label, w.f("unnamed device")))
	}
	list := strings.Join(names, w.f(", "))
	if c.Version == 1 {
		return Card{Title: w.f("Create your owner identity"), Lines: []string{w.f("Owner: %s", c.OwnerId), w.f("Device name: %s", list)},
			Why: w.f("This computer becomes your first trusted device; any device that joins later must be approved by a trusted device."), Own: true}
	}
	lines := []string{w.f("Your trusted devices after this: %s", list), w.f("Version %d", c.Version)}
	// What the cert says of MCP connections (docs/connect-methods.md §2),
	// whatever else it changes.
	switch c.CustodialPolicy {
	case identityv1.CustodialPolicy_CUSTODIAL_POLICY_ALLOWED:
		lines = append(lines, w.f("MCP connections: on"))
	case identityv1.CustodialPolicy_CUSTODIAL_POLICY_DENIED:
		lines = append(lines, w.f("MCP connections: off"))
	}
	if h.Devices == nil {
		return Card{Title: w.f("Update your list of trusted devices"), Lines: lines, Why: w.f("The list above becomes your trusted devices.")}
	}
	for _, k := range c.RootKeys {
		if _, ok := h.Devices[identity.Fingerprint(k.PublicKey)]; ok {
			continue
		}
		cd := Card{Title: w.f("Add “%s” as a trusted device", k.Label), Lines: lines,
			Why:     w.f("Uses your owner key to make it a trusted device too, able to approve agents, machines and new devices like this one."),
			Warning: w.f("Approve only if that device is in your hands.")}
		if !confirmed { // found by its code here: the code binds its key
			cd.Code = identity.VerificationCode(identityv1.PairingKind_PAIRING_KIND_DEVICE, k.PublicKey, c.OwnerId)
		}
		return cd
	}
	keys := keyIDs(c)
	var gone []string
	for id, name := range h.Devices {
		if !keys[id] {
			gone = append(gone, name)
		}
	}
	if len(gone) > 0 {
		slices.Sort(gone)
		return Card{Title: w.f("Remove trusted device “%s”", strings.Join(gone, w.f("”, “"))), Lines: lines,
			Why: w.f("It can no longer approve anything, and its own machine goes with it; this computer re-issues the machine and agent credentials it signed.")}
	}
	// The same devices: the cert is the owner's choice about MCP connections.
	switch c.CustodialPolicy {
	case identityv1.CustodialPolicy_CUSTODIAL_POLICY_ALLOWED:
		return Card{Title: w.f("Turn on MCP connections"), Lines: lines,
			Why:     w.f("Apps such as ChatGPT and Claude can then ask to connect through a server that holds their key. You still approve each one."),
			Warning: w.f("That server can act as those connections within what you approve. If it is compromised, so can an attacker.")}
	case identityv1.CustodialPolicy_CUSTODIAL_POLICY_DENIED:
		return Card{Title: w.f("Turn off MCP connections"), Lines: lines,
			Why: w.f("Nothing reaches your machines by MCP any more: every MCP connection is disconnected. Agents connected by the CLI are not affected.")}
	}
	return Card{Title: w.f("Update your list of trusted devices"), Lines: lines, Why: w.f("The list above becomes your trusted devices.")}
}

func isBiDiControl(r rune) bool {
	return r == '\u061c' || r == '\u200e' || r == '\u200f' || (r >= '\u202a' && r <= '\u202e') || (r >= '\u2066' && r <= '\u2069')
}

func sanitizePreviewText(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	lastSpace := true
	for _, r := range s {
		switch {
		case r == '\n' || r == '\r' || r == '\t' || r == '\v' || r == '\f' || r == '\u2028' || r == '\u2029' || unicode.IsSpace(r):
			if !lastSpace {
				b.WriteByte(' ')
				lastSpace = true
			}
		case unicode.IsControl(r) || isBiDiControl(r):
			continue
		default:
			b.WriteRune(r)
			lastSpace = false
		}
	}
	return strings.TrimSpace(b.String())
}

// shareCard tells a share of one session with another person
// (docs/collaboration.md §4.3). The person's name is the one signed.
func shareCard(s *identityv1.Share, h Hints, w words) Card {
	personID := sanitizePreviewText(s.GetPersonOwnerId())
	lines := []string{w.f("Person: %s", personID), w.f("Session: %s", sanitizePreviewText(s.GetSessionId()))}
	if name, ok := h.MachineNames[s.MachineId]; ok {
		if cleanName := sanitizePreviewText(name); cleanName != "" {
			lines = append(lines, w.f("Machines: %s", cleanName))
		}
	}
	lines = append(lines, w.f("Machine ID: %s", sanitizePreviewText(s.MachineId)))
	why := w.f("They can read this session in full, as it goes: the conversation, command output and code changes. They can't send messages or change anything. You can stop sharing at any time.")
	switch s.Role {
	case identityv1.ShareRole_SHARE_ROLE_COLLABORATOR:
		lines = append(lines, w.f("Role: collaborator — each message waits for you to send it"))
		why = w.f("They can read this session in full, as it goes, and write messages to its agent. Each message waits until you send it; nothing runs before. You can change this or stop sharing at any time.")
	case identityv1.ShareRole_SHARE_ROLE_COLLABORATOR_DIRECT:
		lines = append(lines, w.f("Role: collaborator — messages run at once"))
		why = w.f("They can read this session in full, as it goes, and send messages that your agent runs at once on this machine, with your model account and this machine's access. They can't approve permissions or change settings. You can change this or stop sharing at any time.")
	default:
		lines = append(lines, w.f("Role: observer (read only)"))
	}
	if s.NotBefore != nil {
		lines = append(lines, w.f("Not before: %s", s.NotBefore.AsTime().Local().Format(w.f(time.DateOnly))))
	}
	if s.ExpiresAt != nil {
		lines = append(lines, w.f("Expires: %s", s.ExpiresAt.AsTime().Local().Format(w.f(time.DateOnly))))
	}
	who := cmpOr(sanitizePreviewText(s.GranteeLabel), personID)
	title := w.f("Share a session with “%s”", who)
	if s.Version > 1 {
		title = w.f("Change sharing with “%s”", who)
	}
	return Card{Title: title, Lines: lines, Why: why, Warning: w.f("Approve only if you know this person.")}
}

func machineCard(m *identityv1.MachineCert, h Hints, reissue, confirmed bool, w words) Card {
	id := w.f("Machine ID: %s", m.MachineId)
	if name, ok := h.MachineNames[m.MachineId]; ok {
		why := w.f("This machine stays yours.")
		if reissue {
			why = w.f("This machine stays yours, unchanged, now signed by this computer.")
		}
		return Card{Title: w.f("Re-issue the certificate of machine “%s”", name), Lines: []string{id}, Why: why}
	}
	// This computer's own machine, which its root key admits (as the Swift signer tells it).
	if m.DeviceKeyId != "" {
		return Card{Title: w.f("Share the agents on this computer"), Lines: []string{id, w.f("Fingerprint: %s", identity.ShortFingerprint(m.MachinePublicKey))},
			Why: w.f("Agents you grant access can use the coding agents on this computer, over end-to-end encrypted connections. You can turn this off in Settings at any time."), Own: true}
	}
	c := Card{Title: w.f("Approve a new machine"), Lines: []string{id, w.f("Fingerprint: %s", identity.ShortFingerprint(m.MachinePublicKey))},
		Why:     w.f("This machine becomes yours, and agents you grant access can start tasks and run commands on it."),
		Warning: w.f("Approve only if you know this machine.")}
	if !confirmed {
		c.Code = identity.VerificationCode(identityv1.PairingKind_PAIRING_KIND_MACHINE, m.MachinePublicKey, m.OwnerId)
	}
	return c
}

func grantCard(g *identityv1.Grant, h Hints, reissue, confirmed bool, w words) Card {
	var machines []string
	for _, id := range g.MachineIds {
		machines = append(machines, cmpOr(h.MachineNames[id], id))
	}
	lines := []string{
		w.f("Projects: %s", scope(g.ProjectIds, w)),
		w.f("Machines: %s", scope(machines, w)),
		w.f("Coding agents: %s", scope(agentTitles(g.Agents), w)),
		w.f("Expires: %s", g.ExpiresAt.AsTime().Local().Format(w.f(time.DateOnly))),
	}
	if g.TaskVisibility == identityv1.TaskVisibility_TASK_VISIBILITY_ALL {
		lines = append(lines, w.f("Also sees other agents’ tasks in these projects"))
	}
	if g.MaxConcurrentSessions > 0 {
		lines = append(lines, w.f("Tasks at once: up to %d", g.MaxConcurrentSessions))
	}
	if mode := runtimeModeText(g.MaxRuntimeMode, w); mode != "" {
		lines = append(lines, w.f("Autonomy limit: %s", mode))
	}
	if g.Custodian != "" {
		lines = append(lines, w.f("Connects through %s, which holds its key", g.Custodian))
	}
	lines = append(lines, w.f("Fingerprint: %s", identity.ShortFingerprint(g.ClientPublicKey)))
	if g.HerMachineId != "" {
		return herCard(g, h, lines, w)
	}
	switch {
	case reissue:
		return Card{Title: w.f("Re-issue the grant of “%s”", g.ClientLabel), Lines: lines, Why: w.f("It keeps the same access, now signed by this computer.")}
	case g.Version > 1:
		return Card{Title: w.f("Change the access of “%s”", g.ClientLabel), Lines: lines, Why: w.f("The new access takes effect at once; the old one stops working."),
			Warning: w.f("Full trust: in the chosen projects, it can do anything you can.")}
	}
	c := Card{Title: w.f("Approve “%s” to connect to your computers", g.ClientLabel), Lines: lines,
		Why:     w.f("Uses your owner key to issue it a grant, which you can revoke at any time."),
		Warning: w.f("Full trust: in the chosen projects, it can do anything you can.")}
	if !confirmed {
		c.Code = identity.VerificationCode(identityv1.PairingKind_PAIRING_KIND_CLIENT, g.ClientPublicKey, g.OwnerId)
	}
	return c
}

// herCard is Her's own grant (docs/her-mesh.md §3): she becomes one of the
// owner's agents, on the machine she runs on, whose hermeshd keeps her key.
// No code to compare: the key came from that machine, end to end. What she
// may use and until when are read from the signed bytes, as for any grant.
func herCard(g *identityv1.Grant, h Hints, lines []string, w words) Card {
	if g.ExpiresAt.AsTime().Equal(identity.NoExpiry) {
		for i, l := range lines {
			if l == w.f("Expires: %s", g.ExpiresAt.AsTime().Local().Format(w.f(time.DateOnly))) {
				lines[i] = w.f("Doesn’t expire")
			}
		}
	}
	return Card{Title: w.f("Let Her on %s use your computers", cmpOr(h.MachineNames[g.HerMachineId], g.HerMachineId)), Lines: lines,
		Why:     w.f("Her becomes one of your agents: she can start coding agents in your projects, read their tasks and answer them. It ends when you turn Her off there."),
		Warning: w.f("Full trust: on these machines, a coding agent she starts can do anything you can.")}
}

func admin(c *identityv1.AdminCommand, h Hints, typ string, w words) (Card, error) {
	target := w.f("machine %s", cmpOr(h.MachineNames[c.TargetMachineId], c.TargetMachineId))
	switch x := c.Command.(type) {
	case *identityv1.AdminCommand_AddProject:
		p := x.AddProject
		lines := []string{w.f("Project: %s", p.ProjectId), w.f("Directory: %s", p.Path)}
		if p.Workspace == identityv1.Workspace_WORKSPACE_IN_PLACE {
			lines = append(lines, w.f("In place: agents change the directory's files directly"))
		}
		return Card{Title: w.f("Add project “%s” to %s", p.ProjectId, target), Lines: lines,
			Why: w.f("Agents with access can start tasks there and read and write its files.")}, nil
	case *identityv1.AdminCommand_SetProjectGroup:
		g := x.SetProjectGroup
		var all, off []string
		for _, m := range g.Members {
			all = append(all, m.ProjectId)
			if m.OffByDefault {
				off = append(off, m.ProjectId)
			}
		}
		lines := []string{w.f("Repositories: %s", strings.Join(all, w.f(", ")))}
		if g.RootPath != "" {
			lines = append(lines, w.f("Root folder: %s", g.RootPath))
		}
		if len(off) > 0 {
			lines = append(lines, w.f("Left out of new sessions: %s", strings.Join(off, w.f(", "))))
		}
		return Card{Title: w.f("Set up project group “%s” on %s", g.ProjectId, target), Lines: lines,
			Why: w.f("New sessions in it work in these repositories together; the repositories themselves are not changed.")}, nil
	case *identityv1.AdminCommand_RemoveProject:
		return Card{Title: w.f("Remove project “%s” from %s", x.RemoveProject.ProjectId, target),
			Why: w.f("Agents can no longer start tasks there; its files stay.")}, nil
	case *identityv1.AdminCommand_SetPaused:
		if x.SetPaused.Paused {
			return Card{Title: w.f("Pause %s", target), Why: w.f("It takes no new tasks until resumed.")}, nil
		}
		return Card{Title: w.f("Resume %s", target), Why: w.f("It takes new tasks again.")}, nil
	case *identityv1.AdminCommand_SetName:
		return Card{Title: w.f("Rename %s to “%s”", target, x.SetName.Name)}, nil
	case *identityv1.AdminCommand_SetWorkspacePolicy:
		if x.SetWorkspacePolicy.AutoRelease {
			return Card{Title: w.f("Release idle worktrees on %s automatically", target), Why: w.f("Tasks’ worktrees idle for 7 days with no local changes are deleted there; their branches stay.")}, nil
		}
		return Card{Title: w.f("Stop releasing idle worktrees on %s", target), Why: w.f("Worktrees stay until released by hand.")}, nil
	case *identityv1.AdminCommand_SetScreenPolicy:
		if x.SetScreenPolicy.Enabled {
			return Card{Title: w.f("Turn on Remote Desktop for %s", target), Why: w.f("Your trusted devices can see and operate its screen.")}, nil
		}
		return Card{Title: w.f("Turn off Remote Desktop for %s", target), Why: w.f("No device can see or operate its screen until you turn it on again.")}, nil
	case *identityv1.AdminCommand_OpenScreen:
		return Card{Title: w.f("Control %s with Remote Desktop", target), Why: w.f("Opens a live view of its screen on this computer and lets you operate it.")}, nil
	case *identityv1.AdminCommand_MaintainProvider:
		op := x.MaintainProvider
		var title string
		switch op.Action {
		case "install":
			title = w.f("Install %s on %s", agentTitle(op.Provider), target)
		case "update":
			title = w.f("Update %s on %s", agentTitle(op.Provider), target)
		case "verify":
			title = w.f("Verify %s on %s", agentTitle(op.Provider), target)
		case "enable_auto":
			title = w.f("Enable automatic updates for %s on %s", agentTitle(op.Provider), target)
		case "disable_auto":
			title = w.f("Disable automatic updates for %s on %s", agentTitle(op.Provider), target)
		case "cancel":
			title = w.f("Cancel maintenance of %s on %s", agentTitle(op.Provider), target)
		default:
			return Card{}, &Refused{typ, "unknown provider operation"}
		}
		card := Card{Title: title}
		if op.TargetVersion != "" {
			card.Lines = []string{w.f("Version: %s", op.TargetVersion)}
		}
		return card, nil
	case *identityv1.AdminCommand_SetAgentDefaults:
		d := x.SetAgentDefaults
		lines := []string{w.f("Model: %s", cmpOr(d.Model, w.f("its own"))), w.f("Reasoning effort: %s", cmpOr(d.Effort, w.f("its own")))}
		switch d.Speed {
		case identityv1.AgentSpeed_AGENT_SPEED_UNSPECIFIED:
			if d.Agent == "codex" {
				lines = append(lines, w.f("Speed: %s", w.f("its own")))
			}
		case identityv1.AgentSpeed_AGENT_SPEED_STANDARD:
			lines = append(lines, w.f("Speed: %s", w.f("Standard")))
		case identityv1.AgentSpeed_AGENT_SPEED_FAST:
			lines = append(lines, w.f("Speed: %s", w.f("Fast")))
		default:
			return Card{}, &Refused{typ, "unknown provider operation"}
		}
		return Card{Title: w.f("Set the model %s runs with on %s", agentTitle(d.Agent), target), Lines: lines}, nil
	case *identityv1.AdminCommand_SetAgentEnabled:
		a := x.SetAgentEnabled
		if a.Enabled {
			return Card{Title: w.f("Enable %s on %s", agentTitle(a.Agent), target), Why: w.f("It becomes available again in model pickers, mesh, MCP and CLI.")}, nil
		}
		return Card{Title: w.f("Disable %s on %s", agentTitle(a.Agent), target), Why: w.f("It is hidden from model pickers, mesh, MCP and CLI, and refused for new tasks.")}, nil
	case *identityv1.AdminCommand_SetNetworkProxy:
		p := x.SetNetworkProxy
		scope := target
		if p.GetAgent() != "" {
			scope = w.f("%s on %s", agentTitle(p.GetAgent()), target)
		}
		var mode string
		switch p.GetConfig().GetMode() {
		case identityv1.ProxyMode_PROXY_MODE_UNSPECIFIED, identityv1.ProxyMode_PROXY_MODE_SYSTEM:
			mode = w.f("System proxy")
		case identityv1.ProxyMode_PROXY_MODE_CUSTOM:
			mode = w.f("Custom proxy")
		case identityv1.ProxyMode_PROXY_MODE_DIRECT:
			mode = w.f("Direct connection")
		default:
			return Card{}, &Refused{typ, "unknown provider operation"}
		}
		var lines []string
		if p.GetConfig().GetUrl() != "" {
			lines = append(lines, w.f("Proxy: %s", p.GetConfig().GetUrl()))
		}
		return Card{Title: w.f("Update network proxy for %s (%s)", scope, mode), Lines: lines}, nil
	case *identityv1.AdminCommand_CreateFolder:
		f := x.CreateFolder
		lines := []string{w.f("In: %s", cmpOr(f.Parent, "~"))}
		if f.GitInit {
			lines = append(lines, w.f("A git repository with one empty commit"))
		}
		return Card{Title: w.f("Create folder “%s” on %s", f.Name, target), Lines: lines}, nil
	case *identityv1.AdminCommand_SetMaxRuntimeMode:
		m := x.SetMaxRuntimeMode.Mode
		if m == identityv1.RuntimeMode_RUNTIME_MODE_UNSPECIFIED {
			return Card{Title: w.f("Lift the permission limit of %s", target), Why: w.f("Its threads may run as their grants and the owner allow.")}, nil
		}
		text := runtimeModeText(m, w)
		if text == "" {
			return Card{}, &Refused{typ, "an unknown permission mode"}
		}
		return Card{Title: w.f("Limit what threads may do on %s", target), Lines: []string{w.f("At most: %s", text)},
			Why: w.f("Whoever starts them, its threads ask before anything beyond this.")}, nil
	case *identityv1.AdminCommand_SetHer:
		if x.SetHer.Enabled && x.SetHer.Erase {
			return Card{}, &Refused{typ, "Her turned on with her data erased"}
		}
		if x.SetHer.Erase {
			return Card{Title: w.f("Turn Her off for %s and erase her data", target),
				Why: w.f("Her stops there, and her assistants, conversations, memory, routines, files, connectors and model logins on the machine are deleted. This can't be undone.")}, nil
		}
		if x.SetHer.Enabled {
			return Card{Title: w.f("Turn Her on for %s", target),
				Why: w.f("Her runs there as the machine's user and keeps her conversations, settings and logins on it. Her assistants can read and write files, run commands and reach the internet there; new ones ask before risky steps.")}, nil
		}
		return Card{Title: w.f("Turn Her off for %s", target), Why: w.f("Her stops there; her conversations, settings and logins stay on the machine.")}, nil
	case *identityv1.AdminCommand_SetHerAssistantMode:
		m := x.SetHerAssistantMode
		mode, ok := map[string]string{
			"manual":             w.f("asks before each file change and command"),
			"accept-edits":       w.f("changes files without asking, asks before other commands"),
			"auto":               w.f("changes files and runs routine checks without asking"),
			"bypass-permissions": w.f("full access, asks before nothing"),
		}[m.PermissionMode]
		if !ok {
			return Card{}, &Refused{typ, "an unknown approval mode"}
		}
		lines := []string{w.f("Assistant ID: %s", m.BotId), w.f("Approval mode: %s", mode)}
		if m.PermissionMode != "bypass-permissions" {
			return Card{Title: w.f("Set how an assistant of Her acts on %s", target), Lines: lines}, nil
		}
		return Card{Title: w.f("Give an assistant of Her full access on %s", target), Lines: lines,
			Why:     w.f("It runs any command and changes any file there without asking, protected paths included; only deny rules and deleting a critical path still stop it."),
			Warning: w.f("What it reads, such as web pages and messages, can steer it. Approve only if you accept that.")}, nil
	case *identityv1.AdminCommand_SetHerCommandConnector:
		c := x.SetHerCommandConnector
		if c.Remove {
			return Card{Title: w.f("Remove Her's connector “%s” from %s", c.Name, target), Why: w.f("Her no longer starts it there.")}, nil
		}
		lines := []string{w.f("Command: %s", commandLine(c.Command, c.Args))}
		for _, k := range slices.Sorted(maps.Keys(c.Env)) {
			lines = append(lines, w.f("Environment: %s=%s", quoted(k), quoted(c.Env[k])))
		}
		return Card{Title: w.f("Let Her start connector “%s” on %s", c.Name, target), Lines: lines,
			Why:     w.f("Her runs this command there as the machine's user whenever her assistants use the connector: it can do anything that user can, read and change files, run programs and reach the network."),
			Warning: w.f("Approve only if you know this command and trust where it comes from.")}, nil
	case *identityv1.AdminCommand_UpdateMachine:
		return Card{Title: w.f("Update Hermesh on %s", target), Why: w.f("Downloads and installs the latest signed Hermesh release on this environment.")}, nil
	}
	return Card{}, &Refused{typ, "an unknown command"}
}

// commandLine is a command and its arguments as a shell shows them.
func commandLine(command string, args []string) string {
	parts := []string{quoted(command)}
	for _, a := range args {
		parts = append(parts, quoted(a))
	}
	return strings.Join(parts, " ")
}

// quoted is s, quoted when it is empty or holds spaces, quotes or
// characters that don't show, so that what is shown is all there is.
func quoted(s string) string {
	if s == "" || strings.ContainsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || !unicode.IsPrint(r) || strings.ContainsRune(`"'\`, r) }) {
		return strconv.Quote(s)
	}
	return s
}

func scope(ids []string, w words) string {
	if len(ids) == 0 || slices.Contains(ids, "*") {
		return w.f("all")
	}
	return strings.Join(ids, w.f(", "))
}

// agentTitle names a coding agent as people know it, by the id a grant
// names, as HermeshKit's codingAgentTitle does.
func agentTitle(id string) string {
	switch id {
	case "claude":
		return "Claude Code"
	case "codex":
		return "Codex"
	case "gemini":
		return "Gemini CLI"
	case "antigravity":
		return "Antigravity"
	case "cursor":
		return "Cursor"
	case "copilot":
		return "Copilot CLI"
	case "opencode":
		return "OpenCode"
	case "qwen":
		return "Qwen Code"
	case "qwenpaw":
		return "QwenPaw"
	case "goose":
		return "Goose"
	case "omp":
		return "OMP"
	case "auggie":
		return "Augment"
	case "kimi":
		return "Kimi"
	case "kiro":
		return "Kiro"
	case "qoder":
		return "Qoder"
	case "qoder-cn":
		return "Qoder CN"
	case "deepseek":
		return "DeepSeek Harness"
	case "codebuddy":
		return "CodeBuddy Code"
	case "minimax":
		return "MiniMax Code"
	case "grok":
		return "Grok"
	}
	return id
}

func agentTitles(ids []string) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = agentTitle(id)
	}
	return out
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func runtimeModeText(m identityv1.RuntimeMode, w words) string {
	switch m {
	case identityv1.RuntimeMode_RUNTIME_MODE_SUPERVISED:
		return w.f("asks before each file change and command")
	case identityv1.RuntimeMode_RUNTIME_MODE_AUTO_EDITS:
		return w.f("changes files without asking, asks before other commands")
	case identityv1.RuntimeMode_RUNTIME_MODE_AUTO:
		return w.f("changes files and runs routine checks without asking")
	case identityv1.RuntimeMode_RUNTIME_MODE_FULL_ACCESS:
		return w.f("full access, asks before nothing")
	}
	return ""
}
