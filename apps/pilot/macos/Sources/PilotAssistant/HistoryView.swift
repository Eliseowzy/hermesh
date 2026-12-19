import SwiftUI

struct HistoryView: View {
    let store: RunStore
    @AppStorage("pilot.history") private var enabled = false
    @State private var runs = [PilotRun]()
    @State private var selection: UUID?
    @State private var index = 0
    @State private var error = ""
    @State private var deleting = false

    private var selected: PilotRun? { runs.first { $0.id == selection } ?? runs.first }

    var body: some View {
        VStack(spacing: 0) {
            HStack {
                Text("运行历史").font(.title3.bold())
                Spacer()
                Text("截图、指令和操作仅保存在本机 · 保留 7 天").foregroundStyle(.secondary)
                Toggle("记录运行历史", isOn: $enabled).toggleStyle(.switch)
            }.padding()
            Divider()
            if let run = selected, !run.steps.isEmpty {
                HStack(spacing: 0) {
                    List(runs, selection: $selection) { item in
                        VStack(alignment: .leading, spacing: 6) {
                            Text(verbatim: item.goal).lineLimit(2)
                            Text("\(item.started.formatted(date: .numeric, time: .shortened)) · \(item.status)")
                                .font(.caption).foregroundStyle(.secondary)
                        }.padding(.vertical, 6).tag(item.id)
                    }.frame(width: 228).onChange(of: selection) { _, _ in index = 0 }
                    Divider()
                    replay(run, min(index, run.steps.count - 1))
                    Divider()
                    timeline(run)
                }
            } else {
                ContentUnavailableView(enabled ? "暂无运行历史" : "运行历史已关闭", systemImage: "clock.arrow.circlepath",
                    description: Text(enabled ? "下一次运行后，可以在这里逐步查看操作。" : "开启右上角的开关后，新任务会保存截图、任务文本和操作参数。不会保存录音。"))
            }
        }
        .frame(minWidth: 940, minHeight: 580)
        .onAppear { reload() }
        .alert("运行历史", isPresented: Binding(get: { !error.isEmpty }, set: { _ in error = "" })) {
            Button("好") {}
        } message: { Text(error) }
        .confirmationDialog("删除这次运行的全部记录和截图？", isPresented: $deleting) {
            Button("删除", role: .destructive) {
                guard let selected else { return }
                do { try FileManager.default.removeItem(at: store.folder(selected)); reload() }
                catch { self.error = error.localizedDescription }
            }
        }
    }

    private func reload() {
        do {
            runs = try store.load()
            selection = runs.first?.id
            index = 0
        } catch { self.error = error.localizedDescription }
    }

    private func timeline(_ run: PilotRun) -> some View {
        VStack(alignment: .leading) {
            Text("交互轨迹").foregroundStyle(.secondary).padding(.leading, 12)
            ScrollViewReader { reader in
                ScrollView {
                    LazyVStack(spacing: 3) {
                        ForEach(run.steps.indices, id: \.self) { i in
                            let step = run.steps[i]
                            Button { index = i } label: {
                                HStack {
                                    Text(String(format: "%02d", i + 1)).foregroundStyle(.secondary)
                                    Text(verbatim: step.title).lineLimit(2)
                                    Spacer()
                                    Text(String(format: "%.1fs", step.elapsed)).font(.caption).foregroundStyle(.secondary)
                                }.monospacedDigit().padding(10).contentShape(Rectangle())
                            }.buttonStyle(.plain).background(index == i ? Color.accentColor.opacity(0.16) : .clear, in: RoundedRectangle(cornerRadius: 8)).id(i)
                        }
                    }
                }.onChange(of: index) { _, value in reader.scrollTo(value) }
            }.id(run.id)
        }.padding(10).frame(width: 224)
    }

    private func replay(_ run: PilotRun, _ i: Int) -> some View {
        let step = run.steps[i]
        return VStack(spacing: 14) {
            HStack {
                VStack(alignment: .leading) {
                    Text(verbatim: run.goal).font(.headline).lineLimit(2).help(run.goal)
                    Text(verbatim: run.model).font(.caption).foregroundStyle(.secondary)
                }
                Spacer()
                Button { export(run) } label: { Label("导出", systemImage: "square.and.arrow.up") }
                Button { deleting = true } label: { Image(systemName: "trash") }.help("删除这次运行")
            }
            Group {
                if let name = step.frame, let image = NSImage(contentsOf: store.folder(run).appending(path: name)) {
                    Image(nsImage: image).resizable().scaledToFit().overlay {
                        if let p = step.point, p.count == 2 {
                            GeometryReader { geo in
                                Circle().fill(.orange.opacity(0.24)).stroke(.orange, lineWidth: 2)
                                    .frame(width: 28, height: 28).overlay(Circle().fill(.orange).frame(width: 7))
                                    .position(x: geo.size.width * CGFloat(p[0]) / 1000, y: geo.size.height * CGFloat(p[1]) / 1000)
                            }
                        }
                    }
                } else { Text("此步骤没有可用截图").foregroundStyle(.secondary) }
            }.frame(maxWidth: .infinity, maxHeight: .infinity).background(.quaternary, in: RoundedRectangle(cornerRadius: 8))
            HStack {
                Button("‹  上一步") { index = i - 1 }.disabled(i == 0).keyboardShortcut(.leftArrow, modifiers: [])
                Text("\(i + 1) / \(run.steps.count)").monospacedDigit()
                Button("下一步  ›") { index = i + 1 }.disabled(i + 1 == run.steps.count).keyboardShortcut(.rightArrow, modifiers: [])
            }
            Divider()
            ScrollView {
                VStack(alignment: .leading, spacing: 8) {
                    Text(verbatim: step.title).bold()
                    if let tool = step.tool {
                        Text(verbatim: tool + "  " + (step.arguments ?? "")).font(.system(.body, design: .monospaced))
                    }
                    Text(verbatim: step.result)
                }.frame(maxWidth: .infinity, alignment: .leading).textSelection(.enabled)
            }.frame(height: 128).id("\(run.id)-\(i)")
        }.padding(20)
    }

    private func export(_ run: PilotRun) {
        let panel = NSOpenPanel()
        panel.canChooseDirectories = true
        panel.canChooseFiles = false
        panel.canCreateDirectories = true
        panel.prompt = "导出"
        panel.message = "选择保存位置。导出文件夹包含任务文本、操作参数和截图，可能含敏感信息。"
        guard panel.runModal() == .OK, let url = panel.url else { return }
        do { NSWorkspace.shared.activateFileViewerSelecting([try store.export(run, to: url)]) }
        catch { self.error = error.localizedDescription }
    }
}
