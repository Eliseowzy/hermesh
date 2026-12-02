package herlink

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	inboxv1 "github.com/hermeshai/hermesh/gen/go/hermesh/inbox/v1"
	"github.com/hermeshai/hermesh/internal/cli"
	"github.com/hermeshai/hermesh/internal/herhost"
	"github.com/hermeshai/hermesh/internal/machine"
	"github.com/hermeshai/hermesh/internal/runtime"
	"github.com/hermeshai/hermesh/pkg/identity"
)

// maxSessions is how many of her sessions the link remembers.
const maxSessions = 500

// TakesMessages is how Her's inbox says it takes messages: the news of her
// own sessions, and nothing from agents (docs/her-mesh.md §6.6). Senders
// read it from her registration and don't write to her.
const TakesMessages = "her"

// session is what the link keeps of a session Her started, to tell the
// owner what a later write to it is about.
type session struct {
	// Project is the address she started it with, which the owner's
	// "don't ask again" names.
	Project string    `json:"project"`
	Title   string    `json:"title"`
	Agent   string    `json:"agent"`
	At      time.Time `json:"at"`
	// Conversation is the conversation of hers that last gave it work,
	// which its news goes back to; empty: her main one.
	Conversation string `json:"conversation,omitempty"`
}

// maxEnvProjects bounds how many projects per machine are listed inline in
// Her's system-prompt mesh environment before folding the rest with a pointer to project_list.
const maxEnvProjects = 15

// topology is Her's last known static view of the owner's machines, their
// ready coding agents, and their projects (without transient online/session counts).
type topology struct {
	Machines []topoMachine `json:"machines,omitempty"`
}

type topoMachine struct {
	ID       string        `json:"id,omitempty"`
	Name     string        `json:"name"`
	Platform string        `json:"platform,omitempty"`
	Local    bool          `json:"local,omitempty"`
	Agents   []string      `json:"agents,omitempty"`
	Projects []topoProject `json:"projects,omitempty"`
}

type topoProject struct {
	Address   string `json:"address"`
	Workspace string `json:"workspace,omitempty"`
	Repo      bool   `json:"repo,omitempty"`
}

// state is what the link keeps on disk.
type state struct {
	// Registered is how the post office was last told her inbox takes
	// messages.
	Registered string `json:"registered,omitempty"`
	// Locale is the last normalized BCP 47 UI locale sent by the owner's app.
	Locale string `json:"locale,omitempty"`
	// Names are the names her assistants run commands as, by name: their ids.
	Names    map[string]string  `json:"names,omitempty"`
	Sessions map[string]session `json:"sessions,omitempty"`
	// Projects maps a project address (or unique project id) last seen in
	// project_list to its default (first available) coding agent.
	Projects map[string]string `json:"projects,omitempty"`
	// Topology caches the owner's machines, ready coding agents and projects
	// for Her's <environment_update>.
	Topology topology `json:"topology,omitempty"`
}

// Link is a machine's HerLink.
type Link struct {
	cfg  machine.HerLinkConfig
	cmds map[string]cli.Tool

	mu   sync.Mutex
	st   state
	peer *cli.Peer
}

// New is machine.Config.NewHerLink.
func New(cfg machine.HerLinkConfig) machine.HerLink {
	l := &Link{cfg: cfg, cmds: commands(), st: state{Names: map[string]string{}, Sessions: map[string]session{}, Projects: map[string]string{}}}
	if b, err := os.ReadFile(l.path()); err == nil {
		json.Unmarshal(b, &l.st)
		if l.st.Names == nil {
			l.st.Names = map[string]string{}
		}
		if l.st.Sessions == nil {
			l.st.Sessions = map[string]session{}
		}
		if l.st.Projects == nil {
			l.st.Projects = map[string]string{}
		}
	}
	return l
}

func (l *Link) path() string { return filepath.Join(l.cfg.DataDir, "her-link.json") }

// saveLocked writes the state; a failure only costs what it remembers.
func (l *Link) saveLocked() {
	b, _ := json.Marshal(l.st)
	tmp := l.path() + ".tmp"
	if os.WriteFile(tmp, b, 0o600) == nil {
		os.Rename(tmp, l.path())
	}
}

func (l *Link) Group() *herhost.MeshGroup {
	g := group()
	g.Environment = l.environment()
	return g
}

func osLabel(platform string) string {
	osName, _, _ := strings.Cut(platform, "/")
	switch osName {
	case "darwin":
		return "macos"
	case "":
		return ""
	default:
		return osName
	}
}

func sameMachine(m topoMachine, id, name string) bool {
	if id != "" && m.ID != "" {
		return m.ID == id
	}
	return name != "" && strings.EqualFold(m.Name, name)
}

func pinLocalFirst(machines []topoMachine) []topoMachine {
	idx := slices.IndexFunc(machines, func(m topoMachine) bool { return m.Local })
	if idx <= 0 {
		return machines
	}
	out := make([]topoMachine, 0, len(machines))
	out = append(out, machines[idx])
	out = append(out, machines[:idx]...)
	out = append(out, machines[idx+1:]...)
	return out
}

func (l *Link) mergedTopology() topology {
	var local *machine.HerLocalTopology
	if l.cfg.LocalTopology != nil {
		local = l.cfg.LocalTopology()
	}
	l.mu.Lock()
	cached := l.st.Topology.Machines
	var machines []topoMachine
	for _, m := range cached {
		cp := m
		cp.Agents = slices.Clone(m.Agents)
		cp.Projects = slices.Clone(m.Projects)
		machines = append(machines, cp)
	}
	l.mu.Unlock()

	if local != nil && local.Name != "" {
		var lp []topoProject
		for _, p := range local.Projects {
			lp = append(lp, topoProject{Address: p.Address, Workspace: p.Workspace, Repo: p.Repo})
		}
		lm := topoMachine{
			ID:       local.ID,
			Name:     local.Name,
			Platform: local.Platform,
			Local:    true,
			Agents:   slices.Clone(local.Agents),
			Projects: lp,
		}
		out := make([]topoMachine, 0, len(machines)+1)
		out = append(out, lm)
		for _, m := range machines {
			if !m.Local && !sameMachine(m, local.ID, local.Name) {
				out = append(out, m)
			}
		}
		return topology{Machines: out}
	}
	return topology{Machines: pinLocalFirst(machines)}
}

func formatEnvironment(top topology) string {
	if len(top.Machines) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("mesh (the user's computers, ready coding agents and registered projects):\n")
	for _, m := range top.Machines {
		if m.Name == "" {
			continue
		}
		var meta []string
		if os := osLabel(m.Platform); os != "" {
			meta = append(meta, os)
		}
		if m.Local {
			meta = append(meta, "this computer")
		}
		b.WriteString("- ")
		b.WriteString(m.Name)
		if len(meta) > 0 {
			b.WriteString(" (")
			b.WriteString(strings.Join(meta, ", "))
			b.WriteString(")")
		}
		b.WriteString(": agents [")
		if len(m.Agents) > 0 {
			b.WriteString(strings.Join(m.Agents, ", "))
		} else {
			b.WriteString("none")
		}
		b.WriteString("]; projects [")
		if len(m.Projects) == 0 {
			b.WriteString("none")
		} else {
			limit := min(len(m.Projects), maxEnvProjects)
			var ps []string
			for _, p := range m.Projects[:limit] {
				switch {
				case p.Workspace == "in_place" && p.Repo:
					ps = append(ps, p.Address+" (in_place, git)")
				case p.Workspace != "":
					ps = append(ps, p.Address+" ("+p.Workspace+")")
				default:
					ps = append(ps, p.Address)
				}
			}
			if len(m.Projects) > limit {
				ps = append(ps, fmt.Sprintf("+%d more via project_list", len(m.Projects)-limit))
			}
			b.WriteString(strings.Join(ps, ", "))
		}
		b.WriteString("]\n")
	}
	b.WriteString("Prefer these coding agents (`mesh` tools: `session_start`, `project_list`, `session_list`, `session_search`, `work_summary`) over `spawn_agent` or `bash` for any coding, debugging, repo/test, computer, session-history or work-summary task. (Async in routines too: `<session_news>` wakes you.)")
	return b.String()
}

func (l *Link) environment() string {
	return formatEnvironment(l.mergedTopology())
}

func (l *Link) notifyChanged() {
	if l.cfg.Changed != nil {
		l.cfg.Changed()
	}
}

// SetLocale updates the client UI locale used for sessions Her starts.
func (l *Link) SetLocale(locale string) {
	loc := runtime.NormalizeLocale(locale)
	if loc == "" {
		return
	}
	l.mu.Lock()
	if l.st.Locale != loc {
		l.st.Locale = loc
		l.saveLocked()
	}
	l.mu.Unlock()
}

// options are what a command runs with: her credentials and her kept
// connection.
func (l *Link) options() (cli.ExecOptions, bool) {
	c := l.cfg.Credentials()
	if c == nil {
		return cli.ExecOptions{}, false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.peer == nil {
		l.peer = &cli.Peer{}
	}
	var localMachine *cli.LocalMachine
	if c.LocalMachineID != nil {
		localMachine = &cli.LocalMachine{ID: c.LocalMachineID, Name: c.LocalMachineName, Dial: c.LocalMachineDial}
	}
	return cli.ExecOptions{
		Identity: cli.Identity{RelayURL: c.RelayURL, OwnerID: c.OwnerID, Key: c.Key, RootChain: c.RootChain, Grant: c.Grant, InboxKey: c.InboxKey,
			TakesMessages: TakesMessages, InboxRegistered: l.st.Registered},
		HTTPClient: l.cfg.HTTPClient, LocalMachine: localMachine, Peer: l.peer,
		Adopted: func(chain *identityv1.RootChain, grant *identityv1.Signed) { l.cfg.Adopted(chain, grant) },
		InboxRegistered: func(takes string) {
			l.mu.Lock()
			l.st.Registered = takes
			l.saveLocked()
			l.mu.Unlock()
		},
	}, true
}

// Close drops her connections; the next command connects again.
func (l *Link) Close() {
	l.mu.Lock()
	p := l.peer
	l.peer = nil
	l.st.Registered = "" // a grant she gets later registers her inbox again
	l.saveLocked()
	l.mu.Unlock()
	if p != nil {
		p.Close()
	}
}

// asName is the name an assistant runs commands as, so that the news of
// its sessions comes back addressed to it: its id as a name.
func (l *Link) asName(bot string) string {
	if bot == "" {
		return ""
	}
	name, err := identity.NormalizeName(bot)
	if err != nil {
		sum := sha256.Sum256([]byte(bot))
		name = "a" + hex.EncodeToString(sum[:10])
	}
	l.mu.Lock()
	if l.st.Names[name] != bot {
		l.st.Names[name] = bot
		l.saveLocked()
	}
	l.mu.Unlock()
	return name
}

func failure(kind, message string) string {
	b, _ := json.Marshal(map[string]any{"ok": false, "error": map[string]any{"kind": kind, "message": message}})
	return string(b)
}

// arguments are the command-line arguments of one call of a tool of hers.
func (l *Link) arguments(t tool, bot, conversation, callID string, raw json.RawMessage) ([]string, error) {
	values := map[string]any{}
	if len(raw) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &values); err != nil {
			return nil, fmt.Errorf("the arguments are not a JSON object")
		}
	}
	for _, h := range hidden {
		delete(values, h)
	}
	var fileFlags []string
	if t.name == "session_start" || t.name == "session_send" {
		if rawFiles, ok := values["files"]; ok && rawFiles != nil {
			resolved, err := l.resolveFiles(bot, rawFiles)
			if err != nil {
				return nil, err
			}
			for _, f := range resolved {
				fileFlags = append(fileFlags, "--file="+f)
			}
		}
		delete(values, "files")
	}
	if t.name == "session_list" {
		switch v := values["limit"].(type) {
		case nil:
			values["limit"] = float64(50)
		case float64:
			if v <= 0 {
				values["limit"] = float64(50)
			} else if v > 200 {
				values["limit"] = float64(200)
			}
		}
	}
	if t.name == "session_send" {
		to, _ := values["session_id"].(string)
		if !isSession(to) {
			return nil, fmt.Errorf("session_id: a session's id (s_…)")
		}
		values = map[string]any{"to": to, "message": values["message"]}
	}
	if t.name == "session_start" {
		if p, _ := values["prompt"].(string); strings.TrimSpace(p) == "" {
			return nil, fmt.Errorf("prompt is required")
		}
		if callID != "" {
			values["idempotency_key"] = callID
		}
		l.mu.Lock()
		loc := l.st.Locale
		l.mu.Unlock()
		if loc != "" {
			values["locale"] = loc
		}
		// Sent from a conversation with Her that is a session: the work names it (docs/her-conversations.md).
		if l.cfg.HerTask != nil {
			if task := l.cfg.HerTask(conversation); task != "" {
				values["her_conversation"] = task
			}
		}
	}
	if as := l.asName(bot); as != "" {
		values["as"] = as
	}
	args, err := l.cmds[t.cmd].Args(values)
	if err != nil || len(fileFlags) == 0 {
		return args, err
	}
	at := slices.Index(args, "--")
	if at < 0 {
		at = len(args)
	}
	return slices.Insert(args, at, fileFlags...), nil
}

func (l *Link) resolveFiles(bot string, rawFiles any) ([]string, error) {
	list, ok := rawFiles.([]any)
	if !ok {
		return nil, fmt.Errorf("files: a list of file paths")
	}
	var out []string
	for _, item := range list {
		s, ok := item.(string)
		if !ok {
			return nil, fmt.Errorf("files: a list of file paths")
		}
		p := strings.TrimPrefix(strings.TrimSpace(s), "file://")
		if p == "" {
			return nil, fmt.Errorf("files: empty file path")
		}
		if l.cfg.ResolveFile != nil {
			resolved, err := l.cfg.ResolveFile(bot, p)
			if err != nil {
				return nil, fmt.Errorf("files: %w", err)
			}
			p = resolved
		}
		out = append(out, p)
	}
	return out, nil
}

// isSession reports whether to names a session: s_… or m_…/s_….
func isSession(to string) bool {
	_, s, ok := strings.Cut(to, "/")
	if !ok {
		s = to
	}
	return strings.HasPrefix(s, "s_")
}

// Call runs one of her tools and returns the command's JSON document, and
// what the apps read of it (docs/her-team.md §6.2).
func (l *Link) Call(ctx context.Context, bot, conversation, callID, name string, raw json.RawMessage) (string, any, bool) {
	t, ok := find(name)
	if !ok {
		return failure("usage", "no tool "+name), nil, true
	}
	args, err := l.arguments(t, bot, conversation, callID, raw)
	if err != nil {
		return failure("usage", err.Error()), nil, true
	}
	opts, ok := l.options()
	if !ok {
		return failure("revoked", "Her has no access to the user's computers now"), nil, true
	}
	doc, code := cli.Exec(ctx, opts, args)
	if code == 0 {
		switch t.name {
		case "project_list":
			machineFilter, _ := rawFilters(raw)
			l.rememberProjectsFiltered(doc, machineFilter != "")
			if l.rememberProjectTopology(doc, machineFilter != "") {
				l.notifyChanged()
			}
		case "coding_agent_list":
			machineFilter, agentFilter := rawFilters(raw)
			if l.rememberAgentTopology(doc, machineFilter, agentFilter) {
				l.notifyChanged()
			}
		case "session_start":
			l.remember(raw, doc, conversation)
		case "session_send", "session_answer":
			l.gaveWork(raw, conversation)
		case "session_list":
			doc = truncateSessionListResults(doc, sessionListResultPreviewRunes)
		}
	}
	if code != 0 && errorKind(doc) == "revoked" {
		l.cfg.Revoked()
	}
	if code != 0 {
		return string(doc), nil, true
	}
	return string(doc), details(t.name, doc), false
}

const sessionListResultPreviewRunes = 300

func truncateSessionListResults(doc []byte, maxRunes int) []byte {
	var raw map[string]any
	if json.Unmarshal(doc, &raw) != nil {
		return doc
	}
	sessions, ok := raw["sessions"].([]any)
	if !ok || len(sessions) == 0 {
		return doc
	}
	changed := false
	for _, item := range sessions {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		res, ok := m["result"].(string)
		if !ok || res == "" {
			continue
		}
		runes := []rune(res)
		if len(runes) > maxRunes {
			m["result"] = strings.TrimSpace(string(runes[:maxRunes])) + "… (truncated; call session_get for full result)"
			changed = true
		}
	}
	if !changed {
		return doc
	}
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if enc.Encode(raw) != nil {
		return doc
	}
	return []byte(b.String())
}

// details are what the apps read of a call's document: the session a
// session_start started, for Her's card of it; the counts of work_summary,
// for the card of the team's work.
func details(tool string, doc []byte) any {
	switch tool {
	case "work_summary":
		var d struct {
			Work json.RawMessage `json:"work"`
		}
		if json.Unmarshal(doc, &d) != nil || len(d.Work) == 0 || string(d.Work) == "null" {
			return nil
		}
		return map[string]any{"work": d.Work}
	case "session_start":
		var d struct {
			Session struct {
				SessionID string `json:"session_id"`
				Title     string `json:"title"`
				Agent     string `json:"agent"`
				Machine   string `json:"machine"`
				MachineID string `json:"machine_id"`
				Project   string `json:"project"`
			} `json:"session"`
		}
		if json.Unmarshal(doc, &d) != nil || d.Session.SessionID == "" {
			return nil
		}
		return map[string]any{"session": d.Session}
	}
	return nil
}

func errorKind(doc []byte) string {
	var d struct {
		Error struct {
			Kind string `json:"kind"`
		} `json:"error"`
	}
	json.Unmarshal(doc, &d)
	return d.Error.Kind
}

func rawFilters(raw json.RawMessage) (machine, agent string) {
	var f struct {
		Machine string `json:"machine"`
		Agent   string `json:"agent"`
	}
	json.Unmarshal(raw, &f)
	return strings.TrimSpace(f.Machine), strings.TrimSpace(f.Agent)
}

// rememberProjects caches each listed project's first available coding agent
// so Describe can name the real default agent when session_start omits agent.
func (l *Link) rememberProjects(doc []byte) {
	l.rememberProjectsFiltered(doc, false)
}

func (l *Link) rememberProjectsFiltered(doc []byte, partial bool) {
	var d struct {
		Projects []struct {
			Project   string `json:"project"`
			ProjectID string `json:"project_id"`
			Agents    []struct {
				Name string `json:"name"`
			} `json:"agents"`
		} `json:"projects"`
	}
	if json.Unmarshal(doc, &d) != nil || len(d.Projects) == 0 {
		return
	}
	counts := map[string]int{}
	for _, p := range d.Projects {
		if p.ProjectID != "" {
			counts[p.ProjectID]++
		}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.st.Projects == nil {
		l.st.Projects = map[string]string{}
	}
	changed := false
	for _, p := range d.Projects {
		ag := ""
		if len(p.Agents) > 0 {
			ag = p.Agents[0].Name
		}
		if p.Project != "" && l.st.Projects[p.Project] != ag {
			l.st.Projects[p.Project] = ag
			changed = true
		}
		if !partial && p.ProjectID != "" {
			if counts[p.ProjectID] == 1 {
				if l.st.Projects[p.ProjectID] != ag {
					l.st.Projects[p.ProjectID] = ag
					changed = true
				}
			} else if _, had := l.st.Projects[p.ProjectID]; had {
				delete(l.st.Projects, p.ProjectID)
				changed = true
			}
		}
	}
	if changed {
		l.saveLocked()
	}
}

func (l *Link) projectAgent(project string) string {
	l.mu.Lock()
	ag := l.st.Projects[project]
	if ag == "" {
		for _, m := range l.st.Topology.Machines {
			for _, p := range m.Projects {
				pid := p.Address
				if _, after, ok := strings.Cut(p.Address, "/"); ok {
					pid = after
				}
				if (strings.EqualFold(project, p.Address) || project == pid) && len(m.Agents) > 0 {
					ag = m.Agents[0]
					break
				}
			}
			if ag != "" {
				break
			}
		}
	}
	l.mu.Unlock()
	if ag == "" && l.cfg.LocalTopology != nil {
		if lt := l.cfg.LocalTopology(); lt != nil && len(lt.Agents) > 0 {
			for _, p := range lt.Projects {
				pid := p.Address
				if _, after, ok := strings.Cut(p.Address, "/"); ok {
					pid = after
				}
				if strings.EqualFold(project, p.Address) || project == pid {
					return lt.Agents[0]
				}
			}
		}
	}
	return ag
}

func sortNewMachines(ms []topoMachine) {
	slices.SortStableFunc(ms, func(a, b topoMachine) int {
		return strings.Compare(cmp.Or(a.ID, a.Name), cmp.Or(b.ID, b.Name))
	})
}

func (l *Link) rememberProjectTopology(doc []byte, partial bool) bool {
	var d struct {
		Projects []struct {
			Project   string `json:"project"`
			Machine   string `json:"machine"`
			MachineID string `json:"machine_id"`
			Workspace string `json:"workspace"`
			Repo      bool   `json:"repo"`
			Platform  string `json:"platform"`
			Agents    []struct {
				Name string `json:"name"`
			} `json:"agents"`
		} `json:"projects"`
		Offline []struct {
			Machine   string `json:"machine"`
			MachineID string `json:"machine_id"`
		} `json:"offline"`
	}
	if json.Unmarshal(doc, &d) != nil {
		return false
	}
	var localID string
	if l.cfg.LocalTopology != nil {
		if lt := l.cfg.LocalTopology(); lt != nil {
			localID = lt.ID
		}
	}
	var online []topoMachine
	for _, p := range d.Projects {
		if p.MachineID == "" && p.Machine == "" {
			continue
		}
		idx := slices.IndexFunc(online, func(m topoMachine) bool { return sameMachine(m, p.MachineID, p.Machine) })
		if idx < 0 {
			online = append(online, topoMachine{
				ID:       p.MachineID,
				Name:     p.Machine,
				Platform: p.Platform,
				Local:    localID != "" && p.MachineID == localID,
			})
			idx = len(online) - 1
		}
		for _, ag := range p.Agents {
			if ag.Name != "" && !slices.Contains(online[idx].Agents, ag.Name) {
				online[idx].Agents = append(online[idx].Agents, ag.Name)
			}
		}
		online[idx].Projects = append(online[idx].Projects, topoProject{Address: p.Project, Workspace: p.Workspace, Repo: p.Repo})
	}

	l.mu.Lock()
	before, _ := json.Marshal(l.st.Topology)
	usedOnline := make([]bool, len(online))
	usedOffline := make([]bool, len(d.Offline))
	var next []topoMachine
	for _, old := range l.st.Topology.Machines {
		if i := slices.IndexFunc(online, func(m topoMachine) bool { return sameMachine(old, m.ID, m.Name) }); i >= 0 {
			usedOnline[i] = true
			up := online[i]
			if up.ID == "" {
				up.ID = old.ID
			}
			if up.Platform == "" {
				up.Platform = old.Platform
			}
			if len(up.Agents) == 0 {
				up.Agents = old.Agents
			}
			if old.Local {
				up.Local = true
			}
			next = append(next, up)
			continue
		}
		if j := slices.IndexFunc(d.Offline, func(off struct {
			Machine   string `json:"machine"`
			MachineID string `json:"machine_id"`
		}) bool {
			return sameMachine(old, off.MachineID, off.Machine)
		}); j >= 0 {
			usedOffline[j] = true
			cp := old
			if cp.ID == "" {
				cp.ID = d.Offline[j].MachineID
			}
			if d.Offline[j].Machine != "" {
				cp.Name = d.Offline[j].Machine
			}
			next = append(next, cp)
			continue
		}
		if partial || old.Local || (len(old.Projects) == 0 && len(old.Agents) > 0 && (len(d.Projects) > 0 || len(d.Offline) > 0)) {
			next = append(next, old)
		}
	}

	var added []topoMachine
	for i, m := range online {
		if !usedOnline[i] {
			added = append(added, m)
		}
	}
	for j, off := range d.Offline {
		if usedOffline[j] || (off.MachineID == "" && off.Machine == "") {
			continue
		}
		if slices.ContainsFunc(added, func(m topoMachine) bool { return sameMachine(m, off.MachineID, off.Machine) }) {
			continue
		}
		added = append(added, topoMachine{
			ID:    off.MachineID,
			Name:  off.Machine,
			Local: localID != "" && off.MachineID == localID,
		})
	}
	sortNewMachines(added)
	next = append(next, added...)
	l.st.Topology.Machines = pinLocalFirst(next)
	after, _ := json.Marshal(l.st.Topology)
	changed := string(before) != string(after)
	if changed {
		l.saveLocked()
	}
	l.mu.Unlock()
	return changed
}

func (l *Link) rememberAgentTopology(doc []byte, machineFilter, agentFilter string) bool {
	if agentFilter != "" {
		return false
	}
	var d struct {
		Agents []struct {
			Agent     string `json:"agent"`
			Machine   string `json:"machine"`
			MachineID string `json:"machine_id"`
		} `json:"agents"`
		Offline []struct {
			Machine   string `json:"machine"`
			MachineID string `json:"machine_id"`
		} `json:"offline"`
	}
	if json.Unmarshal(doc, &d) != nil {
		return false
	}
	var localID string
	if l.cfg.LocalTopology != nil {
		if lt := l.cfg.LocalTopology(); lt != nil {
			localID = lt.ID
		}
	}
	var seen []topoMachine
	for _, a := range d.Agents {
		if (a.MachineID == "" && a.Machine == "") || a.Agent == "" {
			continue
		}
		idx := slices.IndexFunc(seen, func(m topoMachine) bool { return sameMachine(m, a.MachineID, a.Machine) })
		if idx < 0 {
			seen = append(seen, topoMachine{
				ID:    a.MachineID,
				Name:  a.Machine,
				Local: localID != "" && a.MachineID == localID,
			})
			idx = len(seen) - 1
		}
		if !slices.Contains(seen[idx].Agents, a.Agent) {
			seen[idx].Agents = append(seen[idx].Agents, a.Agent)
		}
	}
	if len(seen) == 0 && len(d.Offline) == 0 {
		return false
	}
	partial := machineFilter != ""
	l.mu.Lock()
	before, _ := json.Marshal(l.st.Topology)
	usedSeen := make([]bool, len(seen))
	var next []topoMachine
	for _, old := range l.st.Topology.Machines {
		if i := slices.IndexFunc(seen, func(m topoMachine) bool { return sameMachine(old, m.ID, m.Name) }); i >= 0 {
			usedSeen[i] = true
			cp := old
			cp.Agents = seen[i].Agents
			if cp.ID == "" {
				cp.ID = seen[i].ID
			}
			if seen[i].Name != "" {
				cp.Name = seen[i].Name
			}
			if seen[i].Local {
				cp.Local = true
			}
			next = append(next, cp)
			continue
		}
		offline := slices.ContainsFunc(d.Offline, func(off struct {
			Machine   string `json:"machine"`
			MachineID string `json:"machine_id"`
		}) bool {
			return sameMachine(old, off.MachineID, off.Machine)
		})
		if partial || offline {
			next = append(next, old)
			continue
		}
		if old.Local || len(old.Projects) > 0 {
			cp := old
			cp.Agents = nil
			next = append(next, cp)
		}
	}
	var added []topoMachine
	for i, m := range seen {
		if !usedSeen[i] {
			added = append(added, m)
		}
	}
	sortNewMachines(added)
	next = append(next, added...)
	l.st.Topology.Machines = pinLocalFirst(next)
	after, _ := json.Marshal(l.st.Topology)
	changed := string(before) != string(after)
	if changed {
		l.saveLocked()
	}
	l.mu.Unlock()
	return changed
}

func (l *Link) refreshRemoteTopology(ctx context.Context) {
	opts, ok := l.options()
	if !ok || opts.Identity.RelayURL == "" {
		return
	}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	changed := false
	if doc, code := cli.Exec(cctx, opts, []string{"project", "list"}); code == 0 {
		l.rememberProjects(doc)
		changed = l.rememberProjectTopology(doc, false) || changed
	}
	if doc, code := cli.Exec(cctx, opts, []string{"agent", "list"}); code == 0 {
		changed = l.rememberAgentTopology(doc, "", "") || changed
	}
	if changed {
		l.notifyChanged()
	}
}

// remember keeps the session a session_start made, and the conversation
// that made it.
func (l *Link) remember(raw json.RawMessage, doc []byte, conversation string) {
	var args struct {
		Project string `json:"project"`
	}
	var d struct {
		Session struct {
			ID    string `json:"session_id"`
			Title string `json:"title"`
			Agent string `json:"agent"`
		} `json:"session"`
	}
	json.Unmarshal(raw, &args)
	if json.Unmarshal(doc, &d) != nil || d.Session.ID == "" {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.st.Sessions) >= maxSessions {
		oldest, at := "", time.Now()
		for id, s := range l.st.Sessions {
			if s.At.Before(at) {
				oldest, at = id, s.At
			}
		}
		delete(l.st.Sessions, oldest)
	}
	l.st.Sessions[d.Session.ID] = session{Project: args.Project, Title: d.Session.Title, Agent: d.Session.Agent, At: time.Now(), Conversation: conversation}
	l.saveLocked()
}

// gaveWork notes that conversation wrote to or answered one of her
// sessions: its news goes back there from now on.
func (l *Link) gaveWork(raw json.RawMessage, conversation string) {
	var a struct {
		SessionID string `json:"session_id"`
	}
	json.Unmarshal(raw, &a)
	id := bareSession(a.SessionID)
	l.mu.Lock()
	defer l.mu.Unlock()
	if s, ok := l.st.Sessions[id]; ok && s.Conversation != conversation {
		s.Conversation = conversation
		l.st.Sessions[id] = s
		l.saveLocked()
	}
}

// bareSession is a session's id without its machine: s_… of m_…/s_….
func bareSession(id string) string {
	if _, s, ok := strings.Cut(id, "/"); ok {
		return s
	}
	return id
}

// Describe says what a call that writes would do, for the owner's
// approval, and the rule "don't ask again" would keep: the project. A
// write to a session she did not start has no rule, and is asked each time.
func (l *Link) Describe(_ context.Context, _, name string, raw json.RawMessage) (string, []string) {
	var a struct {
		Project   string   `json:"project"`
		Prompt    string   `json:"prompt"`
		Agent     string   `json:"agent"`
		SessionID string   `json:"session_id"`
		Message   string   `json:"message"`
		Files     []string `json:"files"`
		Choose    []string `json:"choose"`
		Text      string   `json:"text"`
		Item      []string `json:"item"`
		Decline   bool     `json:"decline"`
	}
	json.Unmarshal(raw, &a)
	attached := ""
	if len(a.Files) > 0 {
		var names []string
		for _, f := range a.Files {
			if b := filepath.Base(strings.TrimSpace(f)); b != "" && b != "." {
				names = append(names, b)
			}
		}
		if len(names) > 0 {
			attached = "\n\nFiles: " + strings.Join(names, ", ")
		}
	}
	if name == "session_start" {
		ag := a.Agent
		if ag == "" {
			ag = l.projectAgent(a.Project)
		}
		if ag == "" {
			return fmt.Sprintf("Start a coding agent in %s\n\n%s%s", a.Project, a.Prompt, attached), rule(a.Project)
		}
		return fmt.Sprintf("Start %s in %s\n\n%s%s", agentName(ag), a.Project, a.Prompt, attached), rule(a.Project)
	}
	l.mu.Lock()
	s, known := l.st.Sessions[bareSession(a.SessionID)]
	l.mu.Unlock()
	where := "session " + a.SessionID
	var words []string
	if known {
		where = fmt.Sprintf("%q (%s, %s)", s.Title, agentName(s.Agent), s.Project)
		words = rule(s.Project)
	}
	if name == "session_send" {
		return fmt.Sprintf("Write to %s\n\n%s%s", where, a.Message, attached), words
	}
	answer := strings.Join(append(append(a.Choose, a.Item...), a.Text), "\n")
	if a.Decline {
		answer = "(nobody will answer: go on alone)"
	}
	return fmt.Sprintf("Answer the question in %s\n\n%s", where, strings.TrimSpace(answer)), words
}

// rule is what the owner's "don't ask again" keeps for a project.
func rule(project string) []string {
	if project == "" {
		return nil
	}
	return []string{"mesh", project}
}

// Render is the news of one of her sessions as her reads it, the
// assistant it is for, and the conversation of hers that gave the session
// work (empty: her main one).
func (l *Link) Render(m *inboxv1.Message) (bot, conversation, from, text string, ok bool) {
	if m.GetSessionNews() == nil {
		return "", "", "", "", false
	}
	as := m.GetTo().GetSession()
	l.mu.Lock()
	bot = l.st.Names[as]
	conversation = l.st.Sessions[bareSession(m.GetSessionNews().GetSessionId())].Conversation
	l.mu.Unlock()
	if bot == "" {
		bot = as
	}
	from, text = newsText(m, time.Now())
	return bot, conversation, from, text, true
}

// Run follows her inbox until ctx ends or her grant is revoked: the news
// of her sessions goes to the machine, and anything else is refused (she
// takes no messages from agents yet, docs/her-mesh.md §6.6).
func (l *Link) Run(ctx context.Context) {
	wait := time.Second
	for ctx.Err() == nil {
		opts, ok := l.options()
		if !ok {
			return
		}
		if opts.Identity.RelayURL == "" {
			// Local standalone mode: this machine's session news reaches Her in
			// process (Machine.herTakes) without polling a relay inbox.
			<-ctx.Done()
			return
		}
		go l.refreshRemoteTopology(ctx)
		start := time.Now()
		err := cli.Follow(ctx, opts, func(m *inboxv1.Message, from *identity.ContactInfo) string {
			if from.Kind != "machine" || m.GetSessionNews() == nil {
				return "refused"
			}
			if !l.cfg.News(m) {
				return ""
			}
			return "handled"
		})
		if ctx.Err() != nil {
			return
		}
		if cli.ErrRevoked(err) {
			l.cfg.Revoked()
			return
		}
		if time.Since(start) > time.Minute {
			wait = time.Second
		}
		l.cfg.Logger.Debug("Her's inbox", "err", err)
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
		wait = min(2*wait, time.Minute)
	}
}
