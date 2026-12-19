package preview

import (
	"errors"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	"github.com/hermeshai/hermesh/pkg/identity"
)

func request(t *testing.T, m proto.Message) *localv1.SigningRequest {
	t.Helper()
	body, err := proto.MarshalOptions{Deterministic: true}.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	typ := identity.MessageType(m)
	return &localv1.SigningRequest{Type: typ, Body: body, Message: identity.SigningInput(typ, body)}
}

func spki(t *testing.T) []byte {
	k, _ := identity.GenerateKey()
	return identity.MarshalPublicKey(k.Public())
}

func TestRefusals(t *testing.T) {
	g := request(t, &identityv1.Grant{OwnerId: "o_x", ClientLabel: "bot", ClientPublicKey: spki(t), ExpiresAt: timestamppb.Now(), Version: 1})
	var refused *Refused

	// What is signed must be what is shown.
	bad := proto.Clone(g).(*localv1.SigningRequest)
	bad.Message = identity.SigningInput(g.Type, []byte("other"))
	if _, err := Cards([]*localv1.SigningRequest{bad}, Hints{}, "en"); !errors.As(err, &refused) {
		t.Fatalf("a message that isn't the body: %v", err)
	}
	// A field this version doesn't know.
	unknown := proto.Clone(g).(*localv1.SigningRequest)
	unknown.Body = protowire.AppendVarint(protowire.AppendTag(unknown.Body, 999, protowire.VarintType), 1)
	unknown.Message = identity.SigningInput(g.Type, unknown.Body)
	if _, err := Cards([]*localv1.SigningRequest{unknown}, Hints{}, "en"); !errors.As(err, &refused) {
		t.Fatalf("an unknown field: %v", err)
	}
	// A type it doesn't know.
	other := request(t, &identityv1.RevocationList{OwnerId: "o_x"})
	if _, err := Cards([]*localv1.SigningRequest{other}, Hints{}, "en"); !errors.As(err, &refused) {
		t.Fatalf("an unknown type: %v", err)
	}
	// One refusal refuses the batch.
	if _, err := Cards([]*localv1.SigningRequest{g, other}, Hints{}, "en"); err == nil {
		t.Fatal("a batch with one it can't show")
	}
	// Said in the signer's language, and the way on is updating the signer.
	_, err := Cards([]*localv1.SigningRequest{unknown}, Hints{}, "en")
	if !strings.Contains(err.Error(), "the signer is older than Hermesh; update the signer") {
		t.Fatalf("in English: %v", err)
	}
	_, err = Cards([]*localv1.SigningRequest{unknown}, Hints{}, "zh-CN")
	if want := "无法完整显示这项请求（hermesh.identity.v1.Grant）：它含有这个签名器不认识的内容：签名器比 Hermesh 旧，请更新签名器"; err == nil || err.Error() != want || !errors.As(err, &refused) {
		t.Fatalf("in Chinese: %v", err)
	}
}

// An erase order says what it does and that it can't be undone.
func TestEraseCard(t *testing.T) {
	cs, err := Cards([]*localv1.SigningRequest{request(t, &identityv1.EraseOrder{OwnerId: "o_x", EraseId: "e1"})}, Hints{}, "en")
	if err != nil || cs[0].Title != "Erase everything in your Hermesh" || !strings.Contains(cs[0].Why, "can't be undone") || cs[0].Warning == "" ||
		!strings.Contains(strings.Join(cs[0].Lines, "\n"), "Erase ID: e1") {
		t.Fatalf("erase: %+v %v", cs, err)
	}
}

func TestCards(t *testing.T) {
	client := spki(t)
	g := &identityv1.Grant{OwnerId: "o_x", ClientLabel: "bot", ClientPublicKey: client, ProjectIds: []string{"*"}, MachineIds: []string{"m_1"},
		Agents: []string{"claude"}, ExpiresAt: timestamppb.New(time.Now().Add(30 * 24 * time.Hour)), Version: 1}
	cs, err := Cards([]*localv1.SigningRequest{request(t, g)}, Hints{MachineNames: map[string]string{"m_1": "vps-1"}}, "en")
	if err != nil {
		t.Fatal(err)
	}
	c := cs[0]
	if c.Title != "Approve “bot” to connect to your computers" || c.Code != identity.VerificationCode(identityv1.PairingKind_PAIRING_KIND_CLIENT, client, "o_x") ||
		!strings.Contains(strings.Join(c.Lines, "\n"), "Machines: vps-1") || !strings.Contains(strings.Join(c.Lines, "\n"), "Projects: all") {
		t.Fatalf("grant: %+v", c)
	}
	// One the person confirmed has nothing to compare.
	r := request(t, g)
	r.Confirmed = true
	if cs, _ := Cards([]*localv1.SigningRequest{r}, Hints{}, "en"); cs[0].Code != "" {
		t.Fatalf("a confirmed grant shows a code: %+v", cs[0])
	}

	// A new trusted device: by the devices before it.
	old, added := spki(t), spki(t)
	root := &identityv1.RootCert{OwnerId: "o_x", Version: 2, RootKeys: []*identityv1.RootKey{{PublicKey: old, Label: "phone"}, {PublicKey: added, Label: "vps-2"}}}
	h := Hints{Devices: map[string]string{identity.Fingerprint(old): "phone"}}
	cs, err = Cards([]*localv1.SigningRequest{request(t, root)}, h, "en")
	if err != nil || cs[0].Title != "Add “vps-2” as a trusted device" || cs[0].Code == "" {
		t.Fatalf("adding a device: %+v %v", cs, err)
	}
	r = request(t, root)
	r.Confirmed = true // looked up by its code
	if cs, _ := Cards([]*localv1.SigningRequest{r}, h, "en"); cs[0].Code != "" {
		t.Fatalf("a device found by its code shows a code: %+v", cs[0])
	}
	// Removing one, with what it signed re-issued.
	gone := &identityv1.RootCert{OwnerId: "o_x", Version: 3, RootKeys: []*identityv1.RootKey{{PublicKey: added, Label: "vps-2"}}}
	h = Hints{Devices: map[string]string{identity.Fingerprint(old): "phone", identity.Fingerprint(added): "vps-2"}, MachineNames: map[string]string{"m_1": "vps-1"}}
	cs, err = Cards([]*localv1.SigningRequest{request(t, gone), request(t, &identityv1.MachineCert{OwnerId: "o_x", MachineId: "m_1", MachinePublicKey: spki(t)})}, h, "en")
	if err != nil || cs[0].Title != "Remove trusted device “phone”" || cs[1].Title != "Re-issue the certificate of machine “vps-1”" ||
		!strings.Contains(cs[1].Why, "now signed by this computer") {
		t.Fatalf("removing a device: %+v %v", cs, err)
	}

	// The same devices, and the owner's choice about MCP connections
	// (docs/connect-methods.md): the card says which, and warns of turning
	// them on. A cert that also adds a device still says what it carries.
	h = Hints{Devices: map[string]string{identity.Fingerprint(old): "phone", identity.Fingerprint(added): "vps-2"}}
	on := &identityv1.RootCert{OwnerId: "o_x", Version: 3, RootKeys: root.RootKeys, CustodialPolicy: identityv1.CustodialPolicy_CUSTODIAL_POLICY_ALLOWED}
	cs, err = Cards([]*localv1.SigningRequest{request(t, on)}, h, "en")
	if err != nil || cs[0].Title != "Turn on MCP connections" || !strings.Contains(cs[0].Warning, "compromised") || !slices.Contains(cs[0].Lines, "MCP connections: on") || cs[0].Code != "" {
		t.Fatalf("turning MCP connections on: %+v %v", cs, err)
	}
	if JoinMatch([]*localv1.SigningRequest{request(t, on)}, h) != nil {
		t.Fatal("a cert that adds no device shows digits")
	}
	off := &identityv1.RootCert{OwnerId: "o_x", Version: 4, RootKeys: root.RootKeys, CustodialPolicy: identityv1.CustodialPolicy_CUSTODIAL_POLICY_DENIED}
	cs, err = Cards([]*localv1.SigningRequest{request(t, off)}, h, "en")
	if err != nil || cs[0].Title != "Turn off MCP connections" || cs[0].Warning != "" || !strings.Contains(cs[0].Why, "CLI are not affected") {
		t.Fatalf("turning MCP connections off: %+v %v", cs, err)
	}
	if cs, _ := Cards([]*localv1.SigningRequest{request(t, on)}, h, "zh-CN"); cs[0].Title != "开启 MCP 连接" || !slices.Contains(cs[0].Lines, "MCP 连接：开启") {
		t.Fatalf("turning MCP connections on, in Chinese: %+v", cs[0])
	}
	carried := &identityv1.RootCert{OwnerId: "o_x", Version: 2, RootKeys: root.RootKeys, CustodialPolicy: identityv1.CustodialPolicy_CUSTODIAL_POLICY_ALLOWED}
	cs, err = Cards([]*localv1.SigningRequest{request(t, carried)}, Hints{Devices: map[string]string{identity.Fingerprint(old): "phone"}}, "en")
	if err != nil || cs[0].Title != "Add “vps-2” as a trusted device" || !slices.Contains(cs[0].Lines, "MCP connections: on") {
		t.Fatalf("adding a device with MCP connections on: %+v %v", cs, err)
	}

	// Joining: this computer's request, and its own machine, admitted by its key.
	join := &identityv1.PairingRequest{Kind: identityv1.PairingKind_PAIRING_KIND_DEVICE, Label: "pc", OwnerId: "o_x", SubjectPublicKey: spki(t)}
	own := &identityv1.MachineCert{OwnerId: "o_x", MachineId: "m_2", MachinePublicKey: spki(t), DeviceKeyId: "k_1"}
	cs, err = Cards([]*localv1.SigningRequest{request(t, join), request(t, own)}, Hints{}, "en")
	if err != nil || cs[0].Title != "Add this computer to your Hermesh" || cs[0].Code == "" ||
		cs[1].Title != "Share the agents on this computer" || cs[1].Code != "" || cs[1].Warning != "" || !cs[0].Own || !cs[1].Own {
		t.Fatalf("joining: %+v %v", cs, err)
	}

	// A project added from here.
	add := &identityv1.AdminCommand{TargetMachineId: "m_1", Command: &identityv1.AdminCommand_AddProject{AddProject: &identityv1.AddProject{ProjectId: "app", Path: "~/app"}}}
	if cs, err := Cards([]*localv1.SigningRequest{request(t, add)}, Hints{MachineNames: map[string]string{"m_1": "vps-1"}}, "en"); err != nil || cs[0].Title != "Add project “app” to machine vps-1" {
		t.Fatalf("add project: %+v %v", cs, err)
	}
}

// Her's commands say what they let Her do on the machine: run there, an
// assistant act without asking (warned), a command start there, shown as it
// will run; an approval mode this version doesn't know is refused.
func TestHerCards(t *testing.T) {
	h := Hints{MachineNames: map[string]string{"m_1": "vps-1"}}
	admin := func(c *identityv1.AdminCommand) *localv1.SigningRequest {
		c.TargetMachineId = "m_1"
		return request(t, c)
	}
	on := admin(&identityv1.AdminCommand{Command: &identityv1.AdminCommand_SetHer{SetHer: &identityv1.SetHer{Enabled: true}}})
	full := admin(&identityv1.AdminCommand{Command: &identityv1.AdminCommand_SetHerAssistantMode{SetHerAssistantMode: &identityv1.SetHerAssistantMode{BotId: "b1", PermissionMode: "bypass-permissions"}}})
	asks := admin(&identityv1.AdminCommand{Command: &identityv1.AdminCommand_SetHerAssistantMode{SetHerAssistantMode: &identityv1.SetHerAssistantMode{BotId: "b1", PermissionMode: "manual"}}})
	autoMode := admin(&identityv1.AdminCommand{Command: &identityv1.AdminCommand_SetHerAssistantMode{SetHerAssistantMode: &identityv1.SetHerAssistantMode{BotId: "b1", PermissionMode: "auto"}}})
	connector := admin(&identityv1.AdminCommand{Command: &identityv1.AdminCommand_SetHerCommandConnector{SetHerCommandConnector: &identityv1.SetHerCommandConnector{
		Name: "files", Command: "npx", Args: []string{"-y", "my server"}, Env: map[string]string{"B": "2", "A": "line\nbreak"}}}})
	cs, err := Cards([]*localv1.SigningRequest{on, full, asks, connector, autoMode}, h, "en")
	if err != nil {
		t.Fatal(err)
	}
	if cs[0].Title != "Turn Her on for machine vps-1" || !strings.Contains(cs[0].Why, "run commands") {
		t.Fatalf("Her on: %+v", cs[0])
	}
	if cs[1].Title != "Give an assistant of Her full access on machine vps-1" || cs[1].Warning == "" || !slices.Contains(cs[1].Lines, "Assistant ID: b1") {
		t.Fatalf("full access: %+v", cs[1])
	}
	if cs[2].Title != "Set how an assistant of Her acts on machine vps-1" || cs[2].Warning != "" || !slices.Contains(cs[2].Lines, "Approval mode: asks before each file change and command") {
		t.Fatalf("asking first: %+v", cs[2])
	}
	if cs[4].Title != "Set how an assistant of Her acts on machine vps-1" || cs[4].Warning != "" || !slices.Contains(cs[4].Lines, "Approval mode: changes files and runs routine checks without asking") {
		t.Fatalf("auto mode: %+v", cs[4])
	}
	if want := []string{`Command: npx -y "my server"`, `Environment: A="line\nbreak"`, "Environment: B=2"}; cs[3].Title != "Let Her start connector “files” on machine vps-1" ||
		!slices.Equal(cs[3].Lines, want) || cs[3].Warning == "" {
		t.Fatalf("a connector: %+v", cs[3])
	}
	unknown := admin(&identityv1.AdminCommand{Command: &identityv1.AdminCommand_SetHerAssistantMode{SetHerAssistantMode: &identityv1.SetHerAssistantMode{BotId: "b1", PermissionMode: "yolo"}}})
	var refused *Refused
	if _, err := Cards([]*localv1.SigningRequest{unknown}, h, "en"); !errors.As(err, &refused) {
		t.Fatalf("an unknown mode: %v", err)
	}
	if cs, err := Cards([]*localv1.SigningRequest{connector}, h, "zh-CN"); err != nil || cs[0].Title != "允许 Her 在环境 vps-1上启动连接器“files”" {
		t.Fatalf("in Chinese: %+v %v", cs, err)
	}
}

// TestJoinMatch: the digits of a root cert that adds a device, named by the
// devices before it; of a machine cert that asked for them; none for a
// removal, a first setup or a machine that did not ask.
func TestJoinMatch(t *testing.T) {
	old, added := spki(t), spki(t)
	root := request(t, &identityv1.RootCert{OwnerId: "o_x", Version: 2, RootKeys: []*identityv1.RootKey{{PublicKey: old, Label: "pc"}, {PublicKey: added, Label: "iPhone"}}})
	before := Hints{Devices: map[string]string{identity.Fingerprint(old): "pc"}}
	if m := JoinMatch([]*localv1.SigningRequest{root}, before); m == nil || *m != (Match{Label: "iPhone", Digits: identity.JoinMatchCode(root.Body)}) {
		t.Fatalf("a device added: %+v", m)
	}
	if m := JoinMatch([]*localv1.SigningRequest{root}, Hints{}); m == nil || m.Label != "" || m.Digits != identity.JoinMatchCode(root.Body) {
		t.Fatalf("devices not listed: %+v", m)
	}
	after := Hints{Devices: map[string]string{identity.Fingerprint(old): "pc", identity.Fingerprint(added): "iPhone"}}
	if m := JoinMatch([]*localv1.SigningRequest{root}, after); m != nil {
		t.Fatalf("nothing added: %+v", m)
	}
	first := request(t, &identityv1.RootCert{OwnerId: "o_x", Version: 1, RootKeys: []*identityv1.RootKey{{PublicKey: old, Label: "pc"}}})
	if m := JoinMatch([]*localv1.SigningRequest{first}, Hints{}); m != nil {
		t.Fatalf("first setup: %+v", m)
	}
	machine := request(t, &identityv1.MachineCert{OwnerId: "o_x", MachineId: "m_1", MachinePublicKey: spki(t)})
	if m := JoinMatch([]*localv1.SigningRequest{machine}, before); m != nil {
		t.Fatalf("a machine that did not ask: %+v", m)
	}
	machine.ShowMatch = true
	if m := JoinMatch([]*localv1.SigningRequest{machine}, before); m == nil || *m != (Match{Digits: identity.JoinMatchCode(machine.Body), Machine: true}) {
		t.Fatalf("a machine that asked: %+v", m)
	}
}

// Every text a card or a refusal shows has its Chinese, with the same
// verbs, and the Chinese file holds nothing they don't use.
func TestWords(t *testing.T) {
	src, err := os.ReadFile("preview.go")
	if err != nil {
		t.Fatal(err)
	}
	used := map[string]bool{"2006-01-02": true}
	for _, m := range regexp.MustCompile(`(?:w\.f\(|Refused\{[^,]+, )("(?:[^"\\]|\\.)*")`).FindAllSubmatch(src, -1) {
		k, err := strconv.Unquote(string(m[1]))
		if err != nil {
			t.Fatal(err)
		}
		used[k] = true
	}
	verbs := regexp.MustCompile(`%(\[\d+\])?[sd]`)
	for _, lang := range []string{"zh-CN", "ja", "ko", "de"} {
		dict := wordsFor(lang)
		for k := range used {
			v, ok := dict[k]
			if !ok {
				t.Errorf("%s: missing %q", lang, k)
			} else if len(verbs.FindAllString(v, -1)) != len(verbs.FindAllString(k, -1)) {
				t.Errorf("%s: %q -> %q has other verbs", lang, k, v)
			}
		}
		for k := range dict {
			if !used[k] {
				t.Errorf("%s: unused %q", lang, k)
			}
		}
	}
	add := &identityv1.AdminCommand{TargetMachineId: "m_1", Command: &identityv1.AdminCommand_AddProject{AddProject: &identityv1.AddProject{ProjectId: "app", Path: "~/app"}}}
	if cs, err := Cards([]*localv1.SigningRequest{request(t, add)}, Hints{MachineNames: map[string]string{"m_1": "vps-1"}}, "zh-CN"); err != nil || cs[0].Title != "给环境 vps-1添加项目“app”" {
		t.Fatalf("in Chinese: %+v %v", cs, err)
	}
	if cs, err := Cards([]*localv1.SigningRequest{request(t, add)}, Hints{MachineNames: map[string]string{"m_1": "vps-1"}}, "ja"); err != nil || cs[0].Title != "環境 vps-1 にプロジェクト「app」を追加" {
		t.Fatalf("in Japanese: %+v %v", cs, err)
	}
	if cs, err := Cards([]*localv1.SigningRequest{request(t, add)}, Hints{MachineNames: map[string]string{"m_1": "vps-1"}}, "ko"); err != nil || cs[0].Title != "환경 vps-1에 프로젝트 “app” 추가" {
		t.Fatalf("in Korean: %+v %v", cs, err)
	}
	if cs, err := Cards([]*localv1.SigningRequest{request(t, add)}, Hints{MachineNames: map[string]string{"m_1": "vps-1"}}, "de"); err != nil || cs[0].Title != "Projekt „app“ zu Umgebung vps-1 hinzufügen" {
		t.Fatalf("in German: %+v %v", cs, err)
	}
}

func TestGrantRuntimeModeCeiling(t *testing.T) {
	pub := spki(t)
	h := Hints{MachineNames: map[string]string{"m_1": "vps-1"}}
	g := &identityv1.Grant{
		OwnerId:         "o_x",
		GrantId:         "g_1",
		Version:         1,
		ClientLabel:     "bot",
		ClientPublicKey: pub,
		ProjectIds:      []string{"app"},
		MachineIds:      []string{"m_1"},
		Agents:          []string{"claude"},
		MaxRuntimeMode:  identityv1.RuntimeMode_RUNTIME_MODE_AUTO_EDITS,
	}
	cs, err := Cards([]*localv1.SigningRequest{request(t, g)}, h, "en")
	if err != nil || !slices.Contains(cs[0].Lines, "Autonomy limit: changes files without asking, asks before other commands") {
		t.Fatalf("auto_edits grant card: %+v %v", cs, err)
	}
	zhCards, err := Cards([]*localv1.SigningRequest{request(t, g)}, h, "zh-CN")
	if err != nil || !slices.Contains(zhCards[0].Lines, "权限上限：改文件不问，运行其他命令前先问") {
		t.Fatalf("zh-CN auto_edits grant card: %+v %v", zhCards, err)
	}
	// The machine's own limit, and a folder made for a project (settings, signed when a device asks to).
	limit := &identityv1.AdminCommand{TargetMachineId: "m_1", Command: &identityv1.AdminCommand_SetMaxRuntimeMode{SetMaxRuntimeMode: &identityv1.SetMaxRuntimeMode{Mode: identityv1.RuntimeMode_RUNTIME_MODE_AUTO}}}
	folder := &identityv1.AdminCommand{TargetMachineId: "m_1", Command: &identityv1.AdminCommand_CreateFolder{CreateFolder: &identityv1.CreateFolder{Parent: "~/code", Name: "app", GitInit: true}}}
	cs, err = Cards([]*localv1.SigningRequest{request(t, limit), request(t, folder)}, h, "zh-CN")
	if err != nil || cs[0].Title != "限制环境 vps-1上会话的权限" || !slices.Contains(cs[0].Lines, "最多：改文件和运行常规检查不问，其余操作前先问") ||
		cs[1].Title != "在环境 vps-1上新建文件夹“app”" || !slices.Contains(cs[1].Lines, "位置：~/code") {
		t.Fatalf("machine limit and new folder: %+v %v", cs, err)
	}
	unknown := &identityv1.AdminCommand{Command: &identityv1.AdminCommand_SetMaxRuntimeMode{SetMaxRuntimeMode: &identityv1.SetMaxRuntimeMode{Mode: identityv1.RuntimeMode(99)}}}
	if _, err := Cards([]*localv1.SigningRequest{request(t, unknown)}, h, "en"); !errors.As(err, new(*Refused)) {
		t.Fatalf("an unknown machine limit must be refused, got: %v", err)
	}
	bad := request(t, &identityv1.Grant{OwnerId: "o_x", ClientLabel: "bot", ClientPublicKey: pub, MaxRuntimeMode: identityv1.RuntimeMode(99)})
	var refused *Refused
	if _, err := Cards([]*localv1.SigningRequest{bad}, h, "en"); !errors.As(err, &refused) {
		t.Fatalf("unknown runtime mode must be refused, got: %v", err)
	}

	proxyCmd := &identityv1.AdminCommand{TargetMachineId: "m_1", Command: &identityv1.AdminCommand_SetNetworkProxy{
		SetNetworkProxy: &identityv1.SetNetworkProxy{Agent: "codex", Config: &identityv1.NetworkProxyConfig{Mode: identityv1.ProxyMode_PROXY_MODE_CUSTOM, Url: "socks5://127.0.0.1:1080"}},
	}}
	defaultsCmd := &identityv1.AdminCommand{TargetMachineId: "m_1", Command: &identityv1.AdminCommand_SetAgentDefaults{
		SetAgentDefaults: &identityv1.AgentDefaults{Agent: "codex", Speed: identityv1.AgentSpeed_AGENT_SPEED_FAST},
	}}
	for _, tc := range []struct {
		lang      string
		wantProxy string
		wantSpeed string
	}{
		{"en", "Update network proxy for Codex on machine vps-1 (Custom proxy)", "Speed: Fast"},
		{"zh-CN", "更新 环境 vps-1上的 Codex 的网络代理（自定义代理）", "速度：快速"},
		{"ja", "環境 vps-1 上の Codex のネットワークプロキシを更新（カスタムプロキシ）", "速度：高速"},
		{"ko", "환경 vps-1의 Codex의 네트워크 프록시 업데이트 (사용자 지정 프록시)", "속도: 빠름"},
		{"de", "Netzwerk-Proxy für Codex auf Umgebung vps-1 aktualisieren (Eigener Proxy)", "Geschwindigkeit: Schnell"},
	} {
		got, err := Cards([]*localv1.SigningRequest{request(t, proxyCmd), request(t, defaultsCmd)}, h, tc.lang)
		if err != nil || got[0].Title != tc.wantProxy || !slices.Contains(got[1].Lines, tc.wantSpeed) {
			t.Fatalf("%s proxy/defaults cards: %+v %v", tc.lang, got, err)
		}
	}
}

func TestGrantAgentTitlesIncludeQwenPawAndQoderCN(t *testing.T) {
	g := &identityv1.Grant{
		OwnerId:         "o_x",
		ClientLabel:     "bot",
		ClientPublicKey: spki(t),
		ProjectIds:      []string{"*"},
		MachineIds:      []string{"m_1"},
		Agents:          []string{"qwenpaw", "qoder-cn"},
		ExpiresAt:       timestamppb.New(time.Now().Add(24 * time.Hour)),
		Version:         1,
	}
	cs, err := Cards([]*localv1.SigningRequest{request(t, g)}, Hints{MachineNames: map[string]string{"m_1": "vps-1"}}, "en")
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(cs[0].Lines, "\n")
	if !strings.Contains(joined, "QwenPaw") || !strings.Contains(joined, "Qoder CN") {
		t.Fatalf("grant lines missing human-readable agent titles:\n%s", joined)
	}
}

func TestShareCardShowsMachineIDNotBeforeAndSanitizesLabels(t *testing.T) {
	notBefore := time.Date(2031, 7, 19, 12, 0, 0, 0, time.UTC)
	evilLabel := "Alice\u202e\n\t\x1b[31mFAKE_PROMPT"
	sh := &identityv1.Share{
		OwnerId:      "o_sharer",
		ShareId:      "sh_1",
		Version:      1,
		GranteeLabel: evilLabel,
		MachineId:    "m_prod",
		Role:         identityv1.ShareRole_SHARE_ROLE_COLLABORATOR_DIRECT,
		NotBefore:    timestamppb.New(notBefore),
		Grantee:      &identityv1.Share_PersonOwnerId{PersonOwnerId: "o_grantee"},
		Resource:     &identityv1.Share_SessionId{SessionId: "s_prod_1"},
	}

	hints := Hints{MachineNames: map[string]string{"m_prod": "Dev\u202e\nSandbox"}}
	cards, err := Cards([]*localv1.SigningRequest{request(t, sh)}, hints, "en")
	if err != nil || len(cards) != 1 {
		t.Fatalf("Cards failed: %v %v", cards, err)
	}
	c := cards[0]
	wantDate := notBefore.Local().Format(time.DateOnly)
	if !slices.Contains(c.Lines, "Machines: Dev Sandbox") {
		t.Fatalf("expected sanitized machine name line, got: %q", c.Lines)
	}
	if !slices.Contains(c.Lines, "Machine ID: m_prod") {
		t.Fatalf("expected Machine ID: m_prod alongside friendly alias, got: %q", c.Lines)
	}
	if !slices.Contains(c.Lines, "Not before: "+wantDate) {
		t.Fatalf("expected Not before: %s in Lines, got: %q", wantDate, c.Lines)
	}
	if strings.ContainsAny(c.Title, "\u202e\x1b\n\t") || c.Title != "Share a session with “Alice [31mFAKE_PROMPT”" {
		t.Fatalf("expected sanitized GranteeLabel in Title, got: %q", c.Title)
	}

	// Verify localized "Not before" across all 4 non-English locales.
	for _, tc := range []struct {
		lang       string
		wantPrefix string
	}{
		{"de", "Gültig ab: "},
		{"ja", "開始日："},
		{"ko", "시작일: "},
		{"zh-CN", "生效日期："},
	} {
		locCards, lErr := Cards([]*localv1.SigningRequest{request(t, sh)}, hints, tc.lang)
		if lErr != nil || len(locCards) != 1 {
			t.Fatalf("%s Cards failed: %v %v", tc.lang, locCards, lErr)
		}
		if !slices.ContainsFunc(locCards[0].Lines, func(l string) bool { return strings.HasPrefix(l, tc.wantPrefix) }) {
			t.Fatalf("%s missing localized Not before (%q) in %q", tc.lang, tc.wantPrefix, locCards[0].Lines)
		}
	}

	// Empty/control-only GranteeLabel falls back to PersonOwnerId.
	shOnlyControls := proto.Clone(sh).(*identityv1.Share)
	shOnlyControls.GranteeLabel = "\u200e\u202e\n\t\x1b\u2066\u061c"
	fbCards, err := Cards([]*localv1.SigningRequest{request(t, shOnlyControls)}, hints, "en")
	if err != nil || fbCards[0].Title != "Share a session with “o_grantee”" {
		t.Fatalf("expected fallback to PersonOwnerId when GranteeLabel is empty after sanitizing, got %+v (%v)", fbCards, err)
	}
}

func checkOneofTagsAfterNonOneof(md protoreflect.MessageDescriptor, visited map[protoreflect.FullName]bool) []string {
	if visited[md.FullName()] {
		return nil
	}
	visited[md.FullName()] = true

	var violations []string
	var maxNonOneof protowire.Number
	var maxNonOneofName protoreflect.Name
	fields := md.Fields()
	for i := 0; i < fields.Len(); i++ {
		fd := fields.Get(i)
		od := fd.ContainingOneof()
		if od == nil || od.IsSynthetic() {
			if fd.Number() > maxNonOneof {
				maxNonOneof = fd.Number()
				maxNonOneofName = fd.Name()
			}
		}
	}
	for i := 0; i < fields.Len(); i++ {
		fd := fields.Get(i)
		od := fd.ContainingOneof()
		if od != nil && !od.IsSynthetic() && maxNonOneof > 0 && fd.Number() <= maxNonOneof {
			violations = append(violations, string(md.FullName())+": oneof field "+string(fd.Name())+
				" (tag "+strconv.Itoa(int(fd.Number()))+") <= non-oneof field "+string(maxNonOneofName)+
				" (tag "+strconv.Itoa(int(maxNonOneof))+")")
		}
		if fd.Kind() == protoreflect.MessageKind {
			if fd.IsMap() {
				if mv := fd.MapValue(); mv.Kind() == protoreflect.MessageKind {
					violations = append(violations, checkOneofTagsAfterNonOneof(mv.Message(), visited)...)
				}
			} else {
				violations = append(violations, checkOneofTagsAfterNonOneof(fd.Message(), visited)...)
			}
		}
	}
	return violations
}

func TestHardwareSignedMessagesFieldOrderMatchesTagOrder(t *testing.T) {
	// Self-check: verify the validator catches identityv1.Credentials (not hardware-signed),
	// where oneof subject (tags 2..4) precedes non-oneof fields (tags 5..7).
	if got := checkOneofTagsAfterNonOneof((&identityv1.Credentials{}).ProtoReflect().Descriptor(), map[protoreflect.FullName]bool{}); len(got) == 0 {
		t.Fatal("expected checkOneofTagsAfterNonOneof to catch identityv1.Credentials tag ordering")
	}

	hardwareSigned := []proto.Message{
		&identityv1.RootCert{},
		&identityv1.OwnerDeviceCert{},
		&identityv1.PairingRequest{},
		&identityv1.MachineCert{},
		&identityv1.Grant{},
		&identityv1.AdminCommand{},
		&identityv1.Share{},
		&identityv1.EraseOrder{},
	}
	for _, m := range hardwareSigned {
		md := m.ProtoReflect().Descriptor()
		if violations := checkOneofTagsAfterNonOneof(md, map[protoreflect.FullName]bool{}); len(violations) > 0 {
			t.Errorf("%s violates Go-vs-Swift/Java deterministic wire tag order:\n%s", md.FullName(), strings.Join(violations, "\n"))
		}
	}
}
