import SwiftUI

/// User message text inside a bubble: automatically collapses messages taller than 6 rendered lines
/// with a bottom fade mask and an inline Expand/Collapse toggle, while keeping the full text available
/// for copying and quoting.
struct CollapsibleBubbleText<Selection: View>: View {
    static var maxLines: Int { 6 }

    let text: String
    let attributed: AttributedString
    /// When set (e.g. Her's >3000-char safety truncation), clamps to 6 lines and shows "Show All" to open the full sheet.
    var showAllAction: (() -> Void)? = nil
    /// Auto-expands when a quote jump highlights words inside this bubble.
    var flash: String? = nil
    @ViewBuilder let selection: () -> Selection

    @State private var expanded = false
    @State private var fullHeight: CGFloat = 0
    @State private var clampedHeight: CGFloat = 0
    @Environment(\.dynamicTypeSize) private var typeSize
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.conversationScrollBox) private var scrollBox

    private var overflows: Bool {
        clampedHeight > 0 && fullHeight > clampedHeight + 1
    }

    private var isClamped: Bool {
        showAllAction != nil || (overflows && !expanded)
    }

    var body: some View {
        let _ = typeSize
        VStack(alignment: .leading, spacing: 6) {
            Text(attributed)
                .lineSpacing(3)
                .lineLimit(expanded && showAllAction == nil ? nil : Self.maxLines)
                .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { height in
                    if expanded && showAllAction == nil {
                        fullHeight = height
                    } else {
                        clampedHeight = height
                    }
                }
                .background {
                    if showAllAction == nil {
                        if expanded {
                            Text(verbatim: text)
                                .lineSpacing(3)
                                .lineLimit(Self.maxLines)
                                .hidden()
                                .accessibilityHidden(true)
                                .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { clampedHeight = $0 }
                        } else {
                            Text(verbatim: text)
                                .lineSpacing(3)
                                .fixedSize(horizontal: false, vertical: true)
                                .hidden()
                                .accessibilityHidden(true)
                                .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { fullHeight = $0 }
                        }
                    }
                }
                .mask {
                    if isClamped {
                        LinearGradient(
                            stops: [
                                .init(color: .primary, location: 0),
                                .init(color: .primary, location: 0.68),
                                .init(color: .clear, location: 1),
                            ],
                            startPoint: .top,
                            endPoint: .bottom
                        )
                    } else {
                        Color.primary
                    }
                }
                .overlay { selection() }

            if let showAllAction {
                Button {
                    guard scrollBox?.allowTap() != false else { return }
                    showAllAction()
                } label: {
                    HStack(spacing: 4) {
                        Text("Show All")
                        Image(systemName: "chevron.down")
                            .font(.caption2.weight(.semibold))
                    }
                    .font(.subheadline.weight(.semibold))
                    .opacity(0.86)
                    .frame(minHeight: 28)
                    .contentShape(.rect)
                }
                .buttonStyle(.plain)
                .accessibilityIdentifier("her-show-all")
            } else if overflows {
                Button {
                    guard scrollBox?.allowTap() != false else { return }
                    withAnimation(reduceMotion ? nil : .easeInOut(duration: 0.2)) {
                        expanded.toggle()
                    }
                } label: {
                    HStack(spacing: 4) {
                        Text(expanded ? LocalizedStringKey("Collapse") : LocalizedStringKey("Expand"))
                        Image(systemName: expanded ? "chevron.up" : "chevron.down")
                            .font(.caption2.weight(.semibold))
                    }
                    .font(.subheadline.weight(.medium))
                    .opacity(0.82)
                    .frame(minHeight: 28)
                    .contentShape(.rect)
                }
                .buttonStyle(.plain)
                .accessibilityIdentifier("bubble-fold-toggle")
            }
        }
        .onChange(of: flash) { _, newFlash in
            if newFlash != nil, overflows, !expanded {
                expanded = true
            }
        }
    }
}
