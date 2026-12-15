import HermeshHer
import SwiftUI

/// The live working copy. The file attachment still opens in Quick Look.
struct HerOfficePage: View {
    let chat: HerChat
    let session: String
    let file: HerFile
    @Environment(\.dismiss) private var dismiss
    @State private var review = false
    @State private var editing = false
    @State private var working = false
    @State private var find = ""
    @State private var replacement = ""
    private var key: [String] { ["text", chat.machineID, session, file.path] }
    private var pending: Bool { local?["update"].string != nil }
    @State private var exportFile: OfflineOfficeFile?
    @State private var exporting = false
    private var docx: Bool { file.name.lowercased().hasSuffix(".docx") }
    @State private var local: JSON?
    @State private var page = 1
    @State private var total = 1
    @State private var revision = 0
    @State private var image: UIImage?
    @State private var pages: NSCache<NSNumber, UIImage> = {
        let cache = NSCache<NSNumber, UIImage>()
        cache.totalCostLimit = 16 * 1024 * 1024
        return cache
    }()
    @State private var error = ""
    @State private var reload = UUID()
    @State private var zoom = 1.0

    var body: some View {
        NavigationStack {
            VStack {
                if let image {
                    GeometryReader { frame in
                        ScrollView([.horizontal, .vertical]) {
                            Image(uiImage: image)
                                .resizable().scaledToFit()
                                .frame(width: frame.size.width * zoom)
                                .onTapGesture(count: 2) { zoom = zoom > 1 ? 1 : 2 }
                        }
                    }
                } else if !error.isEmpty {
                    Text(error).foregroundStyle(.secondary)
                    Button("Retry") { reload = UUID() }
                } else {
                    ProgressView()
                }
                if image != nil && !error.isEmpty { Text(verbatim: error).foregroundStyle(.red) }
                if let local {
                    HStack {
                        if pending {
                            Button("Sync") { sync(local) }
                            Button("Export offline copy", systemImage: "square.and.arrow.up") { exportDraft(local) }
                        } else if image != nil {
                            Button("Review") { review = true }
                        }
                        if image != nil {
                            Button("Replace") { editing = true }
                        }
                    }
                }
                if image != nil && !pending {
                    Button("Quote in chat") {
                        let reference = "\(file.path) · p.\(page) · v\(revision)"
                        chat.draft.text = herWithPasted(chat.draft.text, reference)
                        dismiss()
                    }
                }
                HStack {
                    Button("Previous", systemImage: "chevron.left") { page -= 1 }.disabled(page == 1)
                    Spacer()
                    Text(verbatim: "\(page) / \(total) · v\(revision)").monospacedDigit()
                    Spacer()
                    Button("Next", systemImage: "chevron.right") { page += 1 }.disabled(page >= total)
                }.padding()
            }
            .disabled(working)
            .alert("Replace", isPresented: $editing) {
                TextField("Find", text: $find)
                TextField("Replace", text: $replacement)
                Button("Cancel", role: .cancel) {}
                Button("Replace") {
                    guard let local else { return }
                    working = true
                    Task {
                        defer { working = false }
                        do {
                            self.local = try await OfficeDevice.shared.replace(key, in: local,
                                docx: docx, find: find, text: replacement)
                            pages.removeAllObjects()
                            find = ""
                            replacement = ""
                            image = nil
                            reload = UUID()
                        } catch { self.error = error.localizedDescription }
                    }
                }.disabled(find.isEmpty || replacement.isEmpty || replacement == find)
            }
            .navigationTitle(file.name)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("Close") { dismiss() } }
                ToolbarItem(placement: .primaryAction) {
                    Button("Refresh", systemImage: "arrow.clockwise") { local = nil; image = nil; reload = UUID() }.disabled(working)
                }
            }
            .sheet(isPresented: $review) {
                if let local {
                    OfficeReview(chat: chat, target: ["session_id": .string(session), "path": .string(file.path), "epoch": local["epoch"]], revision: revision,
                                 canSave: local["status"]["dirty"].bool == true && local["status"]["conflict"].bool == false) {
                        review = false
                        self.local = nil
                        image = nil
                        reload = UUID()
                    }
                }
            }
            .fileExporter(isPresented: $exporting, document: exportFile,
                          contentType: docx ? OfflineOfficeFile.word : OfflineOfficeFile.slides,
                          defaultFilename: (file.name as NSString).deletingPathExtension + (docx ? "-offline.docx" : "-offline.pptx")) { result in
                if case let .failure(failure) = result { error = failure.localizedDescription }
            }
            .onChange(of: exporting) { _, visible in
                if !visible { exportFile = nil }
            }
            .task(id: reload) { await load() }
            .onChange(of: chat.reconnecting) { _, lost in
                if !lost, pending, let local, !editing, !working { sync(local) }
            }
            .onChange(of: page) { image = nil; reload = UUID() }
        }
    }

    private func exportDraft(_ draft: JSON) {
        working = true
        Task {
            defer { working = false }
            do {
                exportFile = OfflineOfficeFile(try await OfficeDevice.shared.exportDocument(draft, docx: docx))
                exporting = true
            } catch { self.error = error.localizedDescription }
        }
    }

    private func sync(_ draft: JSON) {
        guard !working else { return }
        working = true
        Task {
            defer { working = false }
            do {
                let opened = try await chat.call("office/open", ["session_id": .string(session), "path": .string(file.path)])
                guard opened["epoch"] == draft["epoch"], opened["engine"] == draft["engine"] else {
                    throw CocoaError(.fileWriteNoPermission)
                }
                let target: JSON = ["session_id": .string(session), "path": .string(file.path), "epoch": draft["epoch"]]
                _ = try await chat.call("office/sync", ["target": target, "state_vector": draft["state_vector"], "update": draft["update"]])
                try await OfficeDevice.shared.write(key, previous: draft, next: nil)
                local = nil
                image = nil
                reload = UUID()
            } catch { self.error = error.localizedDescription }
        }
    }

    private func load() async {
        error = ""
        zoom = 1
        let requested = page
        if local == nil {
            pages.removeAllObjects()
        } else if let cached = pages.object(forKey: NSNumber(value: requested)) {
            image = cached
            return
        }
        do {
            let result: JSON
            let current: Int
            if local == nil { local = try await OfficeDevice.shared.read(key) }
            do {
                if local == nil {
                    let opened = try await chat.call("office/open", ["session_id": .string(session), "path": .string(file.path)])
                    try Task.checkCancellation()
                    guard (opened["source"].string?.utf8.count ?? Int.max) <= 22_369_624 else { throw URLError(.dataLengthExceedsMaximum) }
                    local = opened
                }
                guard let local, let data = Data(base64Encoded: local["source"].string ?? "") else { throw URLError(.cannotDecodeContentData) }
                let format = docx ? "docx" : "pptx"
                result = try await OfficeDevice.shared.preview(data, ["format": .string(format), "page": .number(Double(requested)), "state": local["state"]])
                current = local["status"]["revision"].int ?? 0
            } catch {
                try Task.checkCancellation()
                if pending { throw error }
                local = nil
                result = try await chat.call("office/page", [
                    "session_id": .string(session), "path": .string(file.path), "page": .number(Double(requested))
                ])
                current = result["revision"].int ?? 0
            }
            try Task.checkCancellation()
            guard requested == page else { return }
            guard let data = Data(base64Encoded: result["png"].string ?? ""),
                  let picture = UIImage(data: data) else { throw URLError(.cannotDecodeContentData) }
            if local != nil, let bitmap = picture.cgImage {
                pages.setObject(picture, forKey: NSNumber(value: requested), cost: bitmap.bytesPerRow * bitmap.height)
            } else {
                pages.removeAllObjects()
            }
            image = picture
            total = result["total"].int ?? requested
            revision = current
        } catch {
            if !Task.isCancelled && requested == page {
                image = nil
                self.error = error.localizedDescription
            }
        }
    }
}
