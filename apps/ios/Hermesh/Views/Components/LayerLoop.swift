import SwiftUI
import UIKit

// Motion that stays on a page for as long as something is at work is the render server's to play, never the app's:
// a view that SwiftUI animates forever (`repeatForever`, `TimelineView(.animation)`) has the whole page it is on
// evaluated at every frame of the display, for as long as it is there, seen or not. One dot breathing on a long
// conversation was a fifth of a core. A layer's animation costs the app nothing while it plays, stops by itself
// while its view is in no window, and may say how few frames a second it needs.

/// Layers that the render server animates, made by `make`. They are made again when `key` changes, with the size,
/// with light and dark, and when the app comes back to the front (a layer's animations go when the app leaves);
/// `paused`, or in no window, they are made still.
struct LayerLoop: View {
    var key: AnyHashable = 0
    var paused = false
    let make: (LayerLoopContext) -> Void

    // Never touched: a UIKit view under a finger takes the tap from the button it is drawn in.
    var body: some View { LayerLoopLayers(key: key, paused: paused, make: make).allowsHitTesting(false) }
}

private struct LayerLoopLayers: UIViewRepresentable {
    let key: AnyHashable
    let paused: Bool
    let make: (LayerLoopContext) -> Void

    func makeUIView(context: Context) -> LayerLoopUIView { LayerLoopUIView() }

    func updateUIView(_ view: LayerLoopUIView, context: Context) {
        view.make = make
        if view.key != key || view.paused != paused {
            view.key = key
            view.paused = paused
            view.rebuild()
        }
    }

    final class LayerLoopUIView: UIView {
        var make: ((LayerLoopContext) -> Void)?
        var key: AnyHashable = 0
        var paused = false
        private var builtSize = CGSize.zero
        private var builtMoving = false

        override init(frame: CGRect) {
            super.init(frame: frame)
            isUserInteractionEnabled = false
            backgroundColor = .clear
            NotificationCenter.default.addObserver(self, selector: #selector(rebuild), name: UIApplication.didBecomeActiveNotification, object: nil)
            registerForTraitChanges([UITraitUserInterfaceStyle.self]) { (view: LayerLoopUIView, _) in view.rebuild() }
        }

        required init?(coder: NSCoder) { fatalError() }

        override func didMoveToWindow() {
            super.didMoveToWindow()
            if (window != nil && !paused) != builtMoving { rebuild() }
        }

        override func layoutSubviews() {
            super.layoutSubviews()
            if bounds.size != builtSize { rebuild() }
        }

        @objc func rebuild() {
            layer.sublayers?.forEach { $0.removeFromSuperlayer() }
            layer.removeAllAnimations()
            builtSize = bounds.size
            builtMoving = window != nil && !paused
            guard bounds.width > 0, bounds.height > 0, let make else { return }
            CATransaction.begin()
            CATransaction.setDisableActions(true)
            make(LayerLoopContext(host: layer, size: bounds.size, traits: traitCollection, moving: builtMoving))
            CATransaction.commit()
        }
    }
}

/// What a LayerLoop's layers are made in.
struct LayerLoopContext {
    /// The view's layer: sublayers go here (or it is animated itself, as a mask's opacity).
    let host: CALayer
    let size: CGSize
    let traits: UITraitCollection
    /// False while paused or in no window: `loop` adds nothing.
    let moving: Bool

    /// A colour as it is in this light or dark.
    func color(_ c: UIColor) -> CGColor { c.resolvedColor(with: traits).cgColor }

    /// The app's accent, as SwiftUI's `Color.accentColor`.
    var accent: UIColor { UIColor(named: "AccentColor") ?? .tintColor }

    /// Plays `animation` on `layer` for ever, in step with every other loop of the same `period` (the time from one
    /// start to the next: twice the duration of one that goes back the way it came), at `fps` frames a second at most.
    func loop(_ animation: CAAnimation, on layer: CALayer, key: String, period: CFTimeInterval, fps: Float = 30) {
        guard moving else { return }
        animation.repeatCount = .infinity
        animation.isRemovedOnCompletion = false
        animation.beginTime = syncedBeginTime(for: host, period: period)
        animation.preferredFrameRateRange = CAFrameRateRange(minimum: fps, maximum: fps, preferred: fps)
        layer.add(animation, forKey: key)
    }

    /// A value going from one end to the other in `duration`, and back when `reverses`.
    func basic(_ keyPath: String, from: Any, to: Any, duration: CFTimeInterval, timing: CAMediaTimingFunction, reverses: Bool = false) -> CABasicAnimation {
        let a = CABasicAnimation(keyPath: keyPath)
        a.fromValue = from
        a.toValue = to
        a.duration = duration
        a.timingFunction = timing
        a.autoreverses = reverses
        return a
    }
}

extension CAMediaTimingFunction {
    /// SwiftUI's `.easeInOut` and `.easeOut`.
    static let easeInOut = CAMediaTimingFunction(name: .easeInEaseOut)
    static let easeOut = CAMediaTimingFunction(name: .easeOut)
    static let linear = CAMediaTimingFunction(name: .linear)
    /// Half a sine wave: what `(1 - cos x) / 2` and `(sin x + 1) / 2` do between their ends.
    static let sine = CAMediaTimingFunction(controlPoints: 0.37, 0, 0.63, 1)
}

extension View {
    /// Fades between two opacities for ever, there and back in twice `duration`, played by the render server
    /// (as `.opacity` animated with `repeatForever(autoreverses: true)`, which the app plays). What it shows is
    /// clipped to its bounds.
    func breathes(from: Double = 1, to: Double, duration: CFTimeInterval, timing: CAMediaTimingFunction = .easeInOut, on: Bool = true) -> some View {
        mask {
            LayerLoop(key: [from, to, duration], paused: !on) { c in
                c.host.backgroundColor = UIColor.black.cgColor
                c.host.opacity = Float(from)
                c.loop(c.basic("opacity", from: from, to: to, duration: duration, timing: timing, reverses: true), on: c.host, key: "breathe", period: 2 * duration)
            }
        }
    }
}

/// A band of light crossing from the leading edge to the trailing one for ever, played by the render server:
/// `stops` across a layer `band` times as wide as the view, its leading edge going from `from` to `to` (in widths
/// of the view) in `duration`.
struct SweepLoop: View {
    let stops: [(color: UIColor, location: Double)]
    let band: CGFloat
    let from: CGFloat
    let to: CGFloat
    let duration: CFTimeInterval
    var paused = false

    var body: some View {
        LayerLoop(key: [Double(band), Double(from), Double(to), duration], paused: paused) { c in
            let g = CAGradientLayer()
            g.colors = stops.map { c.color($0.color) }
            g.locations = stops.map { NSNumber(value: $0.location) }
            g.startPoint = CGPoint(x: 0, y: 0.5)
            g.endPoint = CGPoint(x: 1, y: 0.5)
            g.anchorPoint = CGPoint(x: 0, y: 0.5)
            g.bounds = CGRect(x: 0, y: 0, width: c.size.width * band, height: c.size.height)
            g.position = CGPoint(x: c.size.width * from, y: c.size.height / 2)
            c.host.addSublayer(g)
            c.loop(c.basic("position.x", from: c.size.width * from, to: c.size.width * to, duration: duration, timing: .linear), on: g, key: "sweep", period: duration)
        }
    }
}
