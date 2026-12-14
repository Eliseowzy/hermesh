import SwiftUI
import UIKit

/// Multi-line composer input backed by native `UITextView`.
///
/// Gives Session and Her reliable native iOS text selection, "Select All", Undo, and a
/// destructive-but-undoable "Clear" action right in the system edit menu.
struct ComposerTextView: UIViewRepresentable {
    let placeholder: String
    @Binding var text: String
    @Binding var isFocused: Bool
    var minLines: Int = 1
    var maxLines: Int = 6
    var monospaced: Bool = false

    @Environment(\.isEnabled) private var isEnabled

    func makeCoordinator() -> Coordinator {
        Coordinator(parent: self)
    }

    func makeUIView(context: Context) -> ComposerUITextView {
        let view = ComposerUITextView()
        view.delegate = context.coordinator
        let font = Self.resolveFont(monospaced: monospaced)
        view.font = font
        view.placeholderLabel.font = font
        view.placeholderLabel.text = placeholder
        view.accessibilityLabel = placeholder
        view.text = text
        view.isEditable = isEnabled
        view.isSelectable = isEnabled
        view.maxVisibleHeight = ceil(font.lineHeight * CGFloat(max(minLines, maxLines)))
        view.syncPlaceholder()
        return view
    }

    func updateUIView(_ uiView: ComposerUITextView, context: Context) {
        context.coordinator.parent = self

        let font = Self.resolveFont(monospaced: monospaced)
        if uiView.font != font {
            uiView.font = font
            uiView.placeholderLabel.font = font
            uiView.invalidateIntrinsicContentSize()
        }

        if uiView.placeholderLabel.text != placeholder {
            uiView.placeholderLabel.text = placeholder
            uiView.accessibilityLabel = placeholder
        }

        if uiView.isEditable != isEnabled {
            uiView.isEditable = isEnabled
        }
        if uiView.isSelectable != isEnabled {
            uiView.isSelectable = isEnabled
        }

        let maxVisible = ceil(font.lineHeight * CGFloat(max(minLines, maxLines)))
        if uiView.maxVisibleHeight != maxVisible {
            uiView.maxVisibleHeight = maxVisible
            uiView.syncScrollEnabled()
            uiView.invalidateIntrinsicContentSize()
        }

        // Never overwrite while IME (e.g. Chinese pinyin) is composing marked text.
        if uiView.markedTextRange == nil, uiView.text != text {
            context.coordinator.isUpdatingFromSwiftUI = true
            uiView.text = text
            context.coordinator.isUpdatingFromSwiftUI = false
            uiView.syncScrollEnabled()
            uiView.invalidateIntrinsicContentSize()
        }

        uiView.syncPlaceholder()

        if isFocused && isEnabled {
            if !uiView.isFirstResponder {
                if uiView.window != nil {
                    uiView.pendingFocus = false
                    DispatchQueue.main.async { [weak uiView, weak coordinator = context.coordinator] in
                        guard let uiView, let coordinator,
                              coordinator.parent.isFocused,
                              uiView.isEditable,
                              uiView.window != nil,
                              !uiView.isFirstResponder else { return }
                        uiView.becomeFirstResponder()
                    }
                } else {
                    uiView.pendingFocus = true
                }
            }
        } else {
            uiView.pendingFocus = false
            if uiView.isFirstResponder {
                // Defer resignFirstResponder out of SwiftUI's updateUIView pass so keyboard
                // dismissal never re-enters layout/sheet presentation in the same transaction.
                DispatchQueue.main.async { [weak uiView, weak coordinator = context.coordinator] in
                    guard let uiView, let coordinator,
                          !(coordinator.parent.isFocused && uiView.isEditable),
                          uiView.isFirstResponder else { return }
                    uiView.resignFirstResponder()
                }
            }
        }
    }

    func sizeThatFits(_ proposal: ProposedViewSize, uiView: ComposerUITextView, context: Context) -> CGSize? {
        let font = uiView.font ?? Self.resolveFont(monospaced: monospaced)
        let lineHeight = font.lineHeight
        let minHeight = ceil(lineHeight * CGFloat(max(1, minLines)))
        let maxHeight = ceil(lineHeight * CGFloat(max(minLines, maxLines)))
        let finiteWidth = proposal.width.flatMap { $0.isFinite && $0 > 0 ? $0 : nil }
        let measureWidth = finiteWidth ?? (uiView.bounds.width > 0 ? uiView.bounds.width : 300)
        let desired: CGFloat
        if uiView.text.isEmpty, uiView.markedTextRange == nil {
            desired = minHeight
        } else {
            let fitted = uiView.sizeThatFits(CGSize(width: measureWidth, height: .greatestFiniteMagnitude)).height
            desired = min(max(ceil(fitted), minHeight), maxHeight)
        }
        let height: CGFloat
        if let proposedHeight = proposal.height, proposedHeight.isFinite {
            height = min(desired, max(0, proposedHeight))
        } else {
            height = desired
        }
        return CGSize(width: proposal.width ?? measureWidth, height: height)
    }

    private static func resolveFont(monospaced: Bool) -> UIFont {
        let body = UIFont.preferredFont(forTextStyle: .body)
        if monospaced {
            return UIFont.monospacedSystemFont(ofSize: body.pointSize, weight: .regular)
        }
        return body
    }

    final class Coordinator: NSObject, UITextViewDelegate {
        var parent: ComposerTextView
        var isUpdatingFromSwiftUI = false

        init(parent: ComposerTextView) {
            self.parent = parent
        }

        func textViewDidBeginEditing(_ textView: UITextView) {
            if !parent.isFocused {
                parent.isFocused = true
            }
        }

        func textViewDidEndEditing(_ textView: UITextView) {
            if parent.isFocused {
                DispatchQueue.main.async { [weak self, weak textView] in
                    guard let self, let textView, !textView.isFirstResponder, self.parent.isFocused else { return }
                    self.parent.isFocused = false
                }
            }
        }

        func textViewDidChange(_ textView: UITextView) {
            guard !isUpdatingFromSwiftUI else { return }
            let current = textView.text ?? ""
            if parent.text != current {
                parent.text = current
            }
            if let tv = textView as? ComposerUITextView {
                tv.syncPlaceholder()
                tv.syncScrollEnabled()
            }
            textView.invalidateIntrinsicContentSize()
        }

        func textView(_ textView: UITextView, editMenuForTextIn range: NSRange, suggestedActions: [UIMenuElement]) -> UIMenu? {
            guard textView.isEditable, !(textView.text ?? "").isEmpty else {
                return UIMenu(children: suggestedActions)
            }
            let clear = UIAction(
                title: String(localized: "Clear"),
                image: UIImage(systemName: "trash"),
                attributes: .destructive
            ) { [weak self, weak textView] _ in
                guard let self, let textView else { return }
                self.clearAll(in: textView)
            }
            return UIMenu(children: [clear] + suggestedActions)
        }

        /// Replaces the whole document through `UITextInput` so UIKit records it on `undoManager`.
        private func clearAll(in textView: UITextView) {
            textView.unmarkText()
            guard let fullRange = textView.textRange(from: textView.beginningOfDocument, to: textView.endOfDocument) else { return }
            textView.replace(fullRange, withText: "")
            textView.selectedRange = NSRange(location: 0, length: 0)
        }
    }
}

final class ComposerUITextView: UITextView {
    let placeholderLabel = UILabel()
    var pendingFocus = false
    var maxVisibleHeight: CGFloat = 0
    private var lastBoundsHeight: CGFloat = 0

    override init(frame: CGRect, textContainer: NSTextContainer?) {
        super.init(frame: frame, textContainer: textContainer)
        backgroundColor = .clear
        textColor = .label
        tintColor = UIColor(named: "AccentColor") ?? .tintColor
        textContainerInset = .zero
        self.textContainer.lineFragmentPadding = 0
        adjustsFontForContentSizeCategory = true
        isEditable = true
        isSelectable = true
        isScrollEnabled = false
        showsHorizontalScrollIndicator = false
        alwaysBounceVertical = false
        keyboardDismissMode = .none

        placeholderLabel.numberOfLines = 1
        placeholderLabel.lineBreakMode = .byTruncatingTail
        placeholderLabel.textColor = .placeholderText
        placeholderLabel.isUserInteractionEnabled = false
        placeholderLabel.isAccessibilityElement = false
        placeholderLabel.translatesAutoresizingMaskIntoConstraints = false
        addSubview(placeholderLabel)
        NSLayoutConstraint.activate([
            placeholderLabel.topAnchor.constraint(equalTo: frameLayoutGuide.topAnchor),
            placeholderLabel.leadingAnchor.constraint(equalTo: frameLayoutGuide.leadingAnchor),
            placeholderLabel.trailingAnchor.constraint(equalTo: frameLayoutGuide.trailingAnchor),
        ])
    }

    @available(*, unavailable)
    required init?(coder: NSCoder) { fatalError() }

    override func didMoveToWindow() {
        super.didMoveToWindow()
        if window != nil, pendingFocus, isEditable, !isFirstResponder {
            pendingFocus = false
            becomeFirstResponder()
        }
    }

    override func canPerformAction(_ action: Selector, withSender sender: Any?) -> Bool {
        if action == #selector(UIResponderStandardEditActions.selectAll(_:)) {
            let current = text ?? ""
            return isSelectable && !current.isEmpty && selectedRange.length < (current as NSString).length
        }
        return super.canPerformAction(action, withSender: sender)
    }

    override func layoutSubviews() {
        super.layoutSubviews()
        let heightShrank = bounds.height > 0 && lastBoundsHeight > bounds.height + 0.5
        lastBoundsHeight = bounds.height
        syncScrollEnabled()
        if heightShrank, isScrollEnabled, isFirstResponder {
            scrollRangeToVisible(selectedRange)
        }
    }

    func syncPlaceholder() {
        placeholderLabel.isHidden = !(text ?? "").isEmpty || markedTextRange != nil
    }

    func syncScrollEnabled() {
        guard bounds.width > 0, maxVisibleHeight > 0 else { return }
        let visibleHeight = bounds.height > 0 ? min(maxVisibleHeight, bounds.height) : maxVisibleHeight
        let fitted = sizeThatFits(CGSize(width: bounds.width, height: .greatestFiniteMagnitude)).height
        let shouldScroll = ceil(fitted) > visibleHeight + 0.5
        if isScrollEnabled != shouldScroll {
            isScrollEnabled = shouldScroll
            if !shouldScroll {
                contentOffset = .zero
            } else if isFirstResponder {
                scrollRangeToVisible(selectedRange)
            }
        }
    }
}
