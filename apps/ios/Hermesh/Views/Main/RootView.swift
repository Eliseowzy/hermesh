import HermeshKit
import SwiftUI

/// Onboarding until this iPhone belongs to an owner, then the app.
struct RootView: View {
    @Environment(AppModel.self) private var model
    @AppStorage(Guide.key) private var guide = ""
    /// Leaving the first run, its ink gives way to the app (0.9 s).
    @State private var ink = false

    var body: some View {
        @Bindable var model = model
        Group {
            if ProcessInfo.processInfo.arguments.contains("-HermeshTestScreen") {
                ScreenTestHostView()
            } else {
                switch model.phase {
                case .starting:
                    // With nothing kept, the first run follows: its ink, so that nothing flashes before it.
                    if model.hasWorld {
                        MovingMark(size: 72).frame(maxWidth: .infinity, maxHeight: .infinity)
                    } else {
                        Ink.background.ignoresSafeArea()
                    }
                case .failed(let message):
                    ContentUnavailableView("Hermesh couldn’t start", systemImage: "exclamationmark.triangle", description: Text(message))
                case .onboarding:
                    OnboardingView()
                case .ready:
                    // Set up here: the guide until it is done or put off.
                    if guide == Guide.on { GuideView() } else { MainView() }
                }
            }
        }
        .overlay {
            Ink.background.ignoresSafeArea().opacity(ink ? 1 : 0).allowsHitTesting(false).accessibilityHidden(true)
        }
        .onChange(of: model.phase) { old, new in
            guard old == .onboarding, new == .ready else { return }
            ink = true
            withAnimation(.easeOut(duration: 0.9).delay(0.1)) { ink = false }
            // Her's arrival is for the first page only: met later, she is not arriving.
            Task {
                try? await Task.sleep(for: .seconds(4))
                model.arrived = false
            }
        }
        #if targetEnvironment(simulator)
        // ToolStepsUITests & PerfStressUITests frame/CPU/memory meter in Simulator fixtures only. PowerUITests leaves
        // it out (-DemoPowerProbe): the meter draws every frame, and what a still page costs is read from outside.
        .overlay(alignment: .leading) {
            if (DemoService.manyTools || DemoService.perfSuite) && !ProcessInfo.processInfo.arguments.contains("-DemoPowerProbe") { FrameMeterView() }
        }
        #endif
        // Signing: the confirmation for a batch the app had not asked for,
        // and the digits to type on a device just approved.
        .sheet(item: Binding(get: { model.signer.shown }, set: { if $0 == nil { model.signer.rejectShown() } })) { c in
            SigningSheet(confirmation: c).environment(model)
        }
        .sheet(isPresented: Binding(get: { model.signer.match != nil }, set: { if !$0 { model.signer.match = nil } })) {
            if let m = model.signer.match { MatchSheet(label: m.label, digits: m.digits) }
        }
        .alert("Something went wrong", isPresented: Binding(get: { model.problem != nil || model.signer.failure != nil }, set: { if !$0 { model.problem = nil; model.signer.failure = nil } })) {
            Button("OK", role: .cancel) {}
        } message: {
            Text(model.problem ?? model.signer.failure ?? "")
        }
        .onChange(of: model.problem != nil || model.signer.failure != nil) { _, wrong in if wrong { Haptic.error.play() } }
        .hapticLog()
    }
}
