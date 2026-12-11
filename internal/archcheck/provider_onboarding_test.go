package archcheck_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	"github.com/hermeshai/hermesh/internal/kernel/catalog"
	"github.com/hermeshai/hermesh/internal/machine"
	"github.com/hermeshai/hermesh/internal/runtime/acp"
)

func readRepoText(t *testing.T, root, rel string, overrides map[string]string) string {
	t.Helper()
	if s, ok := overrides[rel]; ok {
		return s
	}
	b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return strings.ReplaceAll(string(b), "\r\n", "\n")
}

var quotedStringRE = regexp.MustCompile(`"([^"]+)"`)

func extractStringArrayBlock(src, anchor string) ([]string, bool) {
	idx := strings.Index(src, anchor)
	if idx < 0 {
		return nil, false
	}
	rest := src[idx+len(anchor):]
	open := strings.IndexByte(rest, '[')
	if open < 0 {
		return nil, false
	}
	rest = rest[open+1:]
	closeIdx := strings.IndexByte(rest, ']')
	if closeIdx < 0 {
		return nil, false
	}
	block := rest[:closeIdx]
	var out []string
	for _, line := range strings.Split(block, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "//") {
			continue
		}
		if c := strings.Index(trimmed, "//"); c >= 0 {
			trimmed = trimmed[:c]
		}
		for _, m := range quotedStringRE.FindAllStringSubmatch(trimmed, -1) {
			out = append(out, m[1])
		}
	}
	return out, true
}

func extractTSMapPairs(src, anchor string) (map[string]string, bool) {
	idx := strings.Index(src, anchor)
	if idx < 0 {
		return nil, false
	}
	rest := src[idx+len(anchor):]
	end := strings.Index(rest, "]);")
	if end < 0 {
		return nil, false
	}
	pairRE := regexp.MustCompile(`\[\s*"([^"]+)"\s*,\s*"([^"]+)"\s*\]`)
	out := map[string]string{}
	for _, m := range pairRE.FindAllStringSubmatch(rest[:end], -1) {
		out[m[1]] = m[2]
	}
	return out, true
}

func extractSwitchCases(src, funcAnchor string) (map[string]string, bool) {
	idx := strings.Index(src, funcAnchor)
	if idx < 0 {
		return nil, false
	}
	rest := src[idx:]
	// Read until closing top-level brace of the function.
	openBrace := strings.IndexByte(rest, '{')
	if openBrace < 0 {
		return nil, false
	}
	depth := 0
	end := -1
	for i := openBrace; i < len(rest); i++ {
		switch rest[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				end = i
			}
		}
		if end >= 0 {
			break
		}
	}
	if end < 0 {
		return nil, false
	}
	body := rest[openBrace:end]
	// Matches both Go (`case "id":\n return "Title"`) and Swift (`case "id": return "Title"` or `case "id": "Title"`).
	caseRE := regexp.MustCompile(`case\s+"([^"]+)"\s*:\s*(?:return\s+)?"([^"]+)"`)
	out := map[string]string{}
	for _, m := range caseRE.FindAllStringSubmatch(body, -1) {
		out[m[1]] = m[2]
	}
	return out, true
}

func scanProviderRegistryParity(t *testing.T, root string, overrides map[string]string) []string {
	t.Helper()
	var violations []string
	wantIDs := machine.AgentNames()

	agentsTS := readRepoText(t, root, "packages/ui/src/agents.ts", overrides)
	sheetHostSwift := readRepoText(t, root, "apps/ios/Hermesh/Views/Sheets/SheetHost.swift", overrides)
	composerSwift := readRepoText(t, root, "packages/HermeshKit/Sources/HermeshSessions/ThreadComposer.swift", overrides)

	for _, target := range []struct {
		rel, anchor, src string
	}{
		{"packages/ui/src/agents.ts", "export const codingAgentIds: readonly string[] =", agentsTS},
		{"apps/ios/Hermesh/Views/Sheets/SheetHost.swift", "let codingAgentIDs =", sheetHostSwift},
		{"packages/HermeshKit/Sources/HermeshSessions/ThreadComposer.swift", "private let presenceCanonicalOrder =", composerSwift},
	} {
		got, ok := extractStringArrayBlock(target.src, target.anchor)
		if !ok {
			violations = append(violations, fmt.Sprintf("%s: could not locate %s", target.rel, target.anchor))
			continue
		}
		if !slices.Equal(got, wantIDs) {
			violations = append(violations, fmt.Sprintf("%s (%s): provider ID order mismatch: got %v, want machine.AgentNames() %v", target.rel, target.anchor, got, wantIDs))
		}
	}

	// Catalog display names.
	catalogNames := map[string]string{}
	for _, inst := range catalog.DefaultInstances(false) {
		catalogNames[inst.InstanceId] = inst.DisplayName
	}
	for _, id := range wantIDs {
		dn := catalogNames[id]
		if dn == "" || dn == id {
			violations = append(violations, fmt.Sprintf("internal/kernel/catalog/catalog.go: missing human-readable DisplayName for %q (got %q)", id, dn))
		}
	}

	// TS and Swift/Go title tables.
	tsTitles, ok := extractTSMapPairs(agentsTS, "const titles = new Map([")
	if !ok {
		violations = append(violations, "packages/ui/src/agents.ts: missing `const titles = new Map([`")
	} else {
		for _, id := range wantIDs {
			if dn := tsTitles[id]; dn == "" || dn == id {
				violations = append(violations, fmt.Sprintf("packages/ui/src/agents.ts (titles): missing display title for %q", id))
			}
		}
	}

	textSwift := readRepoText(t, root, "packages/HermeshKit/Sources/HermeshSessions/Text.swift", overrides)
	previewGo := readRepoText(t, root, "internal/preview/preview.go", overrides)
	signingSwift := readRepoText(t, root, "packages/HermeshKit/Sources/HermeshKit/SigningPreview.swift", overrides)

	for _, tbl := range []struct {
		rel, anchor, src string
	}{
		{"packages/HermeshKit/Sources/HermeshSessions/Text.swift", "public func agentTitle(", textSwift},
		{"internal/preview/preview.go", "func agentTitle(", previewGo},
		{"packages/HermeshKit/Sources/HermeshKit/SigningPreview.swift", "public func codingAgentTitle(", signingSwift},
	} {
		cases, ok := extractSwitchCases(tbl.src, tbl.anchor)
		if !ok {
			violations = append(violations, fmt.Sprintf("%s: missing %s", tbl.rel, tbl.anchor))
			continue
		}
		for _, id := range wantIDs {
			if dn := cases[id]; dn == "" || dn == id {
				violations = append(violations, fmt.Sprintf("%s (%s): missing display title case for %q", tbl.rel, tbl.anchor, id))
			}
		}
	}

	// First-run onboarding sweep count in apps/desktop/e2e/onboarding.spec.ts (all codingAgentIds except "gemini").
	wantSweep := 0
	for _, id := range wantIDs {
		if id != "gemini" {
			wantSweep++
		}
	}
	onboardingSpec := readRepoText(t, root, "apps/desktop/e2e/onboarding.spec.ts", overrides)
	sweepRE := regexp.MustCompile(`locator\("\.fr-sweep > span"\)\)\.toHaveCount\((\d+)\)`)
	if m := sweepRE.FindStringSubmatch(onboardingSpec); m != nil {
		n, _ := strconv.Atoi(m[1])
		if n != wantSweep {
			violations = append(violations, fmt.Sprintf("apps/desktop/e2e/onboarding.spec.ts: hardcoded .fr-sweep > span count is %d, but codingAgentIds excluding gemini has %d entries; derive dynamically from codingAgentIds", n, wantSweep))
		}
	}

	// Multilingual README coding-agent table parity (all public coding agents: AgentNames minus hidden gemini and grouped qoder-cn).
	wantReadmeIDs := map[string]bool{}
	for _, id := range wantIDs {
		if id != "gemini" && id != "qoder-cn" {
			wantReadmeIDs[id] = true
		}
	}
	rowCellRE := regexp.MustCompile(`(?m)^\|\s*([^|\n]+)\|`)
	codeTickRE := regexp.MustCompile("`([a-z0-9-]+)`")
	for _, readmeRel := range []string{"README.md", "README.zh-CN.md", "README.de.md", "README.ja.md", "README.ko.md"} {
		doc := readRepoText(t, root, readmeRel, overrides)
		dStart := strings.Index(doc, "| `--agent` |")
		if dStart < 0 {
			violations = append(violations, fmt.Sprintf("%s: missing `| `--agent` |` coding-agent integration table", readmeRel))
			continue
		}
		dEnd := strings.Index(doc[dStart:], "</details>")
		if dEnd <= 0 {
			violations = append(violations, fmt.Sprintf("%s: unclosed <details> around coding-agent integration table", readmeRel))
			continue
		}
		section := doc[dStart : dStart+dEnd]
		seen := map[string]bool{}
		for _, row := range rowCellRE.FindAllStringSubmatch(section, -1) {
			for _, tick := range codeTickRE.FindAllStringSubmatch(row[1], -1) {
				if tick[1] != "--agent" {
					seen[tick[1]] = true
				}
			}
		}
		for id := range wantReadmeIDs {
			if !seen[id] {
				violations = append(violations, fmt.Sprintf("%s: coding-agent <details> table is missing `%s`", readmeRel, id))
			}
		}
	}

	return violations
}

func scanProviderSymmetricConfigs(t *testing.T, root string, overrides map[string]string) []string {
	t.Helper()
	var violations []string
	validAgents := map[string]bool{}
	for _, id := range machine.AgentNames() {
		validAgents[id] = true
	}

	// 1. Login terminal command parity across Desktop (AgentList.tsx + ipc.ts) and iOS (MachinesView.swift).
	agentListTS := readRepoText(t, root, "apps/desktop/src/renderer/src/AgentList.tsx", overrides)
	ipcTS := readRepoText(t, root, "apps/desktop/src/main/ipc.ts", overrides)
	machinesSwift := readRepoText(t, root, "apps/ios/Hermesh/Views/Links/MachinesView.swift", overrides)

	desktopLogins := map[string][2]string{} // agent -> [terminalKey, cmdText]
	if idx := strings.Index(agentListTS, "export const logins"); idx >= 0 {
		rest := agentListTS[idx:]
		if end := strings.Index(rest, "};"); end >= 0 {
			entryRE := regexp.MustCompile(`(?:"([^"]+)"|([a-z0-9_]+))\s*:\s*\{\s*key:\s*"([^"]+)"\s*,\s*text:\s*"([^"]+)"\s*\}`)
			for _, m := range entryRE.FindAllStringSubmatch(rest[:end], -1) {
				agent := m[1]
				if agent == "" {
					agent = m[2]
				}
				desktopLogins[agent] = [2]string{m[3], m[4]}
			}
		}
	}
	ipcCommands := map[string]string{}
	if idx := strings.Index(ipcTS, "const terminalCommands"); idx >= 0 {
		rest := ipcTS[idx:]
		if end := strings.Index(rest, "};"); end >= 0 {
			cmdRE := regexp.MustCompile(`([A-Za-z0-9_]+)\s*:\s*"([^"]+)"`)
			for _, m := range cmdRE.FindAllStringSubmatch(rest[:end], -1) {
				ipcCommands[m[1]] = m[2]
			}
		}
	}
	iosLogins := map[string]string{}
	if idx := strings.Index(machinesSwift, "let providerLoginCommands: [String: String] = ["); idx >= 0 {
		rest := machinesSwift[idx+len("let providerLoginCommands: [String: String] = ["):]
		if end := strings.Index(rest, "]"); end >= 0 {
			swiftPairRE := regexp.MustCompile(`"([^"]+)"\s*:\s*"([^"]+)"`)
			for _, m := range swiftPairRE.FindAllStringSubmatch(rest[:end], -1) {
				iosLogins[m[1]] = m[2]
			}
		}
	}

	for agent, pair := range desktopLogins {
		if !validAgents[agent] {
			violations = append(violations, fmt.Sprintf("apps/desktop/src/renderer/src/AgentList.tsx: unknown login agent %q", agent))
		}
		if ipcCmd, ok := ipcCommands[pair[0]]; !ok || ipcCmd != pair[1] {
			violations = append(violations, fmt.Sprintf("apps/desktop/src/main/ipc.ts: terminalCommands[%q] = %q does not match AgentList.tsx logins[%q] = %q", pair[0], ipcCmd, agent, pair[1]))
		}
		if iosCmd, ok := iosLogins[agent]; !ok || iosCmd != pair[1] {
			violations = append(violations, fmt.Sprintf("apps/ios/Hermesh/Views/Links/MachinesView.swift: providerLoginCommands[%q] = %q does not match Desktop AgentList.tsx %q", agent, iosCmd, pair[1]))
		}
	}
	for agent := range iosLogins {
		if _, ok := desktopLogins[agent]; !ok {
			violations = append(violations, fmt.Sprintf("apps/desktop/src/renderer/src/AgentList.tsx: missing login entry for %q present in iOS MachinesView.swift", agent))
		}
	}

	// 2. Domestic direct proxy bypass parity between Desktop and iOS.
	networkModelTS := readRepoText(t, root, "apps/desktop/src/renderer/src/settings/networkModel.ts", overrides)
	networkSwift := readRepoText(t, root, "apps/ios/Hermesh/Views/Links/NetworkSettingsView.swift", overrides)
	desktopDomestic, ok1 := extractStringArrayBlock(networkModelTS, "DOMESTIC_DIRECT_AGENTS")
	iosDomestic, ok2 := extractStringArrayBlock(networkSwift, "domesticDirectProviders")
	if !ok1 || !ok2 {
		violations = append(violations, "missing DOMESTIC_DIRECT_AGENTS or domesticDirectProviders declaration")
	} else {
		s1, s2 := slices.Clone(desktopDomestic), slices.Clone(iosDomestic)
		slices.Sort(s1)
		slices.Sort(s2)
		if !slices.Equal(s1, s2) {
			violations = append(violations, fmt.Sprintf("domestic direct provider mismatch: Desktop networkModel.ts has %v, iOS NetworkSettingsView.swift has %v", s1, s2))
		}
		for _, id := range s1 {
			if !validAgents[id] {
				violations = append(violations, fmt.Sprintf("DOMESTIC_DIRECT_AGENTS contains unknown provider ID %q", id))
			}
		}
	}

	// 3. Every ACP Agent.InstallDirEnv must participate in modelContext cache invalidation (models.go acpContextVars).
	modelsGo := readRepoText(t, root, "internal/runtime/acp/models.go", overrides)
	ctxVarsSet := map[string]bool{}
	if idx := strings.Index(modelsGo, "acpContextVars = []string{"); idx >= 0 {
		rest := modelsGo[idx:]
		if end := strings.IndexByte(rest, '}'); end >= 0 {
			for _, m := range quotedStringRE.FindAllStringSubmatch(rest[:end], -1) {
				ctxVarsSet[m[1]] = true
			}
		}
	}
	for _, a := range acp.Agents {
		if a.InstallDirEnv != "" && !ctxVarsSet[a.InstallDirEnv] {
			violations = append(violations, fmt.Sprintf("internal/runtime/acp/models.go: acpContextVars is missing InstallDirEnv %q declared by ACP agent %q", a.InstallDirEnv, a.Name))
		}
	}

	return violations
}

func validateFullTilePNG(label string, raw []byte) []string {
	var violations []string
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return []string{fmt.Sprintf("%s: invalid PNG: %v", label, err)}
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w != 128 || h != 128 {
		violations = append(violations, fmt.Sprintf("%s: PNG dimensions are %dx%d, want 128x128 full-tile icon", label, w, h))
	}
	transparent := 0
	total := w * h
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			_, _, _, a := img.At(x, y).RGBA()
			if a < 4096 { // alpha < 16/255
				transparent++
			}
		}
	}
	if total > 0 {
		ratio := float64(transparent) / float64(total)
		if ratio > 0.12 {
			violations = append(violations, fmt.Sprintf(
				"%s: transparent pixel ratio is %.1f%% (> 12.0%% max for pre-tiled raster icons); bake an opaque tile into the 128x128 PNG or move the bare vector glyph to agent-logo-data.ts so OS notifications and AgentTile borders render cleanly",
				label, ratio*100,
			))
		}
	}
	return violations
}

func scanProviderBrandAssets(t *testing.T, root string, overrides map[string]string, pngOverrides map[string][]byte) []string {
	t.Helper()
	var violations []string
	wantIDs := machine.AgentNames()

	logoImagesTS := readRepoText(t, root, "packages/ui/src/agent-logo-images.ts", overrides)
	logoDataTS := readRepoText(t, root, "packages/ui/src/agent-logo-data.ts", overrides)
	logoTSX := readRepoText(t, root, "packages/ui/src/agent-logo.tsx", overrides)
	componentsSwift := readRepoText(t, root, "apps/ios/Hermesh/Views/Components/Components.swift", overrides)

	webImages := map[string][]byte{}
	imgEntryRE := regexp.MustCompile(`(?m)^\s*(?:"([a-z0-9-]+)"|([a-z0-9-]+))\s*:\s*(?:"data:image/png;base64,([^"]+)"|([a-z0-9_]+))`)
	imgAliases := map[string]string{}
	for _, m := range imgEntryRE.FindAllStringSubmatch(logoImagesTS, -1) {
		key := m[1]
		if key == "" {
			key = m[2]
		}
		if m[4] != "" {
			imgAliases[key] = m[4]
			continue
		}
		raw, err := base64.StdEncoding.DecodeString(m[3])
		if err != nil {
			violations = append(violations, fmt.Sprintf("packages/ui/src/agent-logo-images.ts (%s): invalid base64: %v", key, err))
			continue
		}
		webImages[key] = raw
	}
	postAssignRE := regexp.MustCompile(`agentLogoImages\["([a-z0-9-]+)"\]\s*=\s*agentLogoImages\.([a-z0-9_]+)`)
	for _, m := range postAssignRE.FindAllStringSubmatch(logoImagesTS, -1) {
		imgAliases[m[1]] = m[2]
	}
	for alias, target := range imgAliases {
		if raw, ok := webImages[target]; ok {
			webImages[alias] = raw
		}
	}
	for k, v := range pngOverrides {
		if after, ok := strings.CutPrefix(k, "web:"); ok {
			webImages[after] = v
		}
	}

	webVectors := map[string]bool{}
	vecEntryRE := regexp.MustCompile(`(?m)^\s*(?:"([a-z0-9-]+)"|([a-z0-9_]+))\s*:\s*\{\s*"?viewBox"?:`)
	for _, m := range vecEntryRE.FindAllStringSubmatch(logoDataTS, -1) {
		k := m[1]
		if k == "" {
			k = m[2]
		}
		webVectors[k] = true
	}

	iosKnown, ok := extractStringArrayBlock(componentsSwift, "let known =")
	if !ok {
		violations = append(violations, "apps/ios/Hermesh/Views/Components/Components.swift: missing `let known =` in AgentLogo.asset")
	}
	iosKnownSet := map[string]bool{}
	for _, k := range iosKnown {
		iosKnownSet[k] = true
	}

	for _, id := range wantIDs {
		_, hasImg := webImages[id]
		hasVec := webVectors[id]
		if !hasImg && !hasVec {
			violations = append(violations, fmt.Sprintf("packages/ui: coding agent %q has neither an entry in agent-logo-images.ts nor a vector in agent-logo-data.ts", id))
		}
		iosAsset := id
		if id == "qoder-cn" {
			iosAsset = "qoder"
		} else if !iosKnownSet[id] {
			violations = append(violations, fmt.Sprintf("apps/ios/Hermesh/Views/Components/Components.swift: AgentLogo.asset `known` list is missing %q", id))
			continue
		}
		imgSetDir := filepath.Join(root, "apps/ios/Hermesh/Assets.xcassets/Logos", iosAsset+".imageset")
		contentsRaw, err := os.ReadFile(filepath.Join(imgSetDir, "Contents.json"))
		if err != nil {
			violations = append(violations, fmt.Sprintf("apps/ios/Hermesh/Assets.xcassets/Logos/%s.imageset/Contents.json: missing (%v)", iosAsset, err))
			continue
		}
		var contents struct {
			Images []struct {
				Filename string `json:"filename"`
			} `json:"images"`
		}
		if err := json.Unmarshal(contentsRaw, &contents); err != nil || len(contents.Images) == 0 || contents.Images[0].Filename == "" {
			violations = append(violations, fmt.Sprintf("apps/ios/Hermesh/Assets.xcassets/Logos/%s.imageset/Contents.json: missing image filename", iosAsset))
			continue
		}
		assetPath := filepath.Join(imgSetDir, contents.Images[0].Filename)
		if _, err := os.Stat(assetPath); err != nil {
			violations = append(violations, fmt.Sprintf("apps/ios/Hermesh/Assets.xcassets/Logos/%s.imageset/%s: file missing", iosAsset, contents.Images[0].Filename))
		}
	}

	for name, raw := range webImages {
		violations = append(violations, validateFullTilePNG("packages/ui/src/agent-logo-images.ts["+name+"]", raw)...)
	}

	logosDir := filepath.Join(root, "apps/ios/Hermesh/Assets.xcassets/Logos")
	entries, _ := os.ReadDir(logosDir)
	for _, ent := range entries {
		if !ent.IsDir() || !strings.HasSuffix(ent.Name(), ".imageset") {
			continue
		}
		key := strings.TrimSuffix(ent.Name(), ".imageset")
		pngPath := filepath.Join(logosDir, ent.Name(), key+".png")
		raw, err := os.ReadFile(pngPath)
		if ov, ok := pngOverrides["ios:"+key]; ok {
			raw, err = ov, nil
		}
		if err != nil {
			continue // SVG imageset
		}
		relLabel := fmt.Sprintf("apps/ios/Hermesh/Assets.xcassets/Logos/%s/%s.png", ent.Name(), key)
		violations = append(violations, validateFullTilePNG(relLabel, raw)...)
		if webRaw, ok := webImages[key]; ok && !bytes.Equal(webRaw, raw) {
			violations = append(violations, fmt.Sprintf("%s differs from packages/ui/src/agent-logo-images.ts[%s]; keep raster brand tiles byte-identical across Desktop and iOS", relLabel, key))
		}
	}

	// Ban per-agent background/corner workarounds in AgentLogo components.
	for _, id := range wantIDs {
		if strings.Contains(logoTSX, `"`+id+`"`) || strings.Contains(logoTSX, `'`+id+`'`) {
			violations = append(violations, fmt.Sprintf("packages/ui/src/agent-logo.tsx: contains per-agent special case for %q; encode tile styling in the icon asset or vector table instead", id))
		}
	}
	if structIdx := strings.Index(componentsSwift, "struct AgentLogo: View"); structIdx >= 0 {
		afterStruct := componentsSwift[structIdx:]
		if bodyIdx := strings.Index(afterStruct, "var body: some View"); bodyIdx >= 0 {
			afterBody := afterStruct[bodyIdx:]
			endIdx := strings.Index(afterBody, "@ViewBuilder private func orbit")
			if endIdx < 0 {
				endIdx = len(afterBody)
			}
			swiftLogoBody := afterBody[:endIdx]
			for _, id := range wantIDs {
				if strings.Contains(swiftLogoBody, `"`+id+`"`) {
					violations = append(violations, fmt.Sprintf("apps/ios/Hermesh/Views/Components/Components.swift (AgentLogo.body): contains per-agent render workaround for %q; fix the imageset asset instead", id))
				}
			}
		}
	}

	return violations
}

func scanProviderApprovalInvariants(t *testing.T, root string, overrides map[string]string) []string {
	t.Helper()
	var violations []string

	driverGo := readRepoText(t, root, "internal/runtime/driver.go", overrides)
	engineGo := readRepoText(t, root, "internal/kernel/engine.go", overrides)
	requestTSX := readRepoText(t, root, "apps/desktop/src/renderer/src/session/Request.tsx", overrides)
	requestSwift := readRepoText(t, root, "apps/ios/Hermesh/Views/Session/SessionRequestPanel.swift", overrides)

	// Map Go approval category constants (e.g. runtime.QwenPawApprovalCategory -> "qwenpaw").
	constValues := map[string]string{}
	constRE := regexp.MustCompile(`const\s+([A-Za-z0-9_]+ApprovalCategory)\s*=\s*"([^"]+)"`)
	for _, m := range constRE.FindAllStringSubmatch(driverGo, -1) {
		constValues["runtime."+m[1]] = m[2]
	}

	// Find every ToolCategory rejected for ACCEPT_FOR_SESSION in engine.go.
	oneTimeCategories := map[string]bool{}
	catCheckRE := regexp.MustCompile(`GetToolCategory\(\)\s*==\s*(?:"([^"]+)"|(runtime\.[A-Za-z0-9_]+))`)
	for _, m := range catCheckRE.FindAllStringSubmatch(engineGo, -1) {
		cat := m[1]
		if cat == "" {
			cat = constValues[m[2]]
		}
		if cat != "" {
			oneTimeCategories[cat] = true
		}
	}

	for cat := range oneTimeCategories {
		if !strings.Contains(requestTSX, fmt.Sprintf(`toolCategory === %q`, cat)) &&
			!strings.Contains(requestTSX, fmt.Sprintf(`toolCategory !== %q`, cat)) {
			violations = append(violations, fmt.Sprintf("apps/desktop/src/renderer/src/session/Request.tsx: one-time ToolCategory %q must hide session-wide approve button", cat))
		}
		if !strings.Contains(requestSwift, fmt.Sprintf(`toolCategory != %q`, cat)) &&
			!strings.Contains(requestSwift, fmt.Sprintf(`toolCategory == %q`, cat)) {
			violations = append(violations, fmt.Sprintf("apps/ios/Hermesh/Views/Session/SessionRequestPanel.swift: one-time ToolCategory %q must disable always-allow and full-access scopes", cat))
		}
		// Ensure footerBar in SessionRequestPanel.swift also gates modePillButton (whose Full Access flow sends .acceptForSession).
		if fbIdx := strings.Index(requestSwift, "private var footerBar"); fbIdx >= 0 {
			fbRest := requestSwift[fbIdx:]
			if end := strings.Index(fbRest, "private func denyButton"); end > 0 {
				fbBody := fbRest[:end]
				if strings.Contains(fbBody, "modePillButton") &&
					!strings.Contains(fbBody, "allowsModeSwitch") &&
					!strings.Contains(fbBody, "canSwitchMode") &&
					!strings.Contains(fbBody, cat) {
					violations = append(violations, fmt.Sprintf("apps/ios/Hermesh/Views/Session/SessionRequestPanel.swift (footerBar): modePillButton must be hidden for one-time ToolCategory %q because enableFullAccessAndApprove sends .acceptForSession", cat))
				}
			}
		}
	}

	// Check ACP flavors whose permission handler uses Delegated: true without forwarding RuntimeMode in SetModes.
	acpDrv := acp.NewDriver("")
	acpSetModes := readRepoText(t, root, "internal/runtime/acp/acp.go", overrides)
	forwardsRuntimeMode := !strings.Contains(acpSetModes, "SetModes(ctx context.Context, _ identityv1.RuntimeMode")
	for _, a := range acp.Agents {
		flavorFile := filepath.Join(root, "internal/runtime/acp", a.Name+".go")
		raw, err := os.ReadFile(flavorFile)
		if ov, ok := overrides["internal/runtime/acp/"+a.Name+".go"]; ok {
			raw, err = []byte(ov), nil
		}
		if err != nil {
			continue
		}
		if strings.Contains(string(raw), "Delegated:") && strings.Contains(string(raw), "true") && !forwardsRuntimeMode {
			caps := acpDrv.Capabilities(a.Name)
			want := []identityv1.RuntimeMode{identityv1.RuntimeMode_RUNTIME_MODE_SUPERVISED}
			if !slices.Equal(caps.GetSupportedRuntimeModes(), want) {
				violations = append(violations, fmt.Sprintf(
					"internal/runtime/acp/acp.go: Capabilities(%q).SupportedRuntimeModes advertises %v, but %s.go uses Delegated: true and SetModes ignores RuntimeMode; advertise only [RUNTIME_MODE_SUPERVISED]",
					a.Name, caps.GetSupportedRuntimeModes(), a.Name,
				))
			}
		}
	}

	_ = maps.Clone(constValues)
	return violations
}

func TestProviderOnboardingConsensus(t *testing.T) {
	root := repoRoot(t)

	for _, v := range scanProviderRegistryParity(t, root, nil) {
		t.Error(v)
	}
	for _, v := range scanProviderSymmetricConfigs(t, root, nil) {
		t.Error(v)
	}
	for _, v := range scanProviderBrandAssets(t, root, nil, nil) {
		t.Error(v)
	}
	for _, v := range scanProviderApprovalInvariants(t, root, nil) {
		t.Error(v)
	}
}

func makeSyntheticPNG(t *testing.T, w, h int, alpha uint8) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, color.NRGBA{R: 64, G: 128, B: 255, A: alpha})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestProviderOnboardingLintFaultInjection(t *testing.T) {
	root := repoRoot(t)

	// 1. Registry parity catches missing presenceCanonicalOrder, missing agentTitle, and missing README row.
	composer := readRepoText(t, root, "packages/HermeshKit/Sources/HermeshSessions/ThreadComposer.swift", nil)
	vs := scanProviderRegistryParity(t, root, map[string]string{
		"packages/HermeshKit/Sources/HermeshSessions/ThreadComposer.swift": strings.Replace(composer, `"qwenpaw", `, "", 1),
	})
	if !slices.ContainsFunc(vs, func(s string) bool { return strings.Contains(s, "ThreadComposer.swift") }) {
		t.Fatalf("expected ThreadComposer parity violation, got %v", vs)
	}

	previewGo := readRepoText(t, root, "internal/preview/preview.go", nil)
	vs = scanProviderRegistryParity(t, root, map[string]string{
		"internal/preview/preview.go": strings.Replace(previewGo, `case "qwenpaw":`, `case "dropped_agent":`, 1),
	})
	if !slices.ContainsFunc(vs, func(s string) bool { return strings.Contains(s, "internal/preview/preview.go") }) {
		t.Fatalf("expected preview.go agentTitle violation, got %v", vs)
	}

	readmeKO := readRepoText(t, root, "README.ko.md", nil)
	vs = scanProviderRegistryParity(t, root, map[string]string{
		"README.ko.md": strings.Replace(readmeKO, "| `qwenpaw` |", "| `dropped` |", 1),
	})
	if !slices.ContainsFunc(vs, func(s string) bool { return strings.Contains(s, "README.ko.md") }) {
		t.Fatalf("expected README.ko.md table violation, got %v", vs)
	}

	// 2. Symmetric configs catch Desktop/iOS login command drift and domestic direct proxy drift.
	machinesSwift := readRepoText(t, root, "apps/ios/Hermesh/Views/Links/MachinesView.swift", nil)
	vs = scanProviderSymmetricConfigs(t, root, map[string]string{
		"apps/ios/Hermesh/Views/Links/MachinesView.swift": strings.Replace(machinesSwift, `"qwenpaw": "qwenpaw models config"`, `"qwenpaw": "qwenpaw wrong"`, 1),
	})
	if !slices.ContainsFunc(vs, func(s string) bool { return strings.Contains(s, "providerLoginCommands") }) {
		t.Fatalf("expected providerLoginCommands drift violation, got %v", vs)
	}

	netSwift := readRepoText(t, root, "apps/ios/Hermesh/Views/Links/NetworkSettingsView.swift", nil)
	vs = scanProviderSymmetricConfigs(t, root, map[string]string{
		"apps/ios/Hermesh/Views/Links/NetworkSettingsView.swift": strings.Replace(netSwift, `"qwenpaw", `, "", 1),
	})
	if !slices.ContainsFunc(vs, func(s string) bool { return strings.Contains(s, "domestic direct provider mismatch") }) {
		t.Fatalf("expected domesticDirectProviders drift violation, got %v", vs)
	}

	// 3. Brand asset scanner catches non-128x128 / transparent PNGs, Desktop/iOS divergence, and AgentLogo hacks.
	badPNG := makeSyntheticPNG(t, 256, 256, 0)
	vs = scanProviderBrandAssets(t, root, nil, map[string][]byte{"web:qwenpaw": badPNG})
	var sawDim, sawAlpha, sawDiff bool
	for _, v := range vs {
		sawDim = sawDim || strings.Contains(v, "256x256")
		sawAlpha = sawAlpha || strings.Contains(v, "transparent pixel ratio")
		sawDiff = sawDiff || strings.Contains(v, "differs from packages/ui/src/agent-logo-images.ts")
	}
	if !sawDim || !sawAlpha || !sawDiff {
		t.Fatalf("expected dimension, transparency, and Desktop/iOS diff violations, got %v", vs)
	}

	logoTSX := readRepoText(t, root, "packages/ui/src/agent-logo.tsx", nil)
	vs = scanProviderBrandAssets(t, root, map[string]string{
		"packages/ui/src/agent-logo.tsx": logoTSX + "\n// \"qwenpaw\" special case\n",
	}, nil)
	if !slices.ContainsFunc(vs, func(s string) bool { return strings.Contains(s, "agent-logo.tsx") }) {
		t.Fatalf("expected agent-logo.tsx special-case violation, got %v", vs)
	}

	// 4. Approval invariants catch missing iOS footerBar modePillButton gating for one-time ToolCategory.
	reqSwift := readRepoText(t, root, "apps/ios/Hermesh/Views/Session/SessionRequestPanel.swift", nil)
	brokenFooter := strings.Replace(reqSwift, "if !allowsModeSwitch {\n            denyButton(fullWidth: true)\n        } else ", "", 1)
	vs = scanProviderApprovalInvariants(t, root, map[string]string{
		"apps/ios/Hermesh/Views/Session/SessionRequestPanel.swift": brokenFooter,
	})
	if !slices.ContainsFunc(vs, func(s string) bool { return strings.Contains(s, "footerBar") }) {
		t.Fatalf("expected SessionRequestPanel footerBar violation, got %v", vs)
	}
}
