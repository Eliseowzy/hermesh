package mcpgw

import (
	"context"
	"crypto/hmac"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/hermeshai/hermesh/pkg/identity"
)

// The consent page: who asks and what for, Connect or Cancel; then what
// is left to do (approve on a trusted device, set Hermesh up), and on to the app.
// It always lets the connection be made: approval may come later.

// authorization returns the browser's authorization, checking that this
// browser started it.
func (g *Gateway) authorization(r *http.Request, id string) (*Authorization, string) {
	if id == "" {
		return nil, "missing"
	}
	if ck, err := r.Cookie(g.authzCookie()); err != nil || ck.Value != id {
		return nil, "browser"
	}
	a, err := g.db.GetAuthorization(r.Context(), hashSecret("authz", id))
	if err != nil || a == nil || g.cfg.Now().After(a.ExpiresAt) {
		return nil, "expired"
	}
	return a, ""
}

type consentData struct {
	T            map[string]string
	Lang         string
	ID           string
	CSRF         string
	App          string
	AppHost      string
	Verified     bool
	RedirectHost string
	LoopbackOnly bool
	Account      string
	Server       string
	OwnerReady   bool
	// MCPOff: the owner has MCP connections turned off (docs/connect-methods.md).
	MCPOff bool
	// Progress: after Connect.
	Progress    bool
	State       string
	Code        string
	SetupURL    string
	ContinueURL string
	Message     string
}

func (g *Gateway) handleConsentPage(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	a, why := g.authorization(r, id)
	if a == nil {
		g.errorPage(w, r, http.StatusBadRequest, map[string]string{
			"missing": "This page needs the link the app opened.",
			"browser": "Open the connection from the app again, in this browser.",
			"expired": "This connection request has expired. Connect from the app again.",
		}[why])
		return
	}
	acct, ok := g.cfg.Accounts.Browser(r)
	if !ok {
		http.Redirect(w, r, g.cfg.Accounts.SignInURL("/oauth/consent?id="+url.QueryEscape(id)), http.StatusFound)
		return
	}
	if a.AccountID != "" && a.AccountID != acct.ID {
		g.errorPage(w, r, http.StatusForbidden, "This connection request belongs to another account. Connect from the app again.")
		return
	}
	ctx := r.Context()
	c, err := g.client(ctx, a.ClientID)
	if err != nil || c == nil {
		g.errorPage(w, r, http.StatusBadRequest, "The app could not be identified. Connect from the app again.")
		return
	}
	d := g.pageData(r, id, c, a, acct)
	if a.ConnectionID != "" {
		conn, err := g.advance(ctx, a.ConnectionID)
		if err != nil || conn == nil {
			g.errorPage(w, r, http.StatusInternalServerError, "Something went wrong. Connect from the app again.")
			return
		}
		st := g.status(conn)
		d.Progress, d.State, d.Code, d.Message = true, conn.State, conn.PairingCode, st.Next
		d.ContinueURL = "/oauth/consent/continue?id=" + url.QueryEscape(id)
	}
	g.render(w, consentPage, d)
}

func (g *Gateway) pageData(r *http.Request, id string, c *Client, a *Authorization, acct Account) consentData {
	lang, t := strings_(r)
	t = withDevice(t, g.device(acct.OwnerID, lang))
	d := consentData{T: t, Lang: lang, ID: id, CSRF: g.csrfToken(id), App: c.Name, Verified: c.Verified, LoopbackOnly: c.loopbackOnly(),
		Account: acct.Hint, Server: g.issuer.Host, OwnerReady: acct.OwnerID != "", SetupURL: g.cfg.SetupURL,
		MCPOff: acct.OwnerID != "" && g.cfg.Relay.CustodialDenied(acct.OwnerID)}
	if u, err := url.Parse(c.ID); err == nil && c.Source == "cimd" {
		d.AppHost = u.Hostname()
	}
	if u, err := url.Parse(a.RedirectURI); err == nil {
		d.RedirectHost = u.Host
	}
	return d
}

// handleConsentAction answers Connect, Cancel and Finish later.
func (g *Gateway) handleConsentAction(w http.ResponseWriter, r *http.Request) {
	// Browsers send "null" for a form on a page with no referrer (this one):
	// the CSRF token and the browser-bound id are what protect the form.
	if o := r.Header.Get("Origin"); o != "" && o != "null" && o != g.issuer.Scheme+"://"+g.issuer.Host {
		g.errorPage(w, r, http.StatusForbidden, "This request came from another site.")
		return
	}
	if err := r.ParseForm(); err != nil {
		g.errorPage(w, r, http.StatusBadRequest, "Bad request.")
		return
	}
	id := r.PostForm.Get("id")
	a, _ := g.authorization(r, id)
	if a == nil || !hmacEqual(r.PostForm.Get("csrf"), g.csrfToken(id)) {
		g.errorPage(w, r, http.StatusBadRequest, "This connection request has expired. Connect from the app again.")
		return
	}
	acct, ok := g.cfg.Accounts.Browser(r)
	if !ok || a.AccountID != "" && a.AccountID != acct.ID {
		g.errorPage(w, r, http.StatusForbidden, "Sign in again, then connect from the app again.")
		return
	}
	ctx := r.Context()
	switch r.PostForm.Get("action") {
	case "cancel":
		g.consume(ctx, a)
		redirectWith(w, r, a.RedirectURI, url.Values{"error": {"access_denied"}, "error_description": {"The user denied the request"},
			"state": {a.State}, "iss": {g.issuer.String()}})
		return
	case "connect":
		if a.ConnectionID == "" {
			c, err := g.client(ctx, a.ClientID)
			if err != nil || c == nil {
				g.errorPage(w, r, http.StatusBadRequest, "The app could not be identified. Connect from the app again.")
				return
			}
			conn, err := g.createConnection(ctx, a, acct, c, r.UserAgent())
			if err == errTooMany {
				g.errorPage(w, r, http.StatusConflict, "You have connected as many apps as Hermesh allows. Disconnect one in Hermesh, then connect again.")
				return
			}
			if err != nil {
				g.log.Error("mcp: create connection", "err", err)
				g.errorPage(w, r, http.StatusInternalServerError, "Something went wrong. Connect from the app again.")
				return
			}
			a.AccountID, a.ConnectionID = acct.ID, conn.ID
			if err := g.db.PutAuthorization(ctx, a); err != nil {
				g.errorPage(w, r, http.StatusInternalServerError, "Something went wrong. Connect from the app again.")
				return
			}
		}
	}
	http.Redirect(w, r, "/oauth/consent?id="+url.QueryEscape(id), http.StatusSeeOther)
}

// handleConsentStatus is what the page polls while it waits for the Mac.
func (g *Gateway) handleConsentStatus(w http.ResponseWriter, r *http.Request) {
	a, _ := g.authorization(r, r.URL.Query().Get("id"))
	if a == nil || a.ConnectionID == "" {
		writeJSON(w, http.StatusNotFound, map[string]string{"state": ""})
		return
	}
	c, err := g.advance(r.Context(), a.ConnectionID)
	if err != nil || c == nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"state": ""})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"state": c.State, "code": c.PairingCode})
}

// handleConsentContinue sends the browser back to the app with a code.
func (g *Gateway) handleConsentContinue(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	a, _ := g.authorization(r, r.URL.Query().Get("id"))
	if a == nil || a.ConnectionID == "" {
		g.errorPage(w, r, http.StatusBadRequest, "This connection request has expired. Connect from the app again.")
		return
	}
	if acct, ok := g.cfg.Accounts.Browser(r); !ok || acct.ID != a.AccountID {
		g.errorPage(w, r, http.StatusForbidden, "Sign in again, then connect from the app again.")
		return
	}
	code := randomToken(32)
	now := g.cfg.Now()
	if err := g.db.PutCode(ctx, &Code{Hash: hashSecret("code", code), ConnectionID: a.ConnectionID, ClientID: a.ClientID, RedirectURI: a.RedirectURI,
		CodeChallenge: a.CodeChallenge, Resource: a.Resource, ExpiresAt: now.Add(codeTTL)}); err != nil {
		g.errorPage(w, r, http.StatusInternalServerError, "Something went wrong. Connect from the app again.")
		return
	}
	g.consume(ctx, a)
	http.SetCookie(w, &http.Cookie{Name: g.authzCookie(), Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: g.secureCookies()})
	redirectWith(w, r, a.RedirectURI, url.Values{"code": {code}, "state": {a.State}, "iss": {g.issuer.String()}})
}

// consume ends an authorization: it gives one code, or one refusal.
func (g *Gateway) consume(ctx context.Context, a *Authorization) {
	a.ExpiresAt = g.cfg.Now().Add(-time.Second)
	g.db.PutAuthorization(ctx, a)
}

func hmacEqual(a, b string) bool { return a != "" && hmac.Equal([]byte(a), []byte(b)) }

// errorPage shows a problem in the browser; it never redirects.
func (g *Gateway) errorPage(w http.ResponseWriter, r *http.Request, status int, msg string) {
	lang, t := strings_(r)
	switch lang {
	case "zh":
		if zh, ok := zhErrors[msg]; ok {
			msg = zh
		}
	case "ja":
		if ja, ok := jaErrors[msg]; ok {
			msg = ja
		}
	case "ko":
		if ko, ok := koErrors[msg]; ok {
			msg = ko
		}
	case "de":
		if de, ok := deErrors[msg]; ok {
			msg = de
		}
	}
	w.WriteHeader(status)
	g.render(w, errorPageTmpl, consentData{T: t, Lang: lang, Message: msg})
}

func (g *Gateway) render(w http.ResponseWriter, t *template.Template, d consentData) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; connect-src 'self'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
	if err := t.Execute(w, d); err != nil {
		g.log.Warn("mcp: render", "err", err)
	}
}

// strings_ picks the page's language from Accept-Language.
func strings_(r *http.Request) (string, map[string]string) {
	for _, part := range strings.Split(r.Header.Get("Accept-Language"), ",") {
		tag := strings.ToLower(strings.TrimSpace(strings.SplitN(part, ";", 2)[0]))
		switch {
		case strings.HasPrefix(tag, "zh"):
			return "zh", zhText
		case strings.HasPrefix(tag, "ja"):
			return "ja", jaText
		case strings.HasPrefix(tag, "ko"):
			return "ko", koText
		case strings.HasPrefix(tag, "de"):
			return "de", deText
		case strings.HasPrefix(tag, "en"):
			return "en", enText
		}
	}
	return "en", enText
}

// withDevice is t with {device} named: where the owner approves.
func withDevice(t map[string]string, device string) map[string]string {
	out := make(map[string]string, len(t))
	for k, v := range t {
		out[k] = strings.ReplaceAll(v, "{device}", device)
	}
	return out
}

// device names the owner's trusted devices by their platforms in the root
// chain: "your iPhone", "your Mac", "your Android phone", or two of them, in
// the page's language.
func (g *Gateway) device(ownerID, lang string) string {
	var platforms []string
	if ownerID != "" {
		if rc, err := g.cfg.Relay.RootChain(ownerID); err == nil && rc != nil {
			tr := identity.NewTrust(ownerID)
			if _, err := tr.AcceptRootChain(rc); err == nil {
				for _, k := range tr.Root().RootKeys {
					platforms = append(platforms, k.Platform)
				}
			}
		}
	}
	return deviceName(platforms, lang)
}

// deviceName names trusted devices by their platforms, as device does.
func deviceName(platforms []string, lang string) string {
	ios, android, harmony, mac, win, linux := false, false, false, false, false, false
	for _, p := range platforms {
		switch p {
		case "ios":
			ios = true
		case "android":
			android = true
		case "harmonyos":
			harmony = true
		case "macos", "":
			mac = true
		case "windows":
			win = true
		case "linux":
			linux = true
		default:
			ios, mac = true, true
		}
	}
	var names []string
	if ios {
		names = append(names, "iPhone")
	}
	if android {
		switch lang {
		case "zh":
			names = append(names, "Android 手机")
		case "ja":
			names = append(names, "Android スマートフォン")
		case "ko":
			names = append(names, "Android 휴대폰")
		case "de":
			names = append(names, "Android-Handy")
		default:
			names = append(names, "Android phone")
		}
	}
	if harmony {
		switch lang {
		case "zh":
			names = append(names, "鸿蒙手机")
		case "ja":
			names = append(names, "HarmonyOS スマートフォン")
		case "ko":
			names = append(names, "HarmonyOS 휴대폰")
		case "de":
			names = append(names, "HarmonyOS-Handy")
		default:
			names = append(names, "HarmonyOS phone")
		}
	}
	if mac {
		names = append(names, "Mac")
	}
	if win {
		switch lang {
		case "zh":
			names = append(names, "Windows 电脑")
		case "de":
			names = append(names, "Windows-PC")
		default:
			names = append(names, "Windows PC")
		}
	}
	if linux {
		switch lang {
		case "zh":
			names = append(names, "Linux 电脑")
		case "ja":
			names = append(names, "Linux コンピュータ")
		case "ko":
			names = append(names, "Linux 컴퓨터")
		case "de":
			names = append(names, "Linux-Computer")
		default:
			names = append(names, "Linux computer")
		}
	}
	if len(names) == 0 {
		switch lang {
		case "zh":
			return "可信设备"
		case "ja":
			return "信頼済みデバイス"
		case "ko":
			return "신뢰할 수 있는 기기"
		case "de":
			return "deinem vertrauenswürdigen Gerät"
		default:
			return "your trusted device"
		}
	}
	switch lang {
	case "zh":
		if len(names) > 2 {
			return "可信设备"
		}
		return strings.Join(names, " 或 ")
	case "ja":
		if len(names) > 2 {
			return "信頼済みデバイス"
		}
		return strings.Join(names, " または ")
	case "ko":
		if len(names) > 2 {
			return "신뢰할 수 있는 기기"
		}
		return strings.Join(names, " 또는 ")
	case "de":
		if len(names) > 2 {
			return "deinem vertrauenswürdigen Gerät"
		}
		if len(names) == 1 {
			return "deinem " + names[0]
		}
		return "deinem " + names[0] + " oder " + names[1]
	default:
		if len(names) > 2 {
			return "your trusted device"
		}
		if len(names) == 1 {
			return "your " + names[0]
		}
		return "your " + names[0] + " or " + names[1]
	}
}

var enText = map[string]string{
	"title":         "Connect %s to Hermesh",
	"verified":      "Verified app",
	"unverified":    "Hermesh could not verify this app. Connect only if you just started this from %s.",
	"returns":       "It will return to %s.",
	"loopback":      "This app returns to a program on your computer. Any program there could claim to be this app: connect only if you just started this yourself.",
	"account":       "Account",
	"server":        "Server",
	"can":           "Once you approve it on {device}, it can:",
	"can1":          "See your machines, projects and tasks.",
	"can2":          "Start Claude Code or Codex tasks and talk to them. Those agents run with full permissions in the projects you choose.",
	"custodian":     "%s holds this connection's key: it can act as the app within what you approve, and sees the tasks the app reaches. To keep that on your own computers, run your own Hermesh server.",
	"nextApprove":   "Next, you approve it in Hermesh on {device}.",
	"nextMCPOff":    "MCP connections are turned off for your Hermesh. Next, turn them on in Hermesh on {device}, under Settings › Access, then approve it there.",
	"mcpOffBody":    "MCP connections are turned off for your Hermesh. Turn them on in Hermesh on {device}, under Settings › Access, then approve %s there. The app starts working then; there is no need to reconnect.",
	"nextSetup":     "Hermesh isn't set up yet. You can connect now and approve the app once you set up Hermesh on your iPhone or Mac.",
	"connect":       "Connect",
	"cancel":        "Cancel",
	"approveTitle":  "Approve on {device}",
	"approveBody":   "Hermesh on {device} is asking you to approve %s. Approve it there.",
	"waiting":       "Waiting for {device}…",
	"later":         "Finish later",
	"connected":     "Connected",
	"connectedBody": "%s can now use Hermesh.",
	"oneMore":       "Connected. One more step",
	"setupBody":     "Install Hermesh on your iPhone or Mac, set it up with this account, and approve %s when it asks. The app starts working then; there is no need to reconnect.",
	"download":      "Get Hermesh",
	"offlineBody":   "Approve %s in Hermesh on {device} the next time it is open. The app starts working then; there is no need to reconnect.",
	"continue":      "Continue to %s",
	"ended":         "This connection has ended",
	"errorTitle":    "Can't connect",
}

var zhText = map[string]string{
	"title":         "将 %s 连接到 Hermesh",
	"verified":      "已验证的应用",
	"unverified":    "Hermesh 无法验证这个应用。只有在你刚刚从 %s 发起连接时才继续。",
	"returns":       "完成后将返回 %s。",
	"loopback":      "这个应用会返回到你电脑上的某个程序，那里的任何程序都可能冒充它：只有在你刚刚亲自发起时才继续。",
	"account":       "账号",
	"server":        "服务器",
	"can":           "你在 {device} 上批准后，它可以：",
	"can1":          "查看你的环境、项目和任务。",
	"can2":          "启动 Claude Code 或 Codex 任务并与之对话。这些 agent 会在你选择的项目里以完全权限运行。",
	"custodian":     "%s 保管这个连接的密钥：它可以在你批准的范围内代表该应用操作，并能看到该应用触及的任务。若希望这些只留在你自己的电脑上，请使用自己的 Hermesh 服务器。",
	"nextApprove":   "下一步，在 {device} 上的 Hermesh 里批准。",
	"nextMCPOff":    "你的 Hermesh 没有开启 MCP 连接。下一步，在 {device} 上的 Hermesh 里打开 设置 › 授权 开启它，再在那里批准。",
	"mcpOffBody":    "你的 Hermesh 没有开启 MCP 连接。在 {device} 上的 Hermesh 里打开 设置 › 授权 开启它，再在那里批准 %s。之后应用即可使用，无需重新连接。",
	"nextSetup":     "你还没有设置 Hermesh。现在可以先连接，在 iPhone 或 Mac 上设置好 Hermesh 后再批准这个应用。",
	"connect":       "连接",
	"cancel":        "取消",
	"approveTitle":  "在 {device} 上批准",
	"approveBody":   "你 {device} 上的 Hermesh 正在请求你批准 %s，在那里批准即可。",
	"waiting":       "正在等待你的 {device}…",
	"later":         "稍后完成",
	"connected":     "已连接",
	"connectedBody": "%s 现在可以使用 Hermesh 了。",
	"oneMore":       "已连接，还差一步",
	"setupBody":     "在 iPhone 或 Mac 上安装 Hermesh，用这个账号完成设置，并在它询问时批准 %s。之后应用即可使用，无需重新连接。",
	"download":      "获取 Hermesh",
	"offlineBody":   "下次打开 {device} 上的 Hermesh 时批准 %s。之后应用即可使用，无需重新连接。",
	"continue":      "继续前往 %s",
	"ended":         "这个连接已结束",
	"errorTitle":    "无法连接",
}

var zhErrors = map[string]string{
	"This page needs the link the app opened.":                                                          "这个页面需要从应用打开的链接进入。",
	"Open the connection from the app again, in this browser.":                                          "请在这个浏览器里，从应用重新发起连接。",
	"This connection request has expired. Connect from the app again.":                                  "这个连接请求已过期，请从应用重新连接。",
	"This connection request belongs to another account. Connect from the app again.":                   "这个连接请求属于另一个账号，请从应用重新连接。",
	"The app could not be identified. Connect from the app again.":                                      "无法识别这个应用，请从应用重新连接。",
	"Something went wrong. Connect from the app again.":                                                 "出了点问题，请从应用重新连接。",
	"This request came from another site.":                                                              "这个请求来自其他网站。",
	"Sign in again, then connect from the app again.":                                                   "请重新登录，然后从应用重新连接。",
	"You have connected as many apps as Hermesh allows. Disconnect one in Hermesh, then connect again.": "已连接的应用数量已达上限。请先在 Hermesh 中断开一个，再重新连接。",
	"The app's request is missing client_id or redirect_uri.":                                           "应用的请求缺少 client_id 或 redirect_uri。",
	"The app is not registered here. Remove the connection in the app and add it again.":                "这个应用没有在此注册。请在应用里移除这个连接后重新添加。",
	"The app asked to return to an address it did not register.":                                        "应用要求返回到一个它没有登记的地址。",
	"Something went wrong. Try connecting again.":                                                       "出了点问题，请重新连接。",
}

var deText = map[string]string{
	"title":         "%s mit Hermesh verbinden",
	"verified":      "Verifizierte App",
	"unverified":    "Hermesh konnte diese App nicht verifizieren. Fahre nur fort, wenn du diese Verbindung gerade selbst aus %s gestartet hast.",
	"returns":       "Anschließend kehrst du zu %s zurück.",
	"loopback":      "Diese App kehrt zu einem Programm auf deinem Computer zurück. Jedes lokale Programm könnte sich als diese App ausgeben – verbinde nur, wenn du dies gerade selbst gestartet hast.",
	"account":       "Konto",
	"server":        "Server",
	"can":           "Sobald du die Verbindung auf {device} genehmigst, kann die App:",
	"can1":          "Deine Umgebungen, Projekte und Aufgaben einsehen.",
	"can2":          "Aufgaben mit Claude Code oder Codex starten und mit ihnen interagieren. Diese Agenten laufen in den ausgewählten Projekten mit vollen Berechtigungen.",
	"custodian":     "%s verwahrt den Schlüssel dieser Verbindung: Der Server kann im genehmigten Rahmen als diese App handeln und sieht die Aufgaben, auf die sie zugreift. Um alles ausschließlich auf deinen eigenen Computern zu belassen, betreibe deinen eigenen Hermesh-Server.",
	"nextApprove":   "Genehmige die Anfrage als Nächstes in Hermesh auf {device}.",
	"nextMCPOff":    "MCP-Verbindungen sind in deinem Hermesh deaktiviert. Aktiviere sie als Nächstes in Hermesh auf {device} unter Einstellungen › Zugriff und genehmige die Anfrage dort.",
	"mcpOffBody":    "MCP-Verbindungen sind in deinem Hermesh deaktiviert. Aktiviere sie in Hermesh auf {device} unter Einstellungen › Zugriff und genehmige %s dort. Die App funktioniert danach sofort, ohne erneutes Verbinden.",
	"nextSetup":     "Hermesh ist noch nicht eingerichtet. Du kannst jetzt verbinden und die App genehmigen, sobald du Hermesh auf deinem iPhone oder Mac eingerichtet hast.",
	"connect":       "Verbinden",
	"cancel":        "Abbrechen",
	"approveTitle":  "Auf {device} genehmigen",
	"approveBody":   "Hermesh auf {device} bittet dich, %s zu genehmigen. Bestätige die Anfrage dort.",
	"waiting":       "Warten auf Genehmigung auf {device}…",
	"later":         "Später abschließen",
	"connected":     "Verbunden",
	"connectedBody": "%s kann Hermesh jetzt verwenden.",
	"oneMore":       "Verbunden – noch ein Schritt",
	"setupBody":     "Installiere Hermesh auf deinem iPhone oder Mac, richte es mit diesem Konto ein und genehmige %s, sobald du gefragt wirst. Die App funktioniert danach sofort, ohne erneutes Verbinden.",
	"download":      "Hermesh herunterladen",
	"offlineBody":   "Genehmige %s beim nächsten Öffnen von Hermesh auf {device}. Die App funktioniert danach sofort, ohne erneutes Verbinden.",
	"continue":      "Weiter zu %s",
	"ended":         "Diese Verbindung wurde beendet",
	"errorTitle":    "Verbindung nicht möglich",
}

var deErrors = map[string]string{
	"This page needs the link the app opened.":                                                          "Diese Seite muss über den von der App geöffneten Link aufgerufen werden.",
	"Open the connection from the app again, in this browser.":                                          "Starte die Verbindung erneut aus der App in diesem Browser.",
	"This connection request has expired. Connect from the app again.":                                  "Diese Verbindungsanfrage ist abgelaufen. Verbinde erneut aus der App.",
	"This connection request belongs to another account. Connect from the app again.":                   "Diese Verbindungsanfrage gehört zu einem anderen Konto. Verbinde erneut aus der App.",
	"The app could not be identified. Connect from the app again.":                                      "Die App konnte nicht identifiziert werden. Verbinde erneut aus der App.",
	"Something went wrong. Connect from the app again.":                                                 "Etwas ist schiefgelaufen. Verbinde erneut aus der App.",
	"This request came from another site.":                                                              "Diese Anfrage stammt von einer anderen Website.",
	"Sign in again, then connect from the app again.":                                                   "Melde dich erneut an und starte die Verbindung dann nochmals aus der App.",
	"You have connected as many apps as Hermesh allows. Disconnect one in Hermesh, then connect again.": "Du hast die maximale Anzahl an Apps verbunden. Trenne zuerst eine Verbindung in Hermesh und versuche es erneut.",
	"The app's request is missing client_id or redirect_uri.":                                           "In der Anfrage der App fehlt client_id oder redirect_uri.",
	"The app is not registered here. Remove the connection in the app and add it again.":                "Die App ist hier nicht registriert. Entferne die Verbindung in der App und füge sie erneut hinzu.",
	"The app asked to return to an address it did not register.":                                        "Die App hat eine nicht registrierte Rücksprungadresse angefordert.",
	"Something went wrong. Try connecting again.":                                                       "Etwas ist schiefgelaufen. Bitte versuche erneut, eine Verbindung herzustellen.",
}

var jaText = map[string]string{
	"title":         "%s を Hermesh に接続",
	"verified":      "確認済みのアプリ",
	"unverified":    "Hermesh はこのアプリを確認できませんでした。今 %s から接続を開始した場合のみ続行してください。",
	"returns":       "完了後、%s に戻ります。",
	"loopback":      "このアプリはお使いのコンピュータ上のプログラムに戻ります。どのプログラムもこのアプリを名乗れるため、ご自身で今開始した場合のみ接続してください。",
	"account":       "アカウント",
	"server":        "サーバー",
	"can":           "{device} で承認すると、次の操作が可能になります：",
	"can1":          "環境・プロジェクト・タスクの表示。",
	"can2":          "Claude Code または Codex のタスクを開始して対話すること。選択したプロジェクト内ではフル権限で動作します。",
	"custodian":     "この接続の鍵は %s が保管します。承認した範囲内でこのアプリとして動作でき、アプリがアクセスするタスクを閲覧できます。これらをご自身のコンピュータ内だけに留めるには、自前の Hermesh サーバーを運用してください。",
	"nextApprove":   "次に、{device} の Hermesh で承認します。",
	"nextMCPOff":    "Hermesh で MCP 接続がオフになっています。次に、{device} の Hermesh で「設定 › アクセス権」からオンにし、そこで承認してください。",
	"mcpOffBody":    "Hermesh で MCP 接続がオフになっています。{device} の Hermesh で「設定 › アクセス権」からオンにし、そこで %s を承認してください。承認後すぐにアプリが使えるようになり、再接続は不要です。",
	"nextSetup":     "Hermesh はまだセットアップされていません。今このまま接続しておき、iPhone または Mac で Hermesh をセットアップした後にアプリを承認できます。",
	"connect":       "接続",
	"cancel":        "キャンセル",
	"approveTitle":  "{device} で承認",
	"approveBody":   "{device} の Hermesh に %s の承認リクエストが届いています。そちらで承認してください。",
	"waiting":       "{device} での承認を待っています…",
	"later":         "後で完了する",
	"connected":     "接続完了",
	"connectedBody": "%s から Hermesh を利用できるようになりました。",
	"oneMore":       "接続されました（あと 1 ステップ）",
	"setupBody":     "iPhone または Mac に Hermesh をインストールし、このアカウントでセットアップして、表示されたら %s を承認してください。承認後すぐに使えるようになり、再接続は不要です。",
	"download":      "Hermesh を入手",
	"offlineBody":   "次回 {device} で Hermesh を開いたときに %s を承認してください。承認後すぐに使えるようになり、再接続は不要です。",
	"continue":      "%s に戻る",
	"ended":         "この接続は終了しました",
	"errorTitle":    "接続できません",
}

var jaErrors = map[string]string{
	"This page needs the link the app opened.":                                                          "このページを開くには、アプリから開かれたリンクが必要です。",
	"Open the connection from the app again, in this browser.":                                          "このブラウザで、アプリからもう一度接続を開始してください。",
	"This connection request has expired. Connect from the app again.":                                  "接続リクエストの有効期限が切れました。アプリからもう一度接続してください。",
	"This connection request belongs to another account. Connect from the app again.":                   "この接続リクエストは別のアカウントのものです。アプリからもう一度接続してください。",
	"The app could not be identified. Connect from the app again.":                                      "アプリを識別できませんでした。アプリからもう一度接続してください。",
	"Something went wrong. Connect from the app again.":                                                 "問題が発生しました。アプリからもう一度接続してください。",
	"This request came from another site.":                                                              "別のサイトからのリクエストです。",
	"Sign in again, then connect from the app again.":                                                   "もう一度ログインしてから、アプリから再接続してください。",
	"You have connected as many apps as Hermesh allows. Disconnect one in Hermesh, then connect again.": "接続可能なアプリ数の上限に達しています。Hermesh でいずれかを切断してから再接続してください。",
	"The app's request is missing client_id or redirect_uri.":                                           "アプリのリクエストに client_id または redirect_uri がありません。",
	"The app is not registered here. Remove the connection in the app and add it again.":                "このアプリはここに登録されていません。アプリ側で接続を削除してから再度追加してください。",
	"The app asked to return to an address it did not register.":                                        "登録されていないアドレスへのリダイレクトが要求されました。",
	"Something went wrong. Try connecting again.":                                                       "問題が発生しました。もう一度接続してみてください。",
}

var koText = map[string]string{
	"title":         "%s 앱을 Hermesh에 연결",
	"verified":      "확인된 앱",
	"unverified":    "Hermesh에서 이 앱을 확인할 수 없습니다. 방금 %s에서 직접 연결을 시작한 경우에만 계속하세요.",
	"returns":       "완료 후 %s 주소로 돌아갑니다.",
	"loopback":      "이 앱은 내 컴퓨터의 프로그램으로 돌아갑니다. 컴퓨터의 어떤 프로그램이든 이 앱을 사칭할 수 있으므로, 방금 직접 시작한 경우에만 연결하세요.",
	"account":       "계정",
	"server":        "서버",
	"can":           "{device}에서 승인하면 다음 작업을 수행할 수 있습니다:",
	"can1":          "내 환경, 프로젝트, 작업 목록 조회.",
	"can2":          "Claude Code 또는 Codex 작업을 시작하고 대화하기. 선택한 프로젝트 내에서 전체 권한으로 실행됩니다.",
	"custodian":     "%s 서버가 이 연결의 키를 보관합니다. 승인한 범위 안에서 앱을 대신해 동작할 수 있으며 앱이 접근하는 작업을 볼 수 있습니다. 모든 데이터를 내 컴퓨터에만 두려면 자체 Hermesh 서버를 운영하세요.",
	"nextApprove":   "다음 단계로, {device}의 Hermesh에서 승인합니다.",
	"nextMCPOff":    "Hermesh에서 MCP 연결이 꺼져 있습니다. 다음 단계로 {device}의 Hermesh에서 ‘설정 › 액세스 권한’으로 이동해 MCP 연결을 켠 뒤 승인하세요.",
	"mcpOffBody":    "Hermesh에서 MCP 연결이 꺼져 있습니다. {device}의 Hermesh에서 ‘설정 › 액세스 권한’으로 이동해 MCP 연결을 켠 뒤 %s 연결을 승인하세요. 승인 즉시 작동하며 다시 연결할 필요가 없습니다.",
	"nextSetup":     "아직 Hermesh가 설정되지 않았습니다. 지금 먼저 연결해 두고, 나중에 iPhone이나 Mac에서 Hermesh를 설정한 뒤 앱을 승인할 수 있습니다.",
	"connect":       "연결",
	"cancel":        "취소",
	"approveTitle":  "{device}에서 승인",
	"approveBody":   "{device}의 Hermesh에서 %s 승인을 요청하고 있습니다. 해당 기기에서 승인해 주세요.",
	"waiting":       "{device}의 승인을 기다리는 중…",
	"later":         "나중에 완료",
	"connected":     "연결됨",
	"connectedBody": "이제 %s에서 Hermesh를 사용할 수 있습니다.",
	"oneMore":       "연결 완료, 한 단계만 더 진행하세요",
	"setupBody":     "iPhone이나 Mac에 Hermesh를 설치하고 이 계정으로 설정한 뒤, 요청이 표시되면 %s 연결을 승인하세요. 승인 즉시 작동하며 다시 연결할 필요가 없습니다.",
	"download":      "Hermesh 다운로드",
	"offlineBody":   "다음에 {device}에서 Hermesh를 열 때 %s 연결을 승인하세요. 승인 즉시 작동하며 다시 연결할 필요가 없습니다.",
	"continue":      "%s 앱으로 돌아가기",
	"ended":         "이 연결이 종료되었습니다",
	"errorTitle":    "연결할 수 없음",
}

var koErrors = map[string]string{
	"This page needs the link the app opened.":                                                          "이 페이지는 앱에서 연 링크를 통해 접속해야 합니다.",
	"Open the connection from the app again, in this browser.":                                          "이 브라우저에서 앱을 통해 연결을 다시 시작해 주세요.",
	"This connection request has expired. Connect from the app again.":                                  "이 연결 요청이 만료되었습니다. 앱에서 다시 연결해 주세요.",
	"This connection request belongs to another account. Connect from the app again.":                   "이 연결 요청은 다른 계정에 속해 있습니다. 앱에서 다시 연결해 주세요.",
	"The app could not be identified. Connect from the app again.":                                      "앱을 식별할 수 없습니다. 앱에서 다시 연결해 주세요.",
	"Something went wrong. Connect from the app again.":                                                 "문제가 발생했습니다. 앱에서 다시 연결해 주세요.",
	"This request came from another site.":                                                              "다른 사이트에서 보낸 요청입니다.",
	"Sign in again, then connect from the app again.":                                                   "다시 로그인한 다음 앱에서 다시 연결해 주세요.",
	"You have connected as many apps as Hermesh allows. Disconnect one in Hermesh, then connect again.": "연결 가능한 최대 앱 수에 도달했습니다. Hermesh에서 기존 앱 하나를 연결 해제한 뒤 다시 시도해 주세요.",
	"The app's request is missing client_id or redirect_uri.":                                           "앱 요청에 client_id 또는 redirect_uri가 누락되었습니다.",
	"The app is not registered here. Remove the connection in the app and add it again.":                "이곳에 등록되지 않은 앱입니다. 앱에서 연결을 삭제한 후 다시 추가해 주세요.",
	"The app asked to return to an address it did not register.":                                        "앱이 등록되지 않은 주소로 돌아가도록 요청했습니다.",
	"Something went wrong. Try connecting again.":                                                       "문제가 발생했습니다. 다시 연결해 보세요.",
}

var funcs = template.FuncMap{
	"f": func(format string, a ...any) string { return fmt.Sprintf(format, a...) },
}

const pageHead = `<!doctype html><html lang="{{.Lang}}"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1"><title>Hermesh</title>
<style>
:root{--ink:#1d1d1f;--muted:#6e6e73;--line:#e5e5ea;--bg:#f5f5f7;--card:#fff;--accent:#2f6fde;--warn:#b25000}
@media (prefers-color-scheme:dark){:root{--ink:#f5f5f7;--muted:#a1a1a6;--line:#38383a;--bg:#000;--card:#1c1c1e;--accent:#5b8ff0;--warn:#ff9f0a}}
*{box-sizing:border-box}body{margin:0;background:var(--bg);color:var(--ink);font:15px/1.5 -apple-system,BlinkMacSystemFont,"Inter","PingFang SC",sans-serif}
html:lang(ja) body{font-family:-apple-system,BlinkMacSystemFont,"Inter","Hiragino Sans","Hiragino Kaku Gothic ProN","Yu Gothic UI","Meiryo","Noto Sans JP",sans-serif;line-break:strict}
html:lang(ko) body{font-family:-apple-system,BlinkMacSystemFont,"Inter","Apple SD Gothic Neo","Malgun Gothic","Noto Sans KR",sans-serif;word-break:keep-all;overflow-wrap:break-word}
main{max-width:440px;margin:8vh auto;padding:0 16px}.card{background:var(--card);border:1px solid var(--line);border-radius:14px;padding:28px}
h1{font-size:20px;font-weight:600;margin:0 0 8px}p{margin:8px 0}.muted{color:var(--muted);font-size:13px}.warn{color:var(--warn);font-size:13px}
ul{margin:8px 0 8px 18px;padding:0}li{margin:4px 0}.row{display:flex;gap:8px;margin-top:20px}
button,.btn{flex:1;font:inherit;font-weight:500;padding:9px 14px;border-radius:9px;border:1px solid var(--line);background:var(--card);color:var(--ink);cursor:pointer;text-align:center;text-decoration:none}
.primary{background:var(--accent);border-color:var(--accent);color:#fff}
.kv{display:flex;justify-content:space-between;border-top:1px solid var(--line);padding-top:10px;margin-top:14px;font-size:13px;color:var(--muted)}
</style></head><body><main><div class="card">`

const pageFoot = `</div></main></body></html>`

var consentPage = template.Must(template.New("consent").Funcs(funcs).Parse(pageHead + `
{{if not .Progress}}
<h1>{{f (index .T "title") .App}}</h1>
{{if .Verified}}<p class="muted">✓ {{index .T "verified"}}{{if .AppHost}} · {{.AppHost}}{{end}}</p>
{{else}}<p class="warn">{{f (index .T "unverified") .RedirectHost}}</p>{{end}}
<p class="muted">{{f (index .T "returns") .RedirectHost}}</p>
{{if .LoopbackOnly}}<p class="warn">{{index .T "loopback"}}</p>{{end}}
<p>{{index .T "can"}}</p>
<ul><li>{{index .T "can1"}}</li><li>{{index .T "can2"}}</li></ul>
<p class="muted">{{f (index .T "custodian") .Server}}</p>
<p class="muted">{{if .MCPOff}}{{index .T "nextMCPOff"}}{{else if .OwnerReady}}{{index .T "nextApprove"}}{{else}}{{index .T "nextSetup"}}{{end}}</p>
<form method="post" action="/oauth/consent"><input type="hidden" name="id" value="{{.ID}}"><input type="hidden" name="csrf" value="{{.CSRF}}">
<div class="row"><button name="action" value="cancel">{{index .T "cancel"}}</button><button class="primary" name="action" value="connect">{{index .T "connect"}}</button></div></form>
<div class="kv">{{if .Account}}<span>{{index .T "account"}}</span><span>{{.Account}}</span>{{else}}<span>{{index .T "server"}}</span><span>{{.Server}}</span>{{end}}</div>
{{else if eq .State "active"}}
<h1>{{index .T "connected"}}</h1><p>{{f (index .T "connectedBody") .App}}</p>
<div class="row"><a class="btn primary" id="go" href="{{.ContinueURL}}">{{f (index .T "continue") .App}}</a></div>
<script>setTimeout(function(){location.href=document.getElementById("go").href},800)</script>
{{else if and (eq .State "awaiting_approval") .Code}}
<h1>{{index .T "approveTitle"}}</h1><p>{{f (index .T "approveBody") .App}}</p>
<p class="muted">{{index .T "waiting"}}</p>
<div class="row"><a class="btn" href="{{.ContinueURL}}">{{index .T "later"}}</a></div>
{{else if eq .State "awaiting_approval"}}
<h1>{{index .T "oneMore"}}</h1><p>{{if .MCPOff}}{{f (index .T "mcpOffBody") .App}}{{else}}{{f (index .T "offlineBody") .App}}{{end}}</p>
<div class="row"><a class="btn primary" href="{{.ContinueURL}}">{{f (index .T "continue") .App}}</a></div>
{{else if eq .State "awaiting_setup"}}
<h1>{{index .T "oneMore"}}</h1><p>{{f (index .T "setupBody") .App}}</p>
<div class="row"><a class="btn" href="{{.SetupURL}}" target="_blank" rel="noopener">{{index .T "download"}}</a><a class="btn primary" href="{{.ContinueURL}}">{{f (index .T "continue") .App}}</a></div>
{{else}}
<h1>{{index .T "ended"}}</h1><p>{{.Message}}</p>
{{end}}
{{if and .Progress (ne .State "active") (ne .State "revoked") (ne .State "expired")}}
<script>(function(){var s={{.State}},c={{.Code}};setInterval(function(){fetch("/oauth/consent/status?id="+encodeURIComponent({{.ID}}),{credentials:"same-origin"}).then(function(r){return r.json()}).then(function(j){if(j.state&&(j.state!==s||j.code!==c))location.reload()})},2000)})()</script>
{{end}}` + pageFoot))

var errorPageTmpl = template.Must(template.New("error").Funcs(funcs).Parse(pageHead + `
<h1>{{index .T "errorTitle"}}</h1><p>{{.Message}}</p>` + pageFoot))
