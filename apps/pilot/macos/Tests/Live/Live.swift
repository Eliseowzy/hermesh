// Live end-to-end run against a configured realtime service. Not part of CI.
// Operates this Mac for real: keep hands off the mouse and keyboard while it runs.
// Usage:
//   DASHSCOPE_API_KEY=... Tests/Live/run.sh "找一下阿里巴巴云计算的新闻"
//   PILOT_SERVICE=openai OPENAI_API_KEY=... PILOT_TRACE_DIR=/tmp/pilot-traces Tests/Live/run.sh "找一下阿里巴巴云计算的新闻"
//   PILOT_SERVICE=gemini GEMINI_API_KEY=... PILOT_TRACE_DIR=/tmp/pilot-traces Tests/Live/run.sh "找一下阿里巴巴云计算的新闻"
import AppKit
import PilotCore

@main @MainActor enum Live {
    private static func resolveService(_ raw: String?) -> Service? {
        switch (raw ?? "qwen").trimmingCharacters(in: .whitespacesAndNewlines).lowercased() {
        case "", "qwen", "dashscope": .qwen
        case "openai", "gpt": .openAI
        case "gemini", "google": .gemini
        default: nil
        }
    }

    private static func resolveKey(for service: Service, env: [String: String]) -> String? {
        let candidates: [String] = switch service {
        case .qwen: ["PILOT_API_KEY", "DASHSCOPE_API_KEY"]
        case .openAI: ["PILOT_API_KEY", "OPENAI_API_KEY"]
        case .gemini: ["PILOT_API_KEY", "GEMINI_API_KEY", "GOOGLE_API_KEY"]
        }
        return candidates.compactMap { env[$0]?.trimmingCharacters(in: .whitespacesAndNewlines) }.first { !$0.isEmpty }
    }

    static func main() async {
        let env = ProcessInfo.processInfo.environment
        guard CommandLine.arguments.count == 2,
              let service = resolveService(env["PILOT_SERVICE"]),
              let key = resolveKey(for: service, env: env) else {
            print("usage: [PILOT_SERVICE=qwen|openai|gemini] [PILOT_MODEL=...] [PILOT_TRACE_DIR=...] <API_KEY>=... live <goal>")
            exit(2)
        }
        guard AXIsProcessTrusted(), CGPreflightScreenCaptureAccess() else { print("FAIL permissions"); exit(12) }

        var profile = Profile()
        profile.service = service
        profile.model = env["PILOT_MODEL"].flatMap { $0.isEmpty ? nil : $0 } ?? service.model
        if let region = env["PILOT_REGION"], !region.isEmpty { profile.region = region }
        if let workspace = env["PILOT_WORKSPACE"], !workspace.isEmpty { profile.workspace = workspace }

        let goal = CommandLine.arguments[1]
        print("MODEL \(profile.service.rawValue) · \(profile.model)")
        var recorder: RunRecorder?
        if let traceDir = env["PILOT_TRACE_DIR"], !traceDir.isEmpty {
            let store = RunStore(root: URL(fileURLWithPath: traceDir))
            recorder = try? RunRecorder(store: store, goal: goal, profile: profile)
            if recorder != nil { print("TRACE_DIR \(traceDir)") }
        }

        do {
            let transport = try Transport(profile: profile, key: key)
            defer { transport.close() }
            let started = Date()
            let pilot = Operator(conversation: transport, hands: Desktop(), eyes: Screen(), seconds: 300)
            pilot.history = recorder
            pilot.progress = { step, text in print(String(format: "%5.1fs", Date().timeIntervalSince(started)), "step \(step):", text) }
            pilot.ask = { question in print("ASK", question); return nil }
            let outcome = try await pilot.run(.text(goal))
            print(String(format: "DONE in %.0fs", Date().timeIntervalSince(started)))
            switch outcome {
            case .answer(let text):
                recorder?.end("已完成", text)
                print("ANSWER", text)
            case .finished(let message, let card):
                recorder?.end("已完成", message)
                print("FINISH", message)
                if let card { print(card.title ?? ""); card.items.enumerated().forEach { print(" \($0.offset + 1).", $0.element) } }
            }
            exit(0)
        } catch {
            recorder?.end("失败", String(describing: error))
            print("FAIL", error); exit(1)
        }
    }
}
