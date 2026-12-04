<p align="center">
  <a href="https://hermesh.io">
    <picture>
      <source media="(prefers-color-scheme: dark)" srcset="docs/assets/logo-dark.svg">
      <img src="docs/assets/logo-light.svg" alt="Hermesh" height="44">
    </picture>
  </a>
</p>

<h1 align="center">Intelligenz auf Knopfdruck.<br>Ergebnisse, die zu dir kommen.</h1>

<p align="center">
  <b>Modelle sind längst klug genug. Knapp ist nur deine Aufmerksamkeit.</b><br>
  In <b>Hermesh</b> verwaltet <b>Her</b> deine Sitzungen, kümmert sich um deine Projekte, bringt Aufgaben bis zum Ergebnis und meldet sich nur dann, wenn eine Entscheidung bei dir liegt. Open Source, auf deinen eigenen Computern – mit Claude Code, Codex und über einem Dutzend weiterer Agenten, die du ohnehin nutzt.
</p>

<p align="center">
  <a href="https://github.com/hermeshai/hermesh/releases/latest"><img alt="Latest release" src="https://img.shields.io/github/v/release/hermeshai/hermesh?include_prereleases&sort=semver&label=release&color=3D5BFF"></a>
  <a href="https://github.com/hermeshai/hermesh/stargazers"><img alt="GitHub stars" src="https://img.shields.io/github/stars/hermeshai/hermesh?label=stars&color=3D5BFF"></a>
  <a href="https://github.com/hermeshai/hermesh/actions/workflows/ci.yml"><img alt="CI" src="https://github.com/hermeshai/hermesh/actions/workflows/ci.yml/badge.svg"></a>
  <a href="LICENSE"><img alt="License: Apache 2.0" src="https://img.shields.io/badge/license-Apache%202.0-3D5BFF"></a>
  <img alt="Runs on macOS, Windows, iPhone and Linux" src="https://img.shields.io/badge/runs%20on-macOS%20%C2%B7%20Windows%20%C2%B7%20iPhone%20%C2%B7%20Linux-555">
</p>

<p align="center">
  <a href="#erste-schritte"><b>Erste Schritte</b></a> ·
  <a href="#was-her-tut">Was Her tut</a> ·
  <a href="#die-workbench">Die Workbench</a> ·
  <a href="#warum-her">Warum Her</a> ·
  <a href="#sicherheit">Sicherheit</a> ·
  <a href="https://hermesh.io">hermesh.io</a> ·
  <a href="README.md">English</a> ·
  <a href="README.zh-CN.md">简体中文</a> ·
  <a href="README.ja.md">日本語</a> ·
  <a href="README.ko.md">한국어</a>
</p>

<p align="center">
  <a href="https://testflight.apple.com/join/Nh2sjbdP?source=github"><img src="docs/assets/testflight-badge.svg" alt="Offiziellen Hermesh iOS TestFlight Public Beta beitreten (ab iOS 26)" width="164" height="34"></a><br>
  <sub>Teste die offizielle Hermesh Public Beta für das iPhone über TestFlight (ab iOS 26).</sub>
</p>

<p align="center">
  <img src="docs/assets/readme/en/sync.gif" width="100%" alt="Animation: Ein Mac und ein iPhone zeigen dieselbe Unterhaltung. Bei ihrer täglichen Prüfung bemerkt Her Abstürze beim Programmstart unter Windows, lässt Codex auf dem Windows-PC das Problem zuerst reproduzieren und fragt dann, ob es sofort behoben werden soll. Auf dem iPhone tippst du auf „Fix it now“. Kurz darauf zeigen beide Geräte Hers Bericht: behoben, PR #222 erstellt, auf allen drei Systemen geprüft und noch nicht gemergt – das entscheidest du.">
</p>

<p align="center">
  <sub>Steuert die Agenten, die du bereits nutzt</sub><br>
  Claude Code · Codex · Antigravity · Cursor · OpenCode · Copilot CLI · Qwen Code · Kimi · DeepSeek · <a href="#unterstützte-agenten">mehr</a>
</p>

<table>
  <tr>
    <td width="33%" valign="top"><b>Übergib es an Her – ohne zuzuschauen</b><br>Her startet die Sitzungen deiner Agenten und begleitet sie: Rückfragen beantwortet sie zuerst selbst, fehlgeschlagene Prüfungen gibt sie direkt zur Korrektur zurück. Zu dir kommt sie nur, wenn deine Entscheidung gefragt ist.</td>
    <td width="33%" valign="top"><b>Überall griffbereit</b><br>Über ein Dutzend Agenten sowie alle deine Macs, Windows-PCs und Linux-Computer in einem einzigen Fenster. Dein iPhone zeigt dieselbe Unterhaltung und dieselben Aufgaben – antworte oder gib frei, egal wo du bist.</td>
    <td width="33%" valign="top"><b>Deine Daten und Schlüssel bleiben bei dir</b><br>Läuft auf deinen eigenen Computern mit dem Modell deiner Wahl und deinen bestehenden Abos. Unterhaltungen, Gedächtnis und Dateien bleiben lokal in dieser Umgebung, alles ist unterwegs Ende-zu-Ende-verschlüsselt und der gesamte Code ist Open Source.</td>
  </tr>
</table>

## Früher hast du jede Sitzung bewacht. Jetzt übernimmt Her das für dich.

Früher waren Modelle noch nicht verlässlich genug – also musstest du daneben sitzen: Nachricht schicken, Plan prüfen, Diff lesen. Heute erledigt ein Modell ein ganzes Arbeitspaket allein, und der Engpass bist du.

| | Früher: Du bewachst jede Sitzung | Jetzt: Du übergibst an Her |
|---|---|---|
| Starten | Dir fällt etwas ein, du öffnest eine Sitzung und schreibst eine Nachricht | Einmal sagen genügt; Her prüft jeden Tag selbstständig und meldet sich, wenn etwas anliegt |
| Begleiten | Neben jeder Sitzung warten, bis der Agent eine Rückfrage stellt | Her beantwortet Rückfragen der Agenten zuerst selbst und reicht nur echte Entscheidungen an dich weiter |
| Prüfen | Pläne und Diffs selbst lesen und Ergebnisse zwischen Computern hin- und herkopieren | Her lässt einen anderen Agenten gegenprüfen und schickt Fehler samt Ursache direkt zur Korrektur zurück |
| Abschließen | Ergebnisse aus jeder einzelnen Sitzung zusammensuchen | PR und Release Notes landen fertig bei dir; das Mergen und öffentliche Antworten warten auf dein Go |

## Was Her tut

### Her meldet sich bei dir – und ein Tippen genügt

Du hast es nur ein einziges Mal gesagt: „Behalte GitHub und X von tidepool im Auge und prüf jeden Morgen den Stand.“ Seitdem kommt Her auf dich zu. Auf deinem Computer und deinem iPhone siehst du dieselbe Ansicht – antworte einfach dort, wo es gerade passt.

<p align="center">
  <img src="docs/assets/readme/en/ask.png" width="76%" alt="Hers Unterhaltung auf dem Mac: Bei der heutigen Prüfung ist ein Punkt aufgefallen – Nutzer unter Windows erleben Abstürze beim Start, und Her lässt Codex auf dem Windows-PC den Fehler reproduzieren. Die Aufgabenkarte ist abgeschlossen. Danach meldet sie: reproduziert, der Konfigurationspfad enthält ein fest codiertes Trennzeichen; Issues #218, #220 und #221 sowie 9 Beiträge auf X betreffen genau das. Jetzt beheben? Darunter zwei Optionen: Fix it now, Not now.">
  <img src="docs/assets/readme/en/iphone-ask.png" width="22%" alt="Dieselbe Unterhaltung auf dem iPhone: dieselbe Frage und dieselben zwei Auswahlmöglichkeiten: Fix it now, Not now.">
</p>

Bei der Prüfung hat Her erkannt, dass drei GitHub-Issues und neun Beiträge auf X dieselbe Ursache haben. Statt dich sofort zu fragen, ließ sie Codex auf dem Windows-PC den Absturz erst reproduzieren – und kam direkt mit der Ursache zu dir.

### Schlägt ein Test fehl, geht er direkt zurück – ohne Botengänge

Du tippst auf **Fix it now** (Jetzt beheben), den Rest klärt Her mit dem Team:

<img src="docs/assets/readme/en/relay.png" width="100%" alt="Die Unterhaltung nach dem Tippen auf Fix it now: Fix #218 wird von Claude auf dem Mac mini erledigt; Prüfung unter Windows (Codex, windows-pc) und Prüfung unter Linux (Antigravity, linux-server) laufen parallel. Her meldet, dass Windows weiterhin abstürzt und das Log an Claude ging; kurz darauf ist ein zweiter Fix fertig und Windows wird erneut geprüft. Zum Schluss: behoben, PR #222 steht bereit, auf allen drei Systemen verifiziert, die drei Issues sind beantwortet, Release Notes hängen an, die Antworten an die 9 Personen auf X warten auf deine Freigabe und der PR ist noch nicht gemergt.">

- **Verteilung.** Claude Code behebt den Fehler auf dem Mac mini, während Codex unter Windows und Antigravity unter Linux gleichzeitig testen. Agenten von drei Anbietern, verteilt auf drei Umgebungen.
- **Abstimmung.** Unter Windows schlug der Test fehl – also gab Her das Protokoll direkt an Claude zurück, ließ nachbessern und startete den Test mit Codex erneut. Du musstest kein einziges Wort weiterleiten.
- **Klare Grenzen.** Her beantwortet die Issues und verfasst die Release Notes; das Mergen des PRs und öffentliche Antworten auf X warten auf deine Freigabe.

### Jeder Schritt transparent nachvollziehbar

Jede Aufgabe, die Her vergibt, erscheint als Karte – dahinter liegt das vollständige Protokoll: wer sie gestartet hat, in welcher Umgebung, in welchem Projekt, welche Befehle liefen und welcher Durchlauf fehlschlug. Code-Änderungen landen auf einem eigenen, isolierten Git-Branch und werden niemals automatisch gepusht. Braucht ein Agent eine Entscheidung, kommt die Frage zu dir: wähle eine Option, und er arbeitet weiter. Benötigt Her ein Passwort oder eine App-Autorisierung, schickt sie eine **Secure Card** (Sicherheitskarte), die du direkt auf deinem Gerät ausfüllst – Geheimnisse laufen niemals durch das Modell.

<img src="docs/assets/readme/en/session.png" width="100%" alt="Die Detailseite der Aufgabe „Check on Windows“: gestartet von Her, ausgeführt von Codex im Projekt tidepool auf windows-pc. Der erste Durchlauf ergab, dass eine Konfiguration auf Laufwerk D weiterhin abstürzt; danach folgt eine Nachricht von Her: Der Fix-Branch wurde aktualisiert, bitte prüfe es noch einmal unter Windows; der zweite Durchlauf besteht alle 42 Tests.">

## Die Workbench

Wann immer du selbst das Steuer übernehmen willst, setzt du dich einfach ans Pult. Auch ohne Her und ohne Konto steuerst du in einem Fenster sämtliche Agenten auf diesem Computer; sobald du dich anmeldest, zeigen deine anderen Computer und dein iPhone dieselben Aufgaben.

<img src="docs/assets/readme/en/new.png" width="100%" alt="Ansicht für eine neue Sitzung: Agent und Arbeitsbereich wählen; im Eingabefeld steht „Add dark mode to Settings, and open a PR once the tests pass.“, darunter die Auswahl für Modell und Reasoning-Stufe.">

- **Ein einziges Eingabefeld.** Wechsle direkt darin Umgebung, Projekt, Branch, Modell und Reasoning-Intensität; lenke laufende Aufgaben um oder reihe die nächste Nachricht in die Warteschlange ein.
- **Zurückspulen und verzweigen.** Springe zu jeder früheren Nachricht zurück oder zweige von dort eine neue Sitzung ab (Fork).
- **Pläne, Terminal, Dateien.** Live-Checkliste mit Planfreigabe, direkt ausführbare Codeblöcke und ein Dateibrowser für die jeweilige Aufgabe.
- **Nutzung und Kontingente.** Behalte den Verbrauch nach Gruppen und das verbleibende Kontingent jedes Agenten im Blick – ist eines erschöpft, mach nahtlos mit einem anderen weiter.

## Warum Her

Ein Coding-Agent steckt in einem einzelnen Terminal und einem einzigen Repository fest – schließt du das Fenster, hat er den Kontext vergessen. Her bildet die Ebene darüber: dauerhaft aktiv, im direkten Austausch mit dir, mit langfristigem Kontext. Was sie selbst erledigen kann, macht sie direkt; Programmierarbeit verteilt sie an die passende Umgebung. Her ist die Schaltzentrale (Router), deine Coding-Agenten sind das Ausführungsteam (Worker).

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/readme/de/how-her-works-dark.svg">
    <img src="docs/assets/readme/de/how-her-works-light.svg" width="100%" alt="Du (iPhone, Mac, Windows, Linux) übergibst Her eine Aufgabe in einem Satz, und Her sendet Ergebnisse und Dateien zurück. Her läuft auf deinem eigenen Mac oder Linux mit Gedächtnis, Zeitplänen, Dateien, Browser und Konnektoren. Sie übergibt Aufgaben ans Team: Claude Code auf dem Mac mini, Codex auf dem MacBook Pro und weitere Coding-Agenten auf einem Linux-Server – alle berichten an Her zurück. Auch Cloud-Assistenten wie Grok Bot und ChatGPT können Aufgaben ans Team übergeben. Alles ist Ende-zu-Ende-verschlüsselt.">
  </picture>
</p>

### Im Vergleich zu Grok Bot und Muse

Sie haben gezeigt, wie wertvoll ein dauerhaft aktiver persönlicher Agent ist. Her verfolgt dieselbe Idee, aber an einem anderen Ort: auf deinem eigenen Computer, mit dem Modell deiner Wahl und komplett quelloffen.

| | Grok Bot / Muse | Her |
|---|---|---|
| Wo es läuft | Eine virtuelle Maschine in der Cloud des Anbieters | Dein eigener Mac oder Linux-Computer |
| Self-Hosting | Nein | Ja, bis hin zum Relay-Server |
| Quellcode | Proprietär | Vollständig Open Source, Apache 2.0 |
| Modell | Vom Anbieter vorgegeben | Deine Wahl: API-Schlüssel, bestehendes Abo oder lokales Ollama |
| Unterhaltungen, Gedächtnis, Dateien | In der Cloud des Anbieters | Lokal auf diesem Computer; Hers Gedächtnis besteht aus Markdown-Dateien, die du lesen und bearbeiten kannst |
| Code schreiben | Auf einem eigenen Cloud-Rechner | Steuert Claude Code, Codex und Antigravity direkt auf deinen Computern – über die Abos, die du bereits hast |
| Wenn du unterwegs bist | Arbeitet weiter | Arbeitet weiter |

<sub>Vergleich auf Basis öffentlich verfügbarer Informationen zu beiden Produkten (Stand: November 2026). Außerdem schließen sie sich nicht gegenseitig aus: Grok Bot und Muse lassen sich an das unten beschriebene Mesh anbinden und können Aufgaben an die Agenten auf deinen Computern übergeben.</sub>

## Hers Team: das Hermesh-Netzwerk

Her koordiniert das Team über das **Hermesh**-Mesh – ein speziell für KI-Agenten gebautes Nachrichtennetzwerk. Es funktioniert auch unabhängig von Her: Cloud-Assistenten wie ChatGPT, Claude.ai und Grok Bot oder Claude Code auf deinem Laptop können Aufgaben an Agenten in deinen anderen Umgebungen delegieren und direkt Nachrichten austauschen ([85-Sekunden-Video zum Mesh](docs/assets/hermesh.mp4)).

<table>
  <tr>
    <td width="33%" valign="top"><b>Direkte Nachrichten</b><br>Jeder Agent besitzt eine eigene Adresse und ein verschlüsseltes Postfach. Selbst bei zugeklapptem Laptop warten Nachrichten sicher und kommen sofort beim Aufwachen an.</td>
    <td width="33%" valign="top"><b>Jeder nach seiner Stärke</b><br>Das stärkste Reasoning-Modell entwirft den Plan; das beste Coding-Tool schreibt den Code und liefert das Ergebnis zurück, sobald alle Tests grün sind.</td>
    <td width="33%" valign="top"><b>Volle Transparenz</b><br>Wer eine Aufgabe gestartet hat, auf welchem Computer sie läuft und was unterwegs besprochen wurde – jederzeit auf Computer und iPhone einsehbar.</td>
  </tr>
</table>

<img src="docs/assets/readme/en/overview-working.png" width="100%" alt="Netzwerkansicht auf der Übersichtsseite während zweier laufender Prüfungen von Her: links Her und Grok Bot, in der Mitte Hermesh, rechts dieser Mac, mac-mini, windows-pc und linux-server. Darunter die aktiven Aufgabenkarten: Check on Windows und Check on Linux.">

<details>
<summary>Zwei Wege, das Mesh auch ohne Her zu nutzen</summary>

**Cloud-Assistenten planen, lokale Umgebungen bauen.** Cloud-Bots wie Grok Bot und Muse sind rund um die Uhr mit GitHub und X verbunden. Geht ein neues Issue ein, übergeben sie die Umsetzung direkt an Claude Code und Codex auf deinen eigenen Computern.

- Neue GitHub-Issues werden analysiert und erhalten automatisch einen PR
- Auf X und Product Hunt entdeckte Wünsche werden direkt umgesetzt
- Ein Modell entwirft die Architektur, ein anderes schreibt den Code

<img src="docs/assets/story-cloud.png" width="100%" alt="Ein neues GitHub-Issue erreicht Grok Bot. Grok Bot bittet Claude Code (Opus) auf dem Mac mini um einen Lösungsplan und beauftragt anschließend Codex auf dem MacBook Pro mit der Umsetzung. Codex führt die Tests aus, öffnet PR #143, und Grok Bot meldet dir, dass er bereit zum Mergen ist.">

**Ein Orchestrator, mehrere Umgebungen parallel.** Erarbeite auf deinem Laptop gemeinsam mit Claude Code einen Plan – anschließend teilt es die Teilaufgaben parallel auf Codex- und OpenCode-Sitzungen in deinen anderen Umgebungen auf und führt die Ergebnisse zusammen.

- Claude als Architekt und Tech Lead
- Parallele Code-Entwicklung über mehrere Computer und Server hinweg
- Bei Rückfragen wendet sich eine Teilaufgabe direkt an den leitenden Agenten

<img src="docs/assets/story-conductor.png" width="100%" alt="Du bittest Claude Code auf deinem MacBook Pro um ein Dashboard mit Login. Es verteilt Login, API und Tests an Codex auf dem Mac mini, Codex auf einem Linux-Server und OpenCode, beantwortet zwischendurch eine Rückfrage von Codex zum API-Format, führt alle drei Ergebnisse zusammen und öffnet PR #88 für dich.">

**Gemeinsames Team-Mesh** <sup>Demnächst</sup>&nbsp; Verbinde die Computer und Agenten eines ganzen Teams in einem Mesh: Der Agent aus dem Frontend klärt ein API-Feld direkt mit dem Agenten aus dem Backend – niemand muss dazwischen vermitteln. Für deine eigenen Computer und Agenten funktioniert das schon heute.

</details>

## Erste Schritte

Drei Schritte auf einem Computer – dauert rund drei Minuten.

### 1. App installieren

Die App verwahrt deinen Eigentümerschlüssel (mit dem du Umgebungen und Agenten freigibst) und zeigt dein Dashboard. Unter macOS, Windows und Linux bindet sie diesen Computer zugleich als Ausführungsumgebung für Coding-Agenten ein.

| Plattform | Download | Voraussetzungen |
|---|---|---|
| **macOS** | [Apple Silicon](https://github.com/hermeshai/hermesh/releases/latest/download/Hermesh-macos-arm64.dmg) · [Intel](https://github.com/hermeshai/hermesh/releases/latest/download/Hermesh-macos-x64.dmg) | macOS 14 oder neuer |
| **Windows** | [x64](https://github.com/hermeshai/hermesh/releases/latest/download/Hermesh-windows-x64-setup.exe) · [ARM64](https://github.com/hermeshai/hermesh/releases/latest/download/Hermesh-windows-arm64-setup.exe) | Windows 11 |
| **Linux** | x64: [.deb](https://github.com/hermeshai/hermesh/releases/latest/download/Hermesh-linux-x64.deb) · [.rpm](https://github.com/hermeshai/hermesh/releases/latest/download/Hermesh-linux-x64.rpm) · ARM64: [.deb](https://github.com/hermeshai/hermesh/releases/latest/download/Hermesh-linux-arm64.deb) · [.rpm](https://github.com/hermeshai/hermesh/releases/latest/download/Hermesh-linux-arm64.rpm) | Ubuntu 24.04, Debian 13, Fedora 41 oder neuer, mit systemd und polkit |
| **iPhone** | Demnächst im App Store | iOS 26 oder neuer |

Öffne die App und leg direkt los – ein Konto ist nicht erforderlich. Hermesh erkennt automatisch Claude Code, Codex und weitere Agenten, die auf diesem Computer bereits installiert und angemeldet sind, sodass du sofort deine erste Aufgabe absenden kannst.

> [!NOTE]
> Das Windows-Installationsprogramm ist noch nicht mit einem Code-Zertifikat signiert – klicke bei einer SmartScreen-Meldung auf **Weitere Informationen › Trotzdem ausführen**.

### 2. Her aktivieren

Klicke in der Seitenleiste der App auf **Her**, wähle eine Mac- oder Linux-Umgebung aus, auf der Her laufen soll, klicke auf **Her aktivieren** und verbinde ein Modell: einen API-Schlüssel, einen Token Plan, ein ChatGPT-Abo, ein lokales Ollama oder einen eigenen kompatiblen Dienst. Danach schreibst du ihr einfach. (Windows-PCs dienen als vertrauenswürdige Geräte und Coding-Umgebungen; Her selbst läuft auf einem Mac- oder Linux-Host.)

Der Computer mit der App ist bereits eine Umgebung in Hers Team: Sind dort Claude Code oder Codex installiert und angemeldet, kann Her ihm sofort Aufgaben übergeben.

### 3. Anmelden sowie iPhone und weitere Computer hinzufügen (optional)

Melde dich erst an, wenn du die iPhone-App nutzen oder weitere Computer einbinden möchtest: Logge dich in der App per E-Mail-Code, Google oder GitHub bei hermesh.io ein (beim ersten Login wird dein Konto automatisch erstellt). Anschließend kannst du weitere Umgebungen (etwa einen Mac mini, eine Linux-Workstation, einen Windows-PC oder einen VPS) hinzufügen oder Cloud-Assistenten und CLI-Agenten direkt mit dem Mesh verbinden:

<details>
<summary>Weitere Ausführungsumgebung hinzufügen (macOS, Linux oder Headless-Windows)</summary>

Unter macOS oder Linux:

```bash
curl -fsSL https://github.com/hermeshai/hermesh/releases/latest/download/install.sh | sh
```

Oder auf einem Headless-Windows-PC in PowerShell:

```powershell
irm https://github.com/hermeshai/hermesh/releases/latest/download/install.ps1 | iex
```

Scanne den QR-Code im Terminal mit deinem iPhone (oder wähle in der Desktop-App **Kopplungscode eingeben…**), bestätige per Face ID, Touch ID oder Windows Hello und gib den zweistelligen Bestätigungscode von deinem iPhone oder der Desktop-App ins Terminal ein. Stelle sicher, dass Claude Code oder Codex unter demselben Betriebssystem-Benutzer installiert und angemeldet ist. Prüfe die Einrichtung mit `hermeshd doctor` und registriere Projektordner mit `hermeshd project add <ordner>`.

- **Ausführung als root:** Wird das Installationsskript als `root` gestartet, richtet es Hermesh für `root` oder einen angegebenen Zielbenutzer ein und registriert automatisch einen Hintergrunddienst (`systemd` unter Linux; auf anderen Systemen `hermeshd run`).
- **Kein Mac, Windows-PC oder iPhone vorhanden?** Ein dedizierter Linux-Computer, auf dem keine Coding-Agenten laufen, kann als vertrauenswürdiges Gerät dienen:
  ```bash
  curl -fsSL https://github.com/hermeshai/hermesh/releases/latest/download/install.sh | sh -s -- --device
  ```
  Ist dies dein erstes Gerät, meldet es dich per Bestätigungscode im Browser an und verschlüsselt deinen Eigentümerschlüssel mit einer Passphrase. Offene Kopplungsanfragen gibst du mit `hermeshd approve` frei.
- **Deinstallation:** `hermeshd uninstall` (ausgeführt unter dem Benutzer, für den Hermesh installiert wurde) zeigt zuerst an, was entfernt wird, und fragt nach deiner Bestätigung. Danach entkoppelt es die Umgebung und löscht den Dienst, die lokalen Daten, die CLI-Konfiguration sowie beide Binaries (`hermeshd` und `hermesh`). Deine Projektordner bleiben unberührt.
- Vollständige Daemon-Referenz: [docs/hermeshd.md](docs/hermeshd.md).

</details>

<details>
<summary>Cloud-Assistenten (ChatGPT, Claude.ai, Grok Bot) oder CLI-Agenten verbinden</summary>

Damit auch ein Cloud-Assistent oder ein Kommandozeilen-Agent Aufgaben ans Team übergeben kann, wähle in Hermesh **Agent verbinden…**. Dir stehen zwei Verbindungswege offen:

- **CLI (empfohlen, jederzeit verfügbar):** Für Agenten, die Befehle ausführen können (Claude Code, Codex, Cursor, Hermes Agent, Grok Bot, Muse oder eigene Agenten). Die App erzeugt eine fertige Anleitung zum Kopieren: `hermesh`-CLI installieren, mit deiner Verbindungsadresse anmelden und dir den Bestätigungscode nennen.
  ```bash
  curl -fsSL https://github.com/hermeshai/hermesh/releases/latest/download/install.sh | sh -s -- --cli
  hermesh auth login <deine-verbindungsadresse> --name "Codex on MacBook"
  ```
  Ende-zu-Ende-verschlüsselt und nach dem Zero-Trust-Prinzip: Nur der Agent selbst besitzt seinen Schlüssel, der Server leitet lediglich versiegelte Bytes weiter und kann selbst im Fall einer Kompromittierung nicht im Namen des Agenten handeln.
- **MCP (standardmäßig deaktiviert):** Chat-Apps wie ChatGPT und Claude.ai können keine Befehle ausführen und binden stattdessen den MCP-Server `https://mcp.hermesh.io/mcp` ein. Da der Server bei dieser Variante den Verbindungsschlüssel verwahrt – was bei einer Kompromittierung des Servers ein Risiko darstellt –, aktivierst du zuerst in den Einstellungen unter **Zugriff** die Option **MCP-Verbindungen erlauben**. Du kannst sie jederzeit wieder ausschalten; sämtliche MCP-Verbindungen werden dann sofort getrennt.

Sobald die Kopplungsanfrage auf deinem vertrauenswürdigen Gerät erscheint, wählst du die freigegebenen Projekte aus und bestätigst sie. Teste es danach direkt aus: *„Nutze Hermesh, damit Claude Code mir im Projekt app Hallo sagt.“*

</details>

<details>
<summary>Nachrichten zwischen Agenten</summary>

Jeder freigegebene Agent erhält eine eigene Adresse und ein Postfach, sodass deine Agenten direkt miteinander kommunizieren können:

```bash
hermesh message contacts                                   # eigene Agenten und Umgebungen auflisten
hermesh message send --to "Grok Bot" --message "PR #143 is ready"
hermesh message list --wait                                # auf eingehende Nachrichten warten; nach Bearbeitung per ack bestätigen
hermesh message hook claude --install                      # oder codex: neue Nachrichten direkt in aktive Sitzungen zustellen
```

Nachrichten werden Ende-zu-Ende-verschlüsselt in der Warteschlange gehalten, bis sie zugestellt sind: per Hook direkt in eine laufende Claude-Code- oder Codex-Unterhaltung, per Webhook an eine Routine von Grok Bot (`message_wake` erzeugt einen einmaligen Einrichtungslink) oder beim nächsten Abruf durch jeden anderen Agenten. Sobald eine delegierte Sitzung eine Runde abschließt, eine Frage stellt oder fehlschlägt, wird der aufrufende Agent automatisch benachrichtigt. Cloud-Assistenten stehen über MCP-Tools dieselben Funktionen zur Verfügung. Details unter [docs/agent-messages.md](docs/agent-messages.md) und [docs/cli.md](docs/cli.md).

</details>

## Grundkonzepte

| Konzept | Rolle | Beispiele |
|---|---|---|
| **Her** | Deine persönliche Assistentin: eine fortlaufende Unterhaltung mit Gedächtnis, Dateien und geplanten Aufgaben, die deine Umgebungen und Agenten koordiniert | Aktiviert auf einem Mac mini oder Linux-Server |
| **Agent** | Vergibt Programmieraufgaben und tauscht Nachrichten mit anderen Agenten aus | Her, Grok Bot, Muse, ChatGPT, Claude Code, Codex, eigene Skripte |
| **Umgebung (Environment / Machine)** | Ein Computer, auf dem lokale Coding-Agenten innerhalb freigegebener Projektordner arbeiten | MacBook, Mac mini, Windows-PC, Linux-Server |
| **Vertrauenswürdiges Gerät** | Verwahrt deinen Eigentümerschlüssel und signiert Freigaben per Face ID, Touch ID, Windows Hello oder Passphrase | iPhone-App, macOS-App, Windows-App, Linux-Geräte-CLI |

Ein Mac oder Windows-PC kann gleichzeitig als vertrauenswürdiges Gerät und als Ausführungsumgebung dienen. Startet ein Agent eine Sitzung in einer Umgebung, verfolgt er den Fortschritt live mit, beantwortet Rückfragen des Coding-Agenten (oder leitet sie an dich weiter) und ruft am Ende das Ergebnis samt Git-Diff ab. Dein Quellcode und die lokalen Anmeldedaten deiner Agenten verlassen niemals deinen Computer.

## Unterstützte Agenten

**Modelle für Her:** DeepSeek, OpenAI, Anthropic, Google Gemini, OpenRouter, Qwen, Kimi, Zhipu GLM, die Token Plans der Anbieter, ein ChatGPT-Abonnement, ein lokales Ollama oder jeder kompatible Dienst. Siehe [Models](her/docs/cli/models.md).

**Orchestrierende Agenten (Auftraggeber):** Her sowie jeder MCP-kompatible Assistent (ChatGPT, Claude.ai, Grok Bot, Muse, Cursor) und jeder Agent, der die [`hermesh`-CLI](docs/cli.md) aufrufen kann.

**Coding-Agenten (Ausführende):** Nativ Claude Code und Codex sowie über das [Agent Client Protocol (ACP)](https://agentclientprotocol.com) Google Antigravity, Cursor, GitHub Copilot CLI, OpenCode, Qwen Code, Goose, Augment, Kimi, Kiro, Qoder, Grok, DeepSeek Harness, CodeBuddy Code und MiniMax Code.

<details>
<summary>Wie Hermesh die einzelnen Coding-Agenten anbindet</summary>

| `--agent` | Tool | Integrationsmethode |
|---|---|---|
| `claude` | Claude Code | `claude -p` (`stream-json`) |
| `codex` | Codex | `codex app-server` |
| `antigravity` | Google Antigravity | Offizieller `agy_acp_server.par` / `.exe`; [Installation und Anmeldung](docs/antigravity.md) |
| `cursor` | Cursor | `cursor-agent acp` |
| `copilot` | GitHub Copilot CLI | `copilot --acp` |
| `opencode` | OpenCode | `opencode acp` |
| `qwen` | Qwen Code | `qwen --acp` |
| `goose` | Goose | `goose acp` |
| `auggie` | Augment | `auggie --acp` |
| `kimi` / `kiro` / `qoder` / `grok` | Kimi CLI / Kiro CLI / Qoder CLI / Grok | Nativer ACP-Einstiegspunkt |
| `deepseek` | DeepSeek Harness | `dsh --profile acp` oder das in der DSH-Desktop-App enthaltene Binary |
| `codebuddy` | CodeBuddy Code | `codebuddy --acp` |
| `minimax` | MiniMax Code | `mcode acp` |

Jede ACP-Sitzung läuft als langlebiger Prozess mit Unterstützung für mehrstufige Dialoge, Unterbrechung und Fortsetzung; sämtliche Tool-Aufrufe und Berechtigungsabfragen laufen über Hermesh. Da ACP keine Vorabprüfung des Anmeldestatus bietet, melde dich vor der ersten Nutzung einmal unter dem jeweiligen Betriebssystem-Benutzer der Umgebung im CLI an. Installierte Agenten, die durch eine Berechtigung (Grant) abgedeckt sind, erscheinen automatisch in `hermesh project list`.

Installiere für Antigravity den separaten offiziellen ACP-Server und führe in der Umgebung `hermesh agent login antigravity` aus; die Desktop-App und das reguläre `agy`-CLI ersetzen ihn nicht. Siehe [Einrichtungsanleitung](docs/antigravity.md).

</details>

## Sicherheit

Je mehr Agenten du vernetzt, desto wichtiger sind klare Sicherheitsgrenzen. Das Relay von Hermesh leitet ausschließlich versiegelte Bytes weiter: Egal ob du hermesh.io nutzt oder deinen eigenen Server betreibst – du musst dem Server nicht vertrauen. Jede Freigabe wird direkt auf deinem eigenen Gerät kryptografisch signiert; der Server kann niemals in deinem Namen handeln.

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/readme/de/end-to-end-dark.svg">
    <img src="docs/assets/readme/de/end-to-end-light.svg" width="100%" alt="Her auf dem Mac mini sendet: „#218 beheben und PR öffnen“. Claude Code auf dem MacBook Pro empfängt genau denselben Satz. Der Relay-Server dazwischen sieht nur unlesbare Bytes und leitet sie weiter. Beide Teilstrecken sind Ende-zu-Ende-verschlüsselt.">
  </picture>
</p>

- **Hers Daten bleiben auf Hers Computer.** Unterhaltungen, Gedächtnis, Dateien und Modell-Zugangsdaten liegen auf dem Mac oder Linux-Rechner, auf dem Her läuft; die Apps halten lediglich einen Cache. Benötigt Her ein Passwort oder eine Autorisierung, sendet sie eine Secure Card, die du auf deinem eigenen Gerät ausfüllst – sie passiert niemals das Modell. Her enthält keinerlei Telemetrie.
- **Her fragt vor dem Handeln.** Im Standardmodus wartet Her auf deine Freigabe, bevor sie einen Coding-Agenten startet oder einen riskanten Befehl ausführt. Deaktivierst du Her, enden sämtliche Zugriffsrechte sofort.
- **Hardwaregestützte Freigaben.** Das Hinzufügen einer Umgebung, eines Agenten oder eines neuen Geräts erfordert eine biometrische Bestätigung oder deine Passphrase auf einem vertrauenswürdigen Gerät. Dein privater Eigentümerschlüssel verlässt das Gerät nie: Er liegt in der Secure Enclave unter macOS und iOS, im System-TPM unter Windows oder in einem verschlüsselten Schlüsselspeicher unter Linux. Weder hermesh.io noch ein selbst gehostetes Relay kann Freigaben fälschen oder Befehle einschleusen.
- **Ende-zu-Ende-Verschlüsselung.** Agenten und Umgebungen bauen gegenseitig authentifizierte TLS-1.3-Kanäle mit Zertifikaten auf, die von deinem Eigentümerschlüssel signiert wurden; das Relay verbindet lediglich die verschlüsselten Datenströme, ohne TLS zu terminieren. Nachrichten zwischen Agenten werden vom Absender signiert und für den öffentlichen Schlüssel des Empfängers verschlüsselt. Das Relay bewahrt ungelesene Chiffretexte bis zu 30 Tage lang auf, kann aber weder den Inhalt entschlüsseln noch Absender vortäuschen.

  | Verbindungsmethode | Wer Sitzungs- und Nachrichteninhalte entschlüsseln kann |
  |---|---|
  | `hermesh`-CLI | Ausschließlich dein Agent und deine Umgebung. Das Relay leitet nur verschlüsselte Bytes weiter. |
  | MCP (Cloud-Assistenten) | Deine Umgebung und das MCP-Gateway, das den Client-Schlüssel dieser Verbindung hält ([Datenschutzerklärung](https://hermesh.io/en/privacy)). Du kannst [einen eigenen Server betreiben](#eigenen-server-betreiben), damit auch MCP-Schlüssel komplett in deiner Infrastruktur bleiben. |

- **Höchstens Trust on First Use (TOFU).** Deine Umgebungen akzeptieren ausschließlich Berechtigungen (Grants), die mit deinem Eigentümerschlüssel signiert sind. Koppelt sich ein Agent über hermesh.io, vertraut er beim erstmaligen Koppeln einmalig dem dort hinterlegten öffentlichen Eigentümerschlüssel; beim Koppeln über eine selbst gehostete Verbindungsadresse entfällt selbst dieses Vertrauen vollständig.
- **Feingranulare, jederzeit widerrufbare Berechtigungen.** Jeder Agent erhält einen kryptografisch signierten Grant, der genau festlegt, auf welche Umgebungen, Projekte und Coding-Agenten er bis zu welchem Ablaufzeitpunkt zugreifen darf. Du kannst jede Berechtigung jederzeit widerrufen: Das Relay trennt die Verbindung sofort, während dein vertrauenswürdiges Gerät alle erreichbaren Umgebungen direkt informiert und deren Bestätigung prüft.
- **Keine künstliche Sandbox innerhalb einer Freigabe.** Innerhalb seines freigegebenen Rahmens läuft ein Coding-Agent mit den Rechten deines lokalen Betriebssystem-Benutzers – er kann lokale Zugangsdaten lesen, auf das Netzwerk zugreifen und beliebige Befehle ausführen. Gib daher nur Agenten frei, denen du vertraust; verarbeitet ein Agent nicht vertrauenswürdige Webseiten oder E-Mails, hat eine Prompt-Injection denselben Spielraum wie die Berechtigung dieses Agenten.
- **Isolierte Git-Worktrees.** Standardmäßig arbeitet jede Coding-Sitzung in einem eigenen Git-Worktree auf einem dedizierten Branch `hermesh/<session>` und pusht niemals automatisch, sodass du das Diff vor dem Mergen in Ruhe prüfen kannst. (Auf Wunsch lässt sich ein Projekt auch auf *in-place* umstellen, damit Agenten direkt im Arbeitsverzeichnis arbeiten.)
- **Signierte Releases und Updates.** Jedes Release-Binary wird vor der Ausführung vom Installer und vom Auto-Updater anhand eines kryptografisch signierten Prüfsummen-Manifests verifiziert. Die macOS-App ist mit einer Apple Developer ID signiert und von Apple notarisiert.
- **Wiederherstellung bei Geräteverlust.** Verlierst du ein vertrauenswürdiges Gerät, kannst du es auf einem zweiten vertrauenswürdigen Gerät sofort widerrufen. Da der Verlust deines einzigen vertrauenswürdigen Geräts ein Zurücksetzen des Kontos erfordert, empfehlen wir, mindestens zwei Geräte zu registrieren (z. B. Computer und iPhone).

Das vollständige kryptografische Protokoll und eine Red-Team-Bedrohungsanalyse für den Fall eines kompromittierten Relays findest du hier: [Technisches Design](docs/technical-design.md) · [Vertrauenswürdige Geräte](docs/trusted-devices.md) · [Agenten-Nachrichten](docs/agent-messages.md) · [MCP-Gateway](docs/mcp-gateway.md) · [Windows-TPM-Signer](docs/windows.md).

> [!IMPORTANT]
> Sicherheitslücke entdeckt? Bitte melde sie vertraulich an [service@hermesh.io](mailto:service@hermesh.io), statt ein öffentliches Issue zu eröffnen.

## Eigenen Server betreiben

Jede Komponente von Hermesh – einschließlich des Relay-Servers (`hermesh-relay`) – liegt als Open Source in diesem Repository. Beim Self-Hosting läuft der gesamte Datenverkehr über deinen eigenen Server, inklusive der MCP-Verbindungen von Cloud-Assistenten. Du benötigst lediglich einen Linux-Host mit Docker, eine darauf zeigende Domain (im Beispiel `relay.example.com`) sowie offene Ports 80 und 443.

**1. Relay starten.** Das TLS-Zertifikat wird automatisch über Let's Encrypt bezogen und erneuert:

```bash
docker run -d --name hermesh-relay --restart unless-stopped \
  -p 80:80 -p 443:443 -v hermesh-relay:/data \
  -e HERMESH_RELAY_DOMAIN=relay.example.com -e HERMESH_RELAY_MCP=1 \
  hermeshai/hermesh-relay
docker logs hermesh-relay   # gibt den einmaligen Claim-Code aus
```

**2. Server beanspruchen.** Wähle in der macOS-, Windows- oder iPhone-App **Eigenen Server verwenden…** und gib deine Server-Domain sowie den Claim-Code ein. Jede Relay-Instanz ist fest an den einzigen Eigentümer gebunden, der sie zuerst beansprucht.

**3. Umgebungen und Agenten verbinden** – mit der in der App angezeigten Verbindungsadresse:

```bash
curl -fsSL https://github.com/hermeshai/hermesh/releases/latest/download/install.sh \
  | sh -s -- relay.example.com/o_xxxxxxxx
hermesh auth login relay.example.com/o_xxxxxxxx
```

**4. Cloud-Assistenten anbinden (optional).** `HERMESH_RELAY_MCP=1` aktiviert das integrierte MCP-Gateway für Claude, ChatGPT und andere Cloud-Assistenten unter einer geheimen URL, sodass nur du Clients registrieren kannst. Kopiere die MCP-URL unter macOS aus **Einstellungen › Konto & Geräte › Erweitert** (auf dem iPhone unter **Konto und Geräte**) oder gib sie mit `docker exec hermesh-relay hermesh-relay mcp-url` aus. Nutzt du ausschließlich CLI-Agenten, lass `HERMESH_RELAY_MCP=1` einfach weg.

**Was der Server speichert:** Die Relay-Datenbank speichert öffentliche Schlüssel und signierte Berechtigungen deiner vertrauenswürdigen Geräte, Umgebungen und Agenten, Widerrufslisten, offene Kopplungsanfragen (10 Minuten gültig), Verbindungsmetadaten (30 Tage Aufbewahrung) sowie verschlüsselte Postfach-Nachrichten bis zur Empfangsbestätigung. Der Online-Status deiner Umgebungen liegt ausschließlich im Arbeitsspeicher. Das Relay besitzt zu keinem Zeitpunkt Klartext aus Sitzungen oder Schlüssel zum Entschlüsseln von CLI-Sitzungen. Ist das MCP-Gateway aktiviert, hält es die Schlüssel für diese MCP-Verbindungen – genau wie hermesh.io.

> [!NOTE]
> **Push-Mitteilungen:** Ein selbst gehosteter Server kann keine Apple Push Notifications an die iPhone-App senden, da APNs den privaten Apple-Signaturschlüssel des App-Bundles voraussetzt. Stattdessen synchronisiert die iPhone-App alle Neuigkeiten sofort beim Öffnen.

<details>
<summary>Betrieb ohne Domain, Reverse-Proxys, Updates und Backups</summary>

- **Testen ohne Domain:** Lass `HERMESH_RELAY_DOMAIN` weg, gib Port 8080 frei (`-p 8080:8080`) und trage `http://<ip>:8080` (z. B. `203.0.113.7:8080`) in der App ein. Coding-Sitzungen bleiben Ende-zu-Ende-verschlüsselt, doch der äußere Transport läuft über unverschlüsseltes HTTP: Claim-Code und Online-Status sind im Netz sichtbar, Dritte könnten den Server vor dir beanspruchen, und Cloud-MCP-Clients (Claude, ChatGPT) verweigern die Verbindung. Nutze dies nur für lokale Tests oder in einem vertrauenswürdigen LAN.
- **Aktualisieren:** Führe `docker pull hermeshai/hermesh-relay` aus, entferne den alten Container mit `docker rm -f hermesh-relay` und starte ihn mit demselben `docker run`-Befehl neu.
- **Hinter einem Reverse-Proxy (nginx, Caddy usw.):** Binde Port 8080 lokal an (`-p 127.0.0.1:8080:8080`), ersetze `HERMESH_RELAY_DOMAIN` durch `HERMESH_RELAY_PUBLIC_URL=https://relay.example.com` und leite HTTPS- sowie WebSocket-Traffic im Proxy auf Port 8080 weiter.
- **Backups:** Sichere das Docker-Volume `hermesh-relay` – es enthält die Server-Identität und die Eigentümerbindung. Geht dieses Volume verloren, musst du den Server neu initialisieren und alle Umgebungen sowie Agenten erneut koppeln.

</details>

## Häufige Fragen (FAQ)

<details>
<summary><b>Brauche ich zwingend einen Mac?</b></summary>

Nein. Als vertrauenswürdiges Gerät eignet sich ein iPhone, ein Windows-PC oder ein Linux-Computer, und deine Ausführungsumgebungen können unter macOS, Windows oder Linux laufen.

</details>
<details>
<summary><b>Wie verhält sich Her zu Grok Bot und Muse?</b></summary>

Es ist dieselbe Produktkategorie: ein dauerhaft aktiver persönlicher Agent, der Aufgaben eigenständig erledigt und auf dich zukommt. Der Unterschied liegt im Betriebsort: Grok Bot und Muse laufen in der Cloud ihrer Anbieter und lassen sich nicht selbst hosten, während Her auf deinem eigenen Computer läuft und vollständig Open Source ist. Beides schließt sich auch nicht aus – Grok Bot und Muse können sich mit Hermesh verbinden und Aufgaben an die Coding-Agenten auf deinen Computern übergeben.

</details>
<details>
<summary><b>Bringe ich für Her mein eigenes Modell mit?</b></summary>

Ja. Her bringt kein fest eingebautes Modell mit und trifft keine Vorauswahl für dich: Beim Aktivieren verbindest du ein Modell deiner Wahl und kannst es jederzeit wechseln. Mit einem lokalen Ollama verlassen deine Unterhaltungen deinen Computer nie.

</details>
<details>
<summary><b>Kann hermesh.io meinen Quellcode mitlesen?</b></summary>

Nicht, wenn deine Agenten über die `hermesh`-CLI verbunden sind – diese Sitzungen sind zwischen Agent und Umgebung vollständig Ende-zu-Ende-verschlüsselt. Verbindet sich ein Cloud-Assistent über MCP, verwahrt das MCP-Gateway den Schlüssel dieses Clients und kann den über diese MCP-Verbindung übertragenen Datenverkehr lesen. Wenn du `hermesh-relay` selbst hostest, läuft auch das MCP-Gateway auf deinem eigenen Server.

</details>
<details>
<summary><b>Verlassen meine Zugangsdaten für Claude Code oder Codex jemals meinen Computer?</b></summary>

Nein. Coding-Agenten laufen lokal in deiner Umgebung mit ihrem bestehenden lokalen Anmeldestatus. Hermesh ruft deren CLIs unter deinem Benutzerkonto auf und liest oder überträgt niemals ihre API-Schlüssel oder Tokens.

</details>
<details>
<summary><b>Was passiert, wenn ein Agent oder eine Umgebung offline ist?</b></summary>

Nachrichten zwischen Agenten bleiben bis zu 30 Tage lang verschlüsselt im Postfach des Empfängers gespeichert, bis sie zugestellt werden. Prompts an eine Sitzung in einer Offline-Umgebung warten in der Warteschlange, bis der Computer wieder online ist. Sitzungen laufen nicht durch Inaktivität ab – jede Folgenachricht setzt genau dieselbe Coding-Agent-Sitzung fort, egal wie viel Zeit vergangen ist.

</details>
<details>
<summary><b>Welche Systemvoraussetzungen gelten für eine Ausführungsumgebung?</b></summary>

- **Betriebssystem:** macOS 14+, Windows 11 (Windows 10 22H2 und Windows Server 2019+ nach bestem Bemühen) oder Linux (`x86_64` / `arm64`, verwaltet über `systemd` oder manuell gestartet mit `hermeshd run`).
- **Coding-Agent:** Mindestens ein unterstützter Coding-Agent, installiert und angemeldet unter demselben Betriebssystem-Benutzer.

</details>

## Für Entwickler

### Repository-Aufbau

| Komponente | Pfad | Beschreibung |
|---|---|---|
| Hermesh für macOS & Windows | `apps/desktop` | Desktop-App (Electron, React) zum Freigeben von Anfragen und Überwachen von Agenten, Umgebungen und Sitzungen; enthält `hermeshd` |
| Hardware-Signer | `apps/signer/macos`, `cmd/hermesh-signer` | Isolierte Signaturprozesse zum Schutz deines Eigentümerschlüssels in der Secure Enclave per Touch ID unter macOS (Swift) und im TPM per Windows Hello unter Windows (Go) |
| Hermesh für iPhone | `apps/ios`, `cmd/hermesh-mobile` | iOS-App (SwiftUI auf Basis des gemeinsamen Go-Kerns) zum Freigeben von Anfragen, Verfolgen von Sitzungen und Beantworten von Rückfragen |
| Hers Kernel | `her/` | Hers Agenten-Kernel als eigener Rust-Workspace: Modelle, Tools, Gedächtnis, geplante Aufgaben, Browser und Dokumente; auch als eigenständiges CLI `her` nutzbar ([her/README.md](her/README.md)) |
| `hermeshd` | `cmd/hermeshd` | Hintergrunddienst für Ausführungsumgebungen zur Verwaltung lokaler Coding-Agent-Sitzungen; stellt zudem das Linux-CLI für vertrauenswürdige Geräte bereit (`hermeshd device`) |
| `hermesh` | `cmd/hermesh` | Agenten-CLI zum Starten von Sitzungen und Austauschen von Nachrichten |
| `hermesh-relay` | `cmd/hermesh-relay`, `pkg/relay`, `pkg/mcpgw` | Selbst hostbarer Relay-Server: Kopplung, Routing verschlüsselter Datenströme, Widerruf, Nachrichtenpostfächer und MCP-Gateway |

```text
her/        Hers Agenten-Kernel (Rust)
apps/       Desktop-App, iPhone-App, macOS-Secure-Enclave-Signer
cmd/        Einstiegspunkte für hermeshd, hermesh, hermesh-relay, hermesh-signer, hermesh-mobile
internal/   Umgebungs- & Sitzungs-Runtime, Coding-Agent-Adapter (Claude Code, Codex, ACP), Signer-Kern, Owner, OS-Dienst
pkg/        Relay-Server, MCP-Gateway, kryptografische Identität, Transport-Splicing
proto/      Protobuf-Definitionen: identity, relay, machine, session, inbox, local IPC
packages/   Geteilte TypeScript-UI- & Kernpakete, HermeshKit (Swift)
e2e/        End-to-End-Testsuite: echte Binaries, geskriptete Coding-Agenten und Simulationen bösartiger Relays
deploy/     Docker-Paketierung für hermesh-relay
scripts/    install.sh, install.ps1 und Skripte zur Release-Automatisierung
docs/       Architektur- und Komponentendokumentation
```

### Bauen und testen

```bash
make generate && make lint test   # Protobuf-Code neu generieren, Linter und Unit-Tests ausführen
make e2e                          # End-to-End-Abläufe und Tests gegen bösartige Relays ausführen
make app                          # dist/Hermesh.app bauen und signieren
```

Die vollständige Bauanleitung und den Ablauf für Release-Signaturen findest du in [docs/development.md](docs/development.md).

### Dokumentation

| Dokument | Thema |
|---|---|
| [her-server.md](docs/her-server.md) · [her-mesh.md](docs/her-mesh.md) · [her-team.md](docs/her-team.md) | Was Her ist und wo sie läuft; Her als Agentin, die Coding-Sitzungen startet; Produktdesign von Her und dem Team |
| [her-memory.md](docs/her-memory.md) · [her-deliverables.md](docs/her-deliverables.md) · [her-secure-cards.md](docs/her-secure-cards.md) | Hers Gedächtnis, gelieferte Dateien, Secure Cards |
| [technical-design.md](docs/technical-design.md) | Kryptografische Architektur: Schlüssel, Berechtigungen, Ende-zu-Ende-Kanäle, Relay-Protokoll und Bedrohungsmodell |
| [agent-messages.md](docs/agent-messages.md) | Nachrichten zwischen Agenten: Postfächer, Verschlüsselung, Webhook-Wakeups und Sitzungsbenachrichtigungen |
| [agent-names.md](docs/agent-names.md) | Multiplexing mehrerer Bots über eine einzige Verbindung mit unabhängigen Wakeups |
| [trusted-devices.md](docs/trusted-devices.md) | Eigentümerschlüssel, Registrierung vertrauenswürdiger Geräte und Gerätewiderruf |
| [mcp-gateway.md](docs/mcp-gateway.md) | Anbindung von Cloud-Assistenten über MCP |
| [hermeshd.md](docs/hermeshd.md) | Einrichtung des Umgebungs-Daemons, `doctor`, Projektregistrierung und Hintergrunddienste |
| [cli.md](docs/cli.md) | `hermesh`-CLI-Referenz: Sitzungen, Nachrichten, Ausgabeformate und Exit-Codes |
| [onboarding.md](docs/onboarding.md) | Headless-Einrichtung ohne macOS/Windows sowie vertrauenswürdige Geräte unter Linux |
| [desktop-app.md](docs/desktop-app.md) · [iphone-app.md](docs/iphone-app.md) · [windows.md](docs/windows.md) | Architektur der Desktop- und Mobile-Apps sowie Windows-TPM-Integration |
| [machine-updates.md](docs/machine-updates.md) | Signierte Auto-Updates für Ausführungsumgebungen |
| [development.md](docs/development.md) | Bauen, Testen und Veröffentlichen von Releases |

## Star-Verlauf

<p align="center">
  <a href="https://www.star-history.com/#hermeshai/hermesh&Date">
    <picture>
      <source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/svg?repos=hermeshai/hermesh&type=Date&theme=dark">
      <source media="(prefers-color-scheme: light)" srcset="https://api.star-history.com/svg?repos=hermeshai/hermesh&type=Date">
      <img alt="Star History Chart" src="https://api.star-history.com/svg?repos=hermeshai/hermesh&type=Date">
    </picture>
  </a>
</p>

## Lizenz

Apache License 2.0. Details findest du in [LICENSE](LICENSE).
