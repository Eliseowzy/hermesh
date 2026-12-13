import HermeshHer
import SwiftUI
import UIKit

/// Full-screen interactive sheet streaming a remote headless Linux browser tab (`browser/live_start`,
/// `browser/live_frame`, `browser/live_input`, `browser/live_stop`).
struct HerLiveBrowserSheet: View {
    let chat: HerChat
    let sessionID: String
    let initialTab: String?
    let taskLabel: String?
    let onDone: () -> Void

    @Environment(\.dismiss) private var dismiss
    @State private var activeTab: String?
    @State private var url = ""
    @State private var error: String?
    @State private var connecting = true
    @State private var attempt = 0
    @State private var finished = false
    @State private var pending: Task<Void, Never>?
    @State private var zoom: CGFloat = 1
    @State private var zoomAnchor: UnitPoint = .center
    @GestureState private var magnification: CGFloat = 1
    @State private var typed = ""
    @State private var lastDrag: CGPoint?
    @State private var lastScrollAt = Date.distantPast

    private var frame: HerLiveFrame? {
        guard let f = chat.liveFrame, f.sessionID == sessionID else { return nil }
        if let activeTab, f.tab != activeTab { return nil }
        return f
    }

    var body: some View {
        NavigationStack {
            VStack(spacing: 0) {
                HStack(spacing: 8) {
                    Image(systemName: displayURL.hasPrefix("https://") ? "lock.fill" : "globe").font(.caption2).foregroundStyle(.secondary)
                    Text(displayURL)
                        .font(.caption.monospaced())
                        .lineLimit(1)
                        .truncationMode(.middle)
                        .foregroundStyle(.secondary)
                    Spacer()
                    if zoom > 1 {
                        Button { zoom = 1 } label: { Image(systemName: "arrow.down.right.and.arrow.up.left") }
                            .accessibilityLabel(Text("Reset"))
                    }
                }
                .padding(.horizontal, 12)
                .padding(.vertical, 6)
                .background(Color(.secondarySystemBackground))

                GeometryReader { geo in
                    ZStack {
                        Color.black
                        if let error {
                            VStack {
                                Text(error)
                                    .font(.footnote)
                                    .foregroundStyle(.orange)
                                    .multilineTextAlignment(.center)
                                Button("Retry") { attempt += 1 }
                            }.padding()
                        } else if let frame, let data = Data(base64Encoded: frame.data), let image = UIImage(data: data) {
                            Image(uiImage: image)
                                .resizable()
                                .aspectRatio(contentMode: .fit)
                                .frame(width: geo.size.width, height: geo.size.height)
                                .contentShape(Rectangle())
                                .gesture(
                                    DragGesture(minimumDistance: 0)
                                        .onChanged { value in
                                            let dist = hypot(value.translation.width, value.translation.height)
                                            guard dist > 10, magnification == 1 else { return }
                                            let now = Date()
                                            guard now.timeIntervalSince(lastScrollAt) >= 0.06 else { return }
                                            lastScrollAt = now
                                            let prev = lastDrag ?? value.startLocation
                                            let dx = -(value.location.x - prev.x) * 2
                                            let dy = -(value.location.y - prev.y) * 2
                                            lastDrag = value.location
                                            if let pt = herMapLivePoint(
                                                x: value.location.x,
                                                y: value.location.y,
                                                containerWidth: geo.size.width,
                                                containerHeight: geo.size.height,
                                                pageWidth: max(frame.width, 1),
                                                pageHeight: max(frame.height, 1)
                                            ) {
                                                send(["type": "wheel", "x": .number(pt.x), "y": .number(pt.y), "delta_x": .number(dx), "delta_y": .number(dy)])
                                            }
                                        }
                                        .onEnded { value in
                                            let dist = hypot(value.translation.width, value.translation.height)
                                            lastDrag = nil
                                            guard dist <= 10, magnification == 1 else { return }
                                            if let pt = herMapLivePoint(
                                                x: value.location.x,
                                                y: value.location.y,
                                                containerWidth: geo.size.width,
                                                containerHeight: geo.size.height,
                                                pageWidth: max(frame.width, 1),
                                                pageHeight: max(frame.height, 1)
                                            ) {
                                                send(["type": "mouse_down", "x": .number(pt.x), "y": .number(pt.y), "button": "left", "click_count": .number(1)])
                                                send(["type": "mouse_up", "x": .number(pt.x), "y": .number(pt.y), "button": "left", "click_count": .number(1)])
                                            }
                                        }
                                )
                                .scaleEffect(min(4, max(1, zoom * magnification)), anchor: zoomAnchor)
                                .highPriorityGesture(
                                    MagnifyGesture()
                                        .updating($magnification) { value, scale, _ in scale = value.magnification }
                                        .onChanged { value in if zoom == 1 { zoomAnchor = value.startAnchor } }
                                        .onEnded { value in zoom = min(4, max(1, zoom * value.magnification)) }
                                )
                        } else {
                            VStack(spacing: 8) {
                                ProgressView().tint(.white)
                                Text(connecting ? "Connecting to remote page…" : "Waiting for frame…")
                                    .font(.footnote)
                                    .foregroundStyle(.secondary)
                            }
                        }
                    }
                    .clipped()
                }

                HStack(spacing: 8) {
                    TextField("Type into focused field…", text: $typed)
                        .textFieldStyle(.roundedBorder)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                        .submitLabel(.send)
                        .onSubmit(sendTyped)
                    Button {
                        sendTyped()
                    } label: {
                        Image(systemName: "arrow.up.circle.fill").font(.title3)
                    }
                    .disabled(typed.isEmpty)
                    Button {
                        sendKey("Backspace")
                    } label: {
                        Image(systemName: "delete.left")
                    }
                    Button {
                        sendKey("Enter")
                    } label: {
                        Image(systemName: "return")
                    }
                }
                .padding(.horizontal, 12)
                .disabled(connecting || error != nil || frame == nil)
                .padding(.vertical, 8)
                .background(Color(.systemBackground))
            }
            .navigationTitle(taskLabel ?? String(localized: "Remote Browser"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") { dismiss() }
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button("Done") {
                        connecting = true
                        let epoch = attempt
                        Task {
                            await pending?.value
                            guard epoch == attempt, error == nil else {
                                connecting = false
                                return
                            }
                            guard await chat.stopLiveBrowser(sessionID: sessionID, tab: activeTab) else {
                                error = String(localized: "Connection lost")
                                connecting = false
                                return
                            }
                            guard epoch == attempt else { return }
                            finished = true
                            onDone()
                            dismiss()
                        }
                    }
                    .fontWeight(.semibold)
                    .disabled(connecting || error != nil || frame == nil)
                }
            }
        }
        .task(id: attempt) {
            connecting = true
            error = nil
            zoom = 1
            do {
                let res = try await chat.startLiveBrowser(sessionID: sessionID, tab: activeTab ?? initialTab)
                guard !Task.isCancelled else {
                    await chat.stopLiveBrowser(sessionID: sessionID, tab: res.tab)
                    return
                }
                activeTab = res.tab
                url = res.url
                connecting = false
                try await Task.sleep(for: .seconds(15))
                if frame == nil && !finished { error = String(localized: "Connection lost") }
            } catch {
                guard !Task.isCancelled else { return }
                self.error = error.localizedDescription
                connecting = false
            }
        }
        .onDisappear {
            attempt += 1
            if !finished { Task { await chat.stopLiveBrowser(sessionID: sessionID, tab: activeTab) } }
        }
    }

    private var displayURL: String {
        if let u = frame?.url, !u.isEmpty { return u }
        return url.isEmpty ? "about:blank" : url
    }

    private func send(_ event: JSON) {
        guard !connecting, error == nil, frame != nil, let tab = activeTab else { return }
        let previous = pending
        let epoch = attempt
        pending = Task {
            await previous?.value
            guard epoch == attempt, error == nil else { return }
            do {
                try await chat.sendLiveInput(sessionID: sessionID, tab: tab, event: event)
            } catch {
                if epoch == attempt { self.error = String(localized: "Connection lost") }
            }
        }
    }

    private func sendTyped() {
        let text = typed
        guard !text.isEmpty else { return }
        typed = ""
        send(["type": "insert_text", "text": .string(text)])
    }

    private func sendKey(_ key: String) {
        send(["type": "key_down", "key": .string(key), "modifiers": .number(0)])
        send(["type": "key_up", "key": .string(key), "modifiers": .number(0)])
    }
}
