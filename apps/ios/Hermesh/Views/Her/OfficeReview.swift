import HermeshHer
import SwiftUI

struct OfficeReview: View {
    let chat: HerChat
    let target: JSON
    let revision: Int
    let canSave: Bool
    let refresh: () -> Void
    @Environment(\.dismiss) private var dismiss
    @State private var history: JSON?
    @State private var busy = false
    @State private var error = ""

    var body: some View {
        NavigationStack {
            List {
                if !error.isEmpty { Text(verbatim: error).foregroundStyle(.red) }
                if let history {
                    if history["revision"].int != revision {
                        Button("Refresh") { refresh() }
                    } else {
                        if canSave {
                            Button("Save original") { commit("office/save", target) }
                        }
                        if let edit = history["edits"].array?.last {
                            Button { commit("office/undo", ["target": target, "edit": edit]) } label: {
                                HStack { Label("Undo", systemImage: "arrow.uturn.backward"); Text(verbatim: "v\(edit.int ?? 0)") }
                            }
                        }
                        let changes = history["changes"].array ?? []
                        let groups = Dictionary(grouping: changes) { $0["id"].string ?? "" }
                        ForEach(groups.keys.sorted(), id: \.self) { id in
                            Section {
                                ForEach(runs(groups[id] ?? []), id: \.key) { entry in
                                    let run = entry.value
                                    VStack(alignment: .leading) {
                                        Text(verbatim: [run["author"], run["paragraph"], run["date"]].compactMap(\.string).joined(separator: " · ")).font(.caption)
                                        Text(verbatim: run["text"].string ?? "").strikethrough(run["kind"].string == "deletion")
                                            .underline(run["kind"].string == "insertion")
                                    }
                                }
                                if let number = Int(id), (0...9_007_199_254_740_991).contains(number) {
                                    Button("Accept") { settle(number, action: "accept") }
                                    Button("Reject", role: .destructive) { settle(number, action: "reject") }
                                }
                            }
                        }
                        let activity = history["activity"].array ?? []
                        if changes.isEmpty && activity.isEmpty && history["edits"].array?.isEmpty != false { Text("No changes") }
                        ForEach(activity, id: \.self) { item in
                            VStack(alignment: .leading) {
                                Text(verbatim: "v\(item["revision"].int ?? 0) · \(item["author"].string ?? "") \(item["note"].string ?? "")")
                                switch item["action"].string {
                                case "peer": Text("Edited")
                                case "accept": Text("Accept")
                                case "reject": Text("Reject")
                                case "undo": Text("Undo")
                                default: EmptyView()
                                }
                                Text(verbatim: (item["targets"].array ?? []).compactMap(\.string).joined(separator: " · ")).font(.caption).textSelection(.enabled)
                            }
                        }
                    }
                } else if error.isEmpty { ProgressView() }
            }
            .disabled(busy)
            .interactiveDismissDisabled(busy)
            .navigationTitle("Review")
            .toolbar { Button("Close") { dismiss() }.disabled(busy) }
            .task {
                do { history = try await chat.call("office/history", target) }
                catch { self.error = error.localizedDescription }
            }
        }
    }

    // Identical runs can occur more than once inside a tracked replacement.
    private func runs(_ values: [JSON]) -> [(key: JSON, value: JSON)] {
        var counts: [JSON: Int] = [:]
        return values.map { run in
            counts[run, default: 0] += 1
            return (.array([run, .number(Double(counts[run] ?? 0))]), run)
        }
    }

    private func settle(_ id: Int, action: String) {
        commit("office/review", ["target": target, "action": .string(action), "ids": [.number(Double(id))]])
    }

    private func commit(_ method: String, _ params: JSON) {
        guard !busy else { return }
        busy = true
        Task {
            do {
                _ = try await chat.call(method, params)
                refresh()
            } catch {
                self.error = error.localizedDescription
                busy = false
            }
        }
    }
}
