import Foundation
import HermeshProto

public enum HerProviderInstallKind: String, Equatable, Sendable {
    case install
    case fixManaged = "fix_managed"
    case fixBroken = "fix_broken"
}

public enum HerProviderInstallPhase: String, Equatable, Sendable {
    case running
    case attention
    case failed
    case done

    public var isActive: Bool {
        self == .running || self == .attention
    }
}

/// Whether Her on the target environment itself is running with a ready model,
/// so she can execute shell commands directly there to install or repair a provider CLI.
public func canAskHerToInstall(machine: Hermesh_Local_V1_Machine?) -> Bool {
    guard let machine, machine.local || machine.online else { return false }
    let her = (machine.hasStatus && machine.status.hasHer) ? machine.status.her : (machine.hasHer ? machine.her : nil)
    guard let her else { return false }
    return her.enabled && her.running && her.modelReady && her.error.isEmpty
}

/// Basic progress phase of a linked Her install conversation for a settings row.
public func herProviderInstallPhase(session: Session?) -> HerProviderInstallPhase? {
    guard let session, session.status != .archived else { return nil }
    if session.status == .waitingInput || session.isQueuePaused { return .attention }
    if session.isFailed { return .failed }
    if session.isActive { return .running }
    return .done
}

public func linkedHerInstallKey(machineID: String, agent: String) -> String {
    "\(machineID)\0\(agent)"
}

/// Builds a clear, self-contained prompt for a new Her conversation to install or repair an agent provider CLI.
public func herProviderInstallPrompt(
    kind: HerProviderInstallKind,
    agent: String,
    machineName: String,
    docURL: String? = nil,
    packageSpec: String? = nil,
    failureDetail: String? = nil,
    loginCmd: String? = nil,
    locale: String = Locale.preferredLanguages.first ?? "en"
) -> String {
    let title = agentTitle(agent)
    let lower = locale.lowercased()
    let env = machineName.trimmingCharacters(in: .whitespacesAndNewlines)
    let doc = docURL?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
    let detail = failureDetail?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
    let pkg = packageSpec?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
    let login = loginCmd?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""

    if lower.hasPrefix("zh") {
        var parts: [String] = []
        switch kind {
        case .fixManaged:
            let envPart = env.isEmpty ? "" : "（\(env)）"
            let pkgPart = pkg.isEmpty ? "" : "（npm 包 \(pkg)）"
            let detailPart = detail.isEmpty ? "" : "：\(detail)"
            parts.append("在当前环境\(envPart)自动安装 \(title)\(pkgPart) 时失败\(detailPart)。")
            parts.append("请帮我排查并修复缺少的依赖或环境问题，完成 \(title) 命令行工具的安装。")
        case .fixBroken:
            let envPart = env.isEmpty ? "" : "（\(env)）"
            let detailPart = detail.isEmpty ? "" : "：\(detail)"
            let docPart = doc.isEmpty ? "" : "（官方文档：\(doc)）"
            parts.append("当前环境\(envPart)上的 \(title) 命令行工具目前无法正常运行\(detailPart)。")
            parts.append("请帮我排查并配置好 \(title) 的命令行工具\(docPart)。")
        case .install:
            let envPart = env.isEmpty ? "" : "（\(env)）"
            let docPart = doc.isEmpty ? "" : "，参考官方文档：\(doc)"
            parts.append("请帮我在当前环境\(envPart)安装 \(title) 命令行工具\(docPart)。")
        }
        parts.append("安装完成后请确认可执行文件在默认 PATH 中可用并检查 --version 输出。")
        if !login.isEmpty {
            parts.append("如果还需要账号登录，完成后提醒我运行 `\(login)`。")
        }
        return parts.joined()
    }

    if lower.hasPrefix("ja") {
        var parts: [String] = []
        switch kind {
        case .fixManaged:
            let envPart = env.isEmpty ? "" : "（\(env)）"
            let pkgPart = pkg.isEmpty ? "" : "（npmパッケージ \(pkg)）"
            let detailPart = detail.isEmpty ? "" : "：\(detail)"
            parts.append("この環境\(envPart)で\(title)\(pkgPart)の自動インストールに失敗しました\(detailPart)。")
            parts.append("不足している依存関係や環境の問題を診断・修復し、\(title) CLIのインストールを完了してください。")
        case .fixBroken:
            let envPart = env.isEmpty ? "" : "（\(env)）"
            let detailPart = detail.isEmpty ? "" : "：\(detail)"
            let docPart = doc.isEmpty ? "" : "（公式ドキュメント：\(doc)）"
            parts.append("この環境\(envPart)上の\(title) CLIが現在正常に動作していません\(detailPart)。")
            parts.append("原因を調査して\(title) CLIをセットアップしてください\(docPart)。")
        case .install:
            let envPart = env.isEmpty ? "" : "（\(env)）"
            let docPart = doc.isEmpty ? "" : "（公式ドキュメント：\(doc)）"
            parts.append("この環境\(envPart)に\(title) CLIをインストールしてください\(docPart)。")
        }
        parts.append("インストール後は、実行ファイルがデフォルトのPATHで利用可能であることを確認し、--versionの出力をチェックしてください。")
        if !login.isEmpty {
            parts.append("その後にアカウントへのサインインが必要な場合は、`\(login)` を実行するよう案内してください。")
        }
        return parts.joined()
    }

    if lower.hasPrefix("ko") {
        var parts: [String] = []
        switch kind {
        case .fixManaged:
            let envPart = env.isEmpty ? "" : "(\(env))"
            let pkgPart = pkg.isEmpty ? "" : "(npm 패키지 \(pkg))"
            let detailPart = detail.isEmpty ? "" : ": \(detail)"
            parts.append("현재 환경\(envPart)에서 \(title)\(pkgPart) 자동 설치에 실패했습니다\(detailPart).")
            parts.append("누락된 필수 구성 요소나 환경 문제를 진단하고 해결한 뒤 \(title) CLI 설치를 완료해 주세요.")
        case .fixBroken:
            let envPart = env.isEmpty ? "" : "(\(env))"
            let detailPart = detail.isEmpty ? "" : ": \(detail)"
            let docPart = doc.isEmpty ? "" : " (공식 문서: \(doc))"
            parts.append("현재 환경\(envPart)의 \(title) CLI가 정상적으로 실행되지 않습니다\(detailPart).")
            parts.append("원인을 파악하고 \(title) CLI를 설정해 주세요\(docPart).")
        case .install:
            let envPart = env.isEmpty ? "" : "(\(env))"
            let docPart = doc.isEmpty ? "" : " (공식 설치 문서: \(doc))"
            parts.append("현재 환경\(envPart)에 \(title) CLI를 설치해 주세요\(docPart).")
        }
        parts.append("설치 후에는 기본 PATH에서 실행 파일을 사용할 수 있는지 확인하고 --version 출력을 점검해 주세요.")
        if !login.isEmpty {
            parts.append("이후 계정 로그인이 필요하면 `\(login)` 명령을 실행하도록 알려 주세요.")
        }
        return parts.joined(separator: " ")
    }

    if lower.hasPrefix("de") {
        var parts: [String] = []
        switch kind {
        case .fixManaged:
            let envPart = env.isEmpty ? "" : " (\(env))"
            let pkgPart = pkg.isEmpty ? "" : " (npm-Paket \(pkg))"
            let detailPart = detail.isEmpty ? "" : ": \(detail)"
            parts.append("Die automatische Installation von \(title)\(pkgPart) auf dieser Umgebung\(envPart) ist fehlgeschlagen\(detailPart).")
            parts.append("Bitte analysiere und behebe die fehlenden Abhängigkeiten oder das Umgebungsproblem und installiere anschließend die \(title)-CLI.")
        case .fixBroken:
            let envPart = env.isEmpty ? "" : " (\(env))"
            let detailPart = detail.isEmpty ? "" : ": \(detail)"
            let docPart = doc.isEmpty ? "" : " (offizielle Dokumentation: \(doc))"
            parts.append("Die \(title)-CLI auf dieser Umgebung\(envPart) lässt sich derzeit nicht ausführen\(detailPart).")
            parts.append("Bitte prüfe die Ursache und richte die \(title)-CLI ein\(docPart).")
        case .install:
            let envPart = env.isEmpty ? "" : " (\(env))"
            let docPart = doc.isEmpty ? "" : " gemäß der offiziellen Anleitung: \(doc)"
            parts.append("Bitte installiere die \(title)-CLI auf dieser Umgebung\(envPart)\(docPart).")
        }
        parts.append("Prüfe nach der Installation, ob die ausführbare Datei im Standard-PATH verfügbar ist, und kontrolliere die Ausgabe von --version.")
        if !login.isEmpty {
            parts.append("Falls danach eine Anmeldung erforderlich ist, erinnere mich daran, `\(login)` auszuführen.")
        }
        return parts.joined(separator: " ")
    }

    var parts: [String] = []
    switch kind {
    case .fixManaged:
        let envPart = env.isEmpty ? "" : " (\(env))"
        let pkgPart = pkg.isEmpty ? "" : " (npm package \(pkg))"
        let detailPart = detail.isEmpty ? "" : ": \(detail)"
        parts.append("Automatic installation of \(title)\(pkgPart) failed on this environment\(envPart)\(detailPart).")
        parts.append("Please diagnose and fix the missing prerequisites or environment issue, then install the \(title) CLI.")
    case .fixBroken:
        let envPart = env.isEmpty ? "" : " (\(env))"
        let detailPart = detail.isEmpty ? "" : ": \(detail)"
        let docPart = doc.isEmpty ? "" : " (official docs: \(doc))"
        parts.append("The \(title) CLI on this environment\(envPart) cannot currently run\(detailPart).")
        parts.append("Please diagnose and set up the \(title) CLI\(docPart).")
    case .install:
        let envPart = env.isEmpty ? "" : " (\(env))"
        let docPart = doc.isEmpty ? "" : " following the official installation docs: \(doc)"
        parts.append("Please install the \(title) CLI on this environment\(envPart)\(docPart).")
    }
    parts.append("After installation, verify the executable is available on the default PATH and check its --version output.")
    if !login.isEmpty {
        parts.append("If sign-in is needed afterward, remind me to run `\(login)`.")
    }
    return parts.joined(separator: " ")
}
