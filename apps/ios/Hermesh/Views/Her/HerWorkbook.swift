import HermeshHer
import SwiftUI
import UniformTypeIdentifiers

struct OfflineOfficeFile: FileDocument {
    static let workbook = UTType(filenameExtension: "xlsx") ?? .spreadsheet
    static let word = UTType(filenameExtension: "docx") ?? .data
    static let slides = UTType(filenameExtension: "pptx") ?? .presentation
    static var readableContentTypes: [UTType] { [workbook, word, slides] }
    let data: Data

    init(_ data: Data) { self.data = data }

    init(configuration: ReadConfiguration) throws {
        guard let data = configuration.file.regularFileContents else { throw CocoaError(.fileReadCorruptFile) }
        self.data = data
    }

    func fileWrapper(configuration: WriteConfiguration) throws -> FileWrapper {
        FileWrapper(regularFileWithContents: data)
    }
}

/// A versioned tile of the shared working copy. Attachments keep their original Quick Look preview.
struct HerWorkbook: View {
    let chat: HerChat
    let session: String
    let file: HerFile
    @Environment(\.scenePhase) private var scenePhase
    @Environment(\.dismiss) private var dismiss
    @State private var reconnect = false
    @State private var draft: JSON?
    @State private var exportFile: OfflineOfficeFile?
    @State private var exporting = false
    @State private var sheet = ""
    private var key: [String] { [chat.machineID, session, file.path] }
    private var sealed: Bool { draft?["sealed"].bool == true }
    @State private var row = 1
    @State private var col = 1
    @State private var state: JSON = .null
    @State private var protectedSheet = true
    @State private var cells: [String: JSON] = [:]
    private struct AxisTarget {
        let index: Int
        let isRow: Bool
        let version: JSON
        let sheet: String
    }

    @State private var axis: AxisTarget?
    @State private var selected = ""
    @State private var input = ""
    @State private var pending = true
    @State private var error = ""
    @State private var reload = UUID()

    private var names: [String] {
        (state["info"]["sheets"].array ?? []).filter { $0["hidden"].bool != true && $0["chart"].bool != true }.compactMap { $0["name"].string }
    }

    private var version: JSON {
        ["session_id": .string(session), "path": .string(file.path), "epoch": state["epoch"], "base_revision": state["info"]["revision"]]
    }

    private func column(_ index: Int) -> String {
        var n = index
        var result = ""
        while n > 0 {
            n -= 1
            result = String(UnicodeScalar(65 + n % 26)!) + result
            n /= 26
        }
        return result
    }

    private var canResume: Bool {
        reconnect && !chat.reconnecting && !pending && selected.isEmpty && axis == nil &&
            draft?["branch"]["edits"].array?.isEmpty == false
    }

    private var watching: Bool {
        draft == nil && scenePhase == .active && !pending && error.isEmpty && selected.isEmpty && axis == nil
    }

    var body: some View {
        NavigationStack {
            VStack(spacing: 8) {
                HStack {
                    Menu(sheet.isEmpty ? file.name : sheet) {
                        ForEach(names, id: \.self) { name in
                            Button(name) { sheet = name; row = 1; col = 1; reload = UUID() }
                        }
                    }
                    .lineLimit(1)
                    Spacer()
                    if pending { ProgressView() }
                    if let draft {
                        Text("On device · \(draft["branch"]["edits"].array?.count ?? 0)").font(.caption)
                        Button("Sync") { synchronize(draft) }
                        Button("Export offline copy", systemImage: "square.and.arrow.up") { exportDraft(draft) }
                            .labelStyle(.iconOnly)
                            .disabled(!selected.isEmpty)
                    } else if state["can_edit"].bool == true && state["offline_base"].string != nil {
                        Button("Work offline") { download() }
                    }
                    if draft == nil && state["info"]["dirty"].bool == true {
                        Text("Shared draft").font(.caption)
                        Button("Save original") { commit("xlsx/save", version) }
                            .disabled(!error.isEmpty || state["can_edit"].bool != true)
                    }
                }
                .disabled(pending)
                if !error.isEmpty {
                    Text(verbatim: error).foregroundStyle(.red)
                }
                if !sheet.isEmpty {
                    navigation
                    ScrollView([.horizontal, .vertical]) {
                        LazyVStack(spacing: 1) {
                            HStack(spacing: 1) {
                                Text(verbatim: "").frame(width: 54)
                                ForEach(col..<(col + 32), id: \.self) { c in
                                    header(c, isRow: false)
                                }
                            }
                            ForEach(row...min(row + 99, 1048576), id: \.self) { r in
                                HStack(spacing: 1) {
                                    header(r, isRow: true)
                                    ForEach(col..<(col + 32), id: \.self) { c in
                                        cell(column(c) + String(r))
                                    }
                                }
                            }
                        }
                        .font(.caption.monospacedDigit())
                    }
                    .id("\(sheet)-\(row)-\(col)")
                    .disabled(pending || sealed || !error.isEmpty)
                }
                Spacer(minLength: 0)
            }
            .padding(.horizontal)
            .navigationTitle(file.name)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("Close") { dismiss() } }
                ToolbarItem(placement: .primaryAction) {
                    Button("Refresh workbook", systemImage: "arrow.clockwise") { reload = UUID() }.disabled(pending)
                }
            }
        }
        .fileExporter(isPresented: $exporting, document: exportFile, contentType: OfflineOfficeFile.workbook,
                      defaultFilename: (file.name as NSString).deletingPathExtension + "-offline.xlsx", onCompletion: { result in
            if case let .failure(failure) = result { error = failure.localizedDescription }
        })
        .onChange(of: exporting) { _, visible in
            if !visible { exportFile = nil }
        }
        .task(id: reload) { await load() }
        .onChange(of: chat.reconnecting) { _, lost in
            if lost { reconnect = true }
        }
        .task(id: canResume) {
            if canResume, let draft {
                reconnect = false
                synchronize(draft)
            }
        }
        .task(id: watching ? reload : nil) {
            guard watching else { return }
            let generation = reload
            do {
                while !Task.isCancelled && watching && reload == generation {
                    let response = try await chat.call("xlsx/watch", ["version": version, "dirty": state["info"]["dirty"]])
                    try Task.checkCancellation()
                    if response["changed"].bool == true {
                        if watching && reload == generation { reload = UUID() }
                        return
                    }
                }
            } catch {
                if !Task.isCancelled && watching && reload == generation { self.error = error.localizedDescription }
            }
        }
        .confirmationDialog(
            axis.map { $0.sheet + " · " + ($0.isRow ? String($0.index) : column($0.index)) } ?? "",
            isPresented: Binding(get: { axis != nil }, set: { if !$0 { axis = nil } }),
            titleVisibility: .visible,
            presenting: axis
        ) { target in
            if target.isRow {
                Button("Insert row above") { structure(target, "insert_rows") }
                Button("Delete entire row", role: .destructive) { structure(target, "delete_rows") }
            } else {
                Button("Insert column to the left") { structure(target, "insert_columns") }
                Button("Delete entire column", role: .destructive) { structure(target, "delete_columns") }
            }
            Button("Cancel", role: .cancel) {}
        }
        .alert(selected, isPresented: Binding(get: { !selected.isEmpty }, set: { if !$0 { selected = "" } })) {
            TextField("Value or formula", text: $input).autocorrectionDisabled().textInputAutocapitalization(.never)
            Button("Set cell") {
                var op: JSON = ["op": "set_value", "sheet": .string(sheet), "cell": .string(selected), "value": .string(input)]
                if input.hasPrefix("=") {
                    op = ["op": "set_formula", "sheet": .string(sheet), "cell": .string(selected), "formula": .string(input)]
                } else if input.hasPrefix("'") {
                    op = ["op": "set_value", "sheet": .string(sheet), "cell": .string(selected), "value": .string(String(input.dropFirst()))]
                } else if let value = Double(input), value.isFinite, input.filter(\.isNumber).count <= 15,
                          input.wholeMatch(of: /^-?(0|[1-9][0-9]*)(\.[0-9]+)?$/) != nil {
                    op = ["op": "set_value", "sheet": .string(sheet), "cell": .string(selected), "value": .number(value)]
                }
                if let draft {
                    let raw = op["value"].string.map { "'" + $0 } ?? input
                    append(draft, ["op": "input", "sheet": .string(sheet), "cell": .string(selected), "input": .string(raw)])
                    return
                }
                commit("xlsx/sync", ["version": version, "ops": .array([op])])
            }.disabled(input.isEmpty)
            Button("Quote in chat") {
                let revision = state["info"]["revision"].int ?? 0
                let reference = "\(file.path) · \(sheet)!\(selected) · v\(revision)"
                chat.draft.text = herWithPasted(chat.draft.text, reference)
                dismiss()
            }.disabled(draft != nil || input != (cells[selected]?["formula"].string ?? cells[selected]?["text"].string ?? ""))
            Button("Cancel", role: .cancel) {}
        }
    }

    private var navigation: some View {
        HStack {
            Button { col -= 32; reload = UUID() } label: { Image(systemName: "chevron.left") }.disabled(col == 1)
            Button { col += 32; reload = UUID() } label: { Image(systemName: "chevron.right") }.disabled(col + 32 > 16384)
            Spacer()
            Text(verbatim: range).monospacedDigit()
            Spacer()
            Button { row -= 100; reload = UUID() } label: { Image(systemName: "chevron.up") }.disabled(row == 1)
            Button { row += 100; reload = UUID() } label: { Image(systemName: "chevron.down") }.disabled(row + 100 > 1048576)
        }
        .disabled(pending)
    }

    private var range: String { "\(column(col))\(row):\(column(col + 31))\(min(row + 99, 1048576))" }

    private func header(_ index: Int, isRow: Bool) -> some View {
        Button {
            axis = AxisTarget(index: index, isRow: isRow, version: version, sheet: sheet)
        } label: {
            Text(verbatim: isRow ? String(index) : column(index)).frame(width: isRow ? 54 : 112, height: 36)
        }
        .disabled(sealed || protectedSheet || state["can_edit"].bool != true)
    }

    private func structure(_ target: AxisTarget, _ kind: String) {
        let change: JSON = ["sheet": .string(target.sheet), "kind": .string(kind), "at": .number(Double(target.index)), "count": 1]
        if let draft {
            append(draft, ["op": "structure", "change": change])
            return
        }
        commit("xlsx/structure", ["version": target.version, "change": change])
    }

    private func cell(_ address: String) -> some View {
        let item = cells[address] ?? .null
        return Button {
            input = item["formula"].string ?? item["text"].string ?? ""
            selected = address
        } label: {
            Text(verbatim: item["text"].string ?? "").lineLimit(1).frame(width: 112, height: 36)
                .background(Color.secondary.opacity(0.09))
        }
        .buttonStyle(.plain)
        .accessibilityLabel(address)
        .disabled(sealed || protectedSheet || state["can_edit"].bool != true)
    }

    private func commit(_ method: String, _ params: JSON) {
        pending = true
        Task {
            do {
                _ = try await chat.call(method, params)
                reload = UUID()
            } catch {
                self.error = error.localizedDescription
                pending = false
            }
        }
    }

    private func download() {
        pending = true
        Task {
            do {
                var source = Data()
                var total = 0
                repeat {
                    let part = try await chat.call("xlsx/reset", ["version": version, "offset": .number(Double(source.count))])
                    guard let size = part["size"].int, (1...16_777_216).contains(size), total == 0 || total == size,
                          let bytes = Data(base64Encoded: part["data_base64"].string ?? ""), !bytes.isEmpty,
                          source.count + bytes.count <= size else { throw URLError(.dataLengthExceedsMaximum) }
                    total = size
                    source.append(bytes)
                } while source.count < total
                let branch: JSON = ["batch_id": .string(UUID().uuidString), "offline_base": state["offline_base"],
                                    "base_revision": version["base_revision"], "edits": []]
                let copy: JSON = ["source": .string(source.base64EncodedString()), "state": state, "branch": branch]
                _ = try await localTile(copy)
                try await OfficeDevice.shared.write(key, previous: nil, next: copy)
                reload = UUID()
            } catch { self.error = error.localizedDescription; pending = false }
        }
    }

    private func localTile(_ copy: JSON) async throws -> JSON {
        guard let data = Data(base64Encoded: copy["source"].string ?? "") else { throw CocoaError(.fileReadCorruptFile) }
        return try await OfficeDevice.shared.preview(data, ["format": "xlsx", "sheet": .string(sheet),
            "range": .string(range), "edits": copy["branch"]["edits"]])
    }

    private func append(_ copy: JSON, _ edit: JSON) {
        guard !sealed, !pending, var next = copy.object, var branch = copy["branch"].object else { return }
        pending = true
        Task {
            do {
                branch["edits"] = .array((branch["edits"]?.array ?? []) + [edit])
                next["branch"] = .object(branch)
                _ = try await localTile(.object(next))
                try await OfficeDevice.shared.write(key, previous: copy, next: .object(next))
                reload = UUID()
            } catch { self.error = error.localizedDescription; pending = false }
        }
    }

    private func exportDraft(_ copy: JSON) {
        guard !pending else { return }
        pending = true
        Task {
            defer { pending = false }
            do {
                exportFile = OfflineOfficeFile(try await OfficeDevice.shared.exportWorkbook(copy))
                exporting = true
            } catch { self.error = error.localizedDescription }
        }
    }

    private func synchronize(_ copy: JSON) {
        guard !pending, var next = copy.object else { return }
        pending = true
        Task {
            do {
                let opened = try await chat.call("xlsx/open", ["session_id": .string(session), "path": .string(file.path)])
                if copy["branch"]["edits"].array?.isEmpty == false {
                    guard opened["can_edit"].bool == true, opened["offline_base"] == copy["branch"]["offline_base"]
                    else { throw CocoaError(.fileWriteNoPermission) }
                    next["sealed"] = true
                    try await OfficeDevice.shared.write(key, previous: copy, next: .object(next))
                    draft = .object(next)
                    let current: JSON = ["session_id": .string(session), "path": .string(file.path),
                                         "epoch": opened["epoch"], "base_revision": opened["info"]["revision"]]
                    _ = try await chat.call("xlsx/merge", ["version": current, "branch": copy["branch"]])
                }
                try await OfficeDevice.shared.write(key, previous: .object(next), next: nil)
                draft = nil
                reconnect = false
                reload = UUID()
            } catch { self.error = error.localizedDescription; pending = false }
        }
    }

    private func load() async {
        pending = true
        selected = ""
        cells = [:]
        error = ""
        defer { if !Task.isCancelled { pending = false } }
        do {
            let saved = try await OfficeDevice.shared.read(key)
            let next: JSON
            if let saved { next = saved["state"] }
            else { next = try await chat.call("xlsx/open", ["session_id": .string(session), "path": .string(file.path)]) }
            try Task.checkCancellation()
            draft = saved
            if saved != nil && chat.reconnecting { reconnect = true }
            state = next
            if !names.contains(sheet) { sheet = names.first ?? "" }
            guard !sheet.isEmpty else { throw CocoaError(.fileReadUnsupportedScheme) }
            protectedSheet = (state["info"]["sheets"].array ?? []).contains {
                $0["name"].string == sheet && $0["protected"].bool == true
            }
            let tile: JSON
            if let saved { tile = try await localTile(saved) }
            else { tile = try await chat.call("xlsx/cells", ["version": version, "sheet": .string(sheet), "range": .string(range)]) }
            try Task.checkCancellation()
            for item in tile["cells"].array ?? [] {
                if let address = item["cell"].string { cells[address] = item }
            }
        } catch {
            if !Task.isCancelled { self.error = error.localizedDescription }
        }
    }
}
