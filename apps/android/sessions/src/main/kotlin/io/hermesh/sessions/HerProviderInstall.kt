package io.hermesh.sessions

import hermesh.local.v1.Local
import hermesh.session.v1.SessionOuterClass.SessionStatus
import java.util.Locale

// A port of HermeshSessions/HerProviderInstall.swift.

enum class HerProviderInstallKind(val raw: String) { Install("install"), FixManaged("fix_managed"), FixBroken("fix_broken") }

enum class HerProviderInstallPhase(val raw: String) {
    Running("running"), Attention("attention"), Failed("failed"), Done("done");

    val isActive get() = this == Running || this == Attention
}

/**
 * Whether Her on the target environment itself is running with a ready model, so she can execute shell commands
 * directly there to install or repair a provider CLI.
 */
fun canAskHerToInstall(machine: Local.Machine?): Boolean {
    if (machine == null || !(machine.local || machine.online)) return false
    val her = if (machine.hasStatus() && machine.status.hasHer()) machine.status.her else if (machine.hasHer()) machine.her else return false
    return her.enabled && her.running && her.modelReady && her.error.isEmpty()
}

/** Basic progress phase of a linked Her install conversation for a settings row. */
fun herProviderInstallPhase(session: Session?): HerProviderInstallPhase? {
    if (session == null || session.status == SessionStatus.SESSION_STATUS_ARCHIVED) return null
    if (session.status == SessionStatus.SESSION_STATUS_WAITING_INPUT || session.isQueuePaused) return HerProviderInstallPhase.Attention
    if (session.isFailed) return HerProviderInstallPhase.Failed
    if (session.isActive) return HerProviderInstallPhase.Running
    return HerProviderInstallPhase.Done
}

fun linkedHerInstallKey(machineId: String, agent: String) = "$machineId\u0000$agent"

/** Builds a clear, self-contained prompt for a new Her conversation to install or repair an agent provider CLI. */
fun herProviderInstallPrompt(
    kind: HerProviderInstallKind,
    agent: String,
    machineName: String,
    docUrl: String? = null,
    packageSpec: String? = null,
    failureDetail: String? = null,
    loginCmd: String? = null,
    locale: String = Locale.getDefault().toLanguageTag(),
): String {
    val title = agentTitle(agent)
    val lower = locale.lowercase()
    val env = machineName.trim()
    val doc = docUrl?.trim() ?: ""
    val detail = failureDetail?.trim() ?: ""
    val pkg = packageSpec?.trim() ?: ""
    val login = loginCmd?.trim() ?: ""

    if (lower.startsWith("zh")) {
        val parts = mutableListOf<String>()
        when (kind) {
            HerProviderInstallKind.FixManaged -> {
                val envPart = if (env.isEmpty()) "" else "（$env）"
                val pkgPart = if (pkg.isEmpty()) "" else "（npm 包 $pkg）"
                val detailPart = if (detail.isEmpty()) "" else "：$detail"
                parts.add("在当前环境${envPart}自动安装 ${title}$pkgPart 时失败$detailPart。")
                parts.add("请帮我排查并修复缺少的依赖或环境问题，完成 $title 命令行工具的安装。")
            }
            HerProviderInstallKind.FixBroken -> {
                val envPart = if (env.isEmpty()) "" else "（$env）"
                val detailPart = if (detail.isEmpty()) "" else "：$detail"
                val docPart = if (doc.isEmpty()) "" else "（官方文档：$doc）"
                parts.add("当前环境${envPart}上的 $title 命令行工具目前无法正常运行$detailPart。")
                parts.add("请帮我排查并配置好 $title 的命令行工具$docPart。")
            }
            HerProviderInstallKind.Install -> {
                val envPart = if (env.isEmpty()) "" else "（$env）"
                val docPart = if (doc.isEmpty()) "" else "，参考官方文档：$doc"
                parts.add("请帮我在当前环境${envPart}安装 $title 命令行工具$docPart。")
            }
        }
        parts.add("安装完成后请确认可执行文件在默认 PATH 中可用并检查 --version 输出。")
        if (login.isNotEmpty()) {
            parts.add("如果还需要账号登录，完成后提醒我运行 `$login`。")
        }
        return parts.joinToString("")
    }

    if (lower.startsWith("ja")) {
        val parts = mutableListOf<String>()
        when (kind) {
            HerProviderInstallKind.FixManaged -> {
                val envPart = if (env.isEmpty()) "" else "（$env）"
                val pkgPart = if (pkg.isEmpty()) "" else "（npmパッケージ $pkg）"
                val detailPart = if (detail.isEmpty()) "" else "：$detail"
                parts.add("この環境${envPart}で${title}${pkgPart}の自動インストールに失敗しました$detailPart。")
                parts.add("不足している依存関係や環境の問題を診断・修復し、$title CLIのインストールを完了してください。")
            }
            HerProviderInstallKind.FixBroken -> {
                val envPart = if (env.isEmpty()) "" else "（$env）"
                val detailPart = if (detail.isEmpty()) "" else "：$detail"
                val docPart = if (doc.isEmpty()) "" else "（公式ドキュメント：$doc）"
                parts.add("この環境${envPart}上の$title CLIが現在正常に動作していません$detailPart。")
                parts.add("原因を調査して$title CLIをセットアップしてください$docPart。")
            }
            HerProviderInstallKind.Install -> {
                val envPart = if (env.isEmpty()) "" else "（$env）"
                val docPart = if (doc.isEmpty()) "" else "（公式ドキュメント：$doc）"
                parts.add("この環境${envPart}に$title CLIをインストールしてください$docPart。")
            }
        }
        parts.add("インストール後は、実行ファイルがデフォルトのPATHで利用可能であることを確認し、--versionの出力をチェックしてください。")
        if (login.isNotEmpty()) {
            parts.add("その後にアカウントへのサインインが必要な場合は、`$login` を実行するよう案内してください。")
        }
        return parts.joinToString("")
    }

    if (lower.startsWith("ko")) {
        val parts = mutableListOf<String>()
        when (kind) {
            HerProviderInstallKind.FixManaged -> {
                val envPart = if (env.isEmpty()) "" else "($env)"
                val pkgPart = if (pkg.isEmpty()) "" else "(npm 패키지 $pkg)"
                val detailPart = if (detail.isEmpty()) "" else ": $detail"
                parts.add("현재 환경${envPart}에서 ${title}$pkgPart 자동 설치에 실패했습니다$detailPart.")
                parts.add("누락된 필수 구성 요소나 환경 문제를 진단하고 해결한 뒤 $title CLI 설치를 완료해 주세요.")
            }
            HerProviderInstallKind.FixBroken -> {
                val envPart = if (env.isEmpty()) "" else "($env)"
                val detailPart = if (detail.isEmpty()) "" else ": $detail"
                val docPart = if (doc.isEmpty()) "" else " (공식 문서: $doc)"
                parts.add("현재 환경${envPart}의 $title CLI가 정상적으로 실행되지 않습니다$detailPart.")
                parts.add("원인을 파악하고 $title CLI를 설정해 주세요$docPart.")
            }
            HerProviderInstallKind.Install -> {
                val envPart = if (env.isEmpty()) "" else "($env)"
                val docPart = if (doc.isEmpty()) "" else " (공식 설치 문서: $doc)"
                parts.add("현재 환경${envPart}에 $title CLI를 설치해 주세요$docPart.")
            }
        }
        parts.add("설치 후에는 기본 PATH에서 실행 파일을 사용할 수 있는지 확인하고 --version 출력을 점검해 주세요.")
        if (login.isNotEmpty()) {
            parts.add("이후 계정 로그인이 필요하면 `$login` 명령을 실행하도록 알려 주세요.")
        }
        return parts.joinToString(" ")
    }

    if (lower.startsWith("de")) {
        val parts = mutableListOf<String>()
        when (kind) {
            HerProviderInstallKind.FixManaged -> {
                val envPart = if (env.isEmpty()) "" else " ($env)"
                val pkgPart = if (pkg.isEmpty()) "" else " (npm-Paket $pkg)"
                val detailPart = if (detail.isEmpty()) "" else ": $detail"
                parts.add("Die automatische Installation von ${title}$pkgPart auf dieser Umgebung$envPart ist fehlgeschlagen$detailPart.")
                parts.add("Bitte analysiere und behebe die fehlenden Abhängigkeiten oder das Umgebungsproblem und installiere anschließend die $title-CLI.")
            }
            HerProviderInstallKind.FixBroken -> {
                val envPart = if (env.isEmpty()) "" else " ($env)"
                val detailPart = if (detail.isEmpty()) "" else ": $detail"
                val docPart = if (doc.isEmpty()) "" else " (offizielle Dokumentation: $doc)"
                parts.add("Die $title-CLI auf dieser Umgebung$envPart lässt sich derzeit nicht ausführen$detailPart.")
                parts.add("Bitte prüfe die Ursache und richte die $title-CLI ein$docPart.")
            }
            HerProviderInstallKind.Install -> {
                val envPart = if (env.isEmpty()) "" else " ($env)"
                val docPart = if (doc.isEmpty()) "" else " gemäß der offiziellen Anleitung: $doc"
                parts.add("Bitte installiere die $title-CLI auf dieser Umgebung${envPart}$docPart.")
            }
        }
        parts.add("Prüfe nach der Installation, ob die ausführbare Datei im Standard-PATH verfügbar ist, und kontrolliere die Ausgabe von --version.")
        if (login.isNotEmpty()) {
            parts.add("Falls danach eine Anmeldung erforderlich ist, erinnere mich daran, `$login` auszuführen.")
        }
        return parts.joinToString(" ")
    }

    val parts = mutableListOf<String>()
    when (kind) {
        HerProviderInstallKind.FixManaged -> {
            val envPart = if (env.isEmpty()) "" else " ($env)"
            val pkgPart = if (pkg.isEmpty()) "" else " (npm package $pkg)"
            val detailPart = if (detail.isEmpty()) "" else ": $detail"
            parts.add("Automatic installation of ${title}$pkgPart failed on this environment${envPart}$detailPart.")
            parts.add("Please diagnose and fix the missing prerequisites or environment issue, then install the $title CLI.")
        }
        HerProviderInstallKind.FixBroken -> {
            val envPart = if (env.isEmpty()) "" else " ($env)"
            val detailPart = if (detail.isEmpty()) "" else ": $detail"
            val docPart = if (doc.isEmpty()) "" else " (official docs: $doc)"
            parts.add("The $title CLI on this environment$envPart cannot currently run$detailPart.")
            parts.add("Please diagnose and set up the $title CLI$docPart.")
        }
        HerProviderInstallKind.Install -> {
            val envPart = if (env.isEmpty()) "" else " ($env)"
            val docPart = if (doc.isEmpty()) "" else " following the official installation docs: $doc"
            parts.add("Please install the $title CLI on this environment${envPart}$docPart.")
        }
    }
    parts.add("After installation, verify the executable is available on the default PATH and check its --version output.")
    if (login.isNotEmpty()) {
        parts.add("If sign-in is needed afterward, remind me to run `$login`.")
    }
    return parts.joinToString(" ")
}
