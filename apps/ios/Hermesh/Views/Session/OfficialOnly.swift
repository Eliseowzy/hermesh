import HermeshKit
import SwiftUI

/// The share and collaboration panels on a server of the owner's own, which has neither: what has them, and what that
/// takes. The desktop app has the same (OfficialOnly.tsx), in the same words.
struct OfficialOnly: View {
    enum What { case share, publish }

    @Environment(\.dismiss) private var dismiss
    @Environment(\.openURL) private var openURL
    let what: What

    var body: some View {
        NavigationStack {
            ScrollView {
                ContentUnavailableView {
                    Label(what == .publish ? "Sharing needs the Hermesh service" : "Inviting people needs the Hermesh service",
                          systemImage: what == .publish ? "square.and.arrow.up" : "person.badge.plus")
                } description: {
                    VStack(spacing: 10) {
                        if what == .publish {
                            Text("Turning a session into a web page takes accounts, a website and storage, which your own server doesn’t have. With a hermesh.io account you can share sessions. What you share is stored on Hermesh’s servers, and they can read it.")
                        } else {
                            Text("Collaborating takes a server that several people use, and your own server serves only you. With a hermesh.io account you can invite others, and sessions stay end-to-end encrypted.")
                        }
                        Text("A hermesh.io account is separate from your own server: you connect your environments and agents to it anew.")
                    }
                    .accessibilityElement(children: .combine)
                    .accessibilityIdentifier("official-only")
                } actions: {
                    Button("About the Hermesh Service") {
                        if let url = URL(string: "https://hermesh.io/") { openURL(url) }
                    }
                    .accessibilityIdentifier("official-learn")
                }
            }
            .scrollBounceBehavior(.basedOnSize)
            .toolbar {
                ToolbarItem(placement: .confirmationAction) { Button("Done") { dismiss() }.accessibilityIdentifier("official-done") }
            }
        }
        .presentationDetents([.medium, .large])
    }
}
