import Foundation
import PilotCore

struct PilotRun: Codable, Identifiable {
    struct Step: Codable {
        let elapsed: TimeInterval
        let title: String
        var frame: String?
        let tool: String?
        let arguments: String?
        let point: [Int]?
        var result: String
    }

    let id: UUID
    let started: Date
    let goal: String
    let model: String
    var status = "未正常结束"
    var steps = [Step]()
}

struct RunStore {
    static let local = RunStore(root: URL.applicationSupportDirectory.appending(path: "Her Pilot/History"))
    let root: URL

    func folder(_ run: PilotRun) -> URL { root.appending(path: run.id.uuidString) }

    func load(now: Date = Date()) throws -> [PilotRun] {
        let files = FileManager.default
        guard files.fileExists(atPath: root.path) else { return [] }
        let decoder = JSONDecoder()
        decoder.dateDecodingStrategy = .iso8601
        let cutoff = now.addingTimeInterval(-7 * 86400)
        var runs = [PilotRun]()
        for url in try files.contentsOfDirectory(at: root, includingPropertiesForKeys: [.creationDateKey]) {
            guard let id = UUID(uuidString: url.lastPathComponent) else { continue }
            let run = try? decoder.decode(PilotRun.self, from: Data(contentsOf: url.appending(path: "run.json")))
            let created = try url.resourceValues(forKeys: [.creationDateKey]).creationDate
            if (run?.started ?? created ?? now) < cutoff {
                try files.removeItem(at: url)
            } else if let run, run.id == id {
                runs.append(run)
            }
        }
        return runs.sorted { $0.started > $1.started }
    }

    func export(_ run: PilotRun, to directory: URL) throws -> URL {
        let destination = directory.appending(path: "Her Pilot - " + run.id.uuidString)
        try FileManager.default.copyItem(at: folder(run), to: destination)
        return destination
    }
}

@MainActor final class RunRecorder {
    private var run: PilotRun
    private let folder: URL
    private var frame: String?
    private var ended = false
    private(set) var failed = false

    init(store: RunStore, goal: String, profile: Profile) throws {
        run = PilotRun(id: UUID(), started: Date(), goal: goal, model: profile.service.rawValue + " · " + profile.model)
        folder = store.folder(run)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true, attributes: [.posixPermissions: 0o700])
        add("用户指令", goal)
    }

    func capture(_ jpeg: Data, extra: Bool = false) {
        guard !ended, !failed else { return }
        let file = UUID().uuidString + ".jpg"
        do {
            try jpeg.write(to: folder.appending(path: file), options: .atomic)
            frame = file
            if run.steps[0].frame == nil {
                run.steps[0].frame = file
                save()
            } else if extra { add("补充画面", "等待模型响应时画面发生变化") }
        } catch { failed = true }
    }

    func add(_ title: String, _ result: String = "", call: Call? = nil) {
        guard !ended, !failed else { return }
        let args = call?.arguments
        let json = args.flatMap { try? JSONSerialization.data(withJSONObject: $0, options: [.sortedKeys]) }
        let point = (args?["coordinate"] ?? args?["to"]) as? [Int]
        run.steps.append(.init(elapsed: Date().timeIntervalSince(run.started), title: title, frame: frame,
                               tool: call?.name, arguments: json.map { String(decoding: $0, as: UTF8.self) },
                               point: point, result: result))
        save()
    }

    func result(_ text: String) {
        guard !ended, !failed else { return }
        guard let i = run.steps.lastIndex(where: { $0.tool != nil }) else { return }
        run.steps[i].result = text
        save()
    }

    func end(_ status: String, _ message: String) {
        guard !ended else { return }
        run.status = status
        if status == "已完成", run.steps.last?.tool == "finish_task" { result(message) }
        else { add(status, message) }
        ended = true
    }

    private func save() {
        let encoder = JSONEncoder()
        encoder.dateEncodingStrategy = .iso8601
        encoder.outputFormatting = [.prettyPrinted, .sortedKeys]
        do { try encoder.encode(run).write(to: folder.appending(path: "run.json"), options: .atomic) }
        catch { failed = true }
    }
}
