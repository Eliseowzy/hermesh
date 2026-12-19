import HermeshKit
import HermeshSessions
import SwiftUI
import UserNotifications

@main
struct HermeshApp: App {
    @UIApplicationDelegateAdaptor(AppDelegate.self) private var delegate
    @State private var model = AppModel.shared
    @Environment(\.scenePhase) private var scenePhase
    /// Light or dark: the system's ("system"), or one the owner chose in Account.
    @AppStorage("appearance") private var appearance = "system"

    init() {
        SigningPreview.device = .iPhone
    }

    /// The first run, or starting with nothing kept (the first run follows), outside its sample workspace.
    private var inInk: Bool {
        (model.phase == .onboarding || (model.phase == .starting && !model.hasWorld)) && !model.inDemo
    }

    var body: some Scene {
        WindowGroup {
            RootView()
                .environment(model)
                // The first run is in ink, whatever the appearance (docs/cold-start-iphone.md); its sample workspace is not.
                .preferredColorScheme(inInk ? .dark : appearance == "light" ? .light : appearance == "dark" ? .dark : nil)
                .task {
                    if !ProcessInfo.processInfo.arguments.contains("-HermeshTestScreen") {
                        await model.start()
                    }
                }
                .onOpenURL { url in model.open(url) }
                .onChange(of: scenePhase, initial: true) { _, phase in
                    switch phase {
                    case .active: model.foreground()
                    case .background: model.background()
                    default: break
                    }
                }
        }
    }
}

/// The push token, notifications shown while the app is in front, and
/// what a tap or an action on a notification does.
final class AppDelegate: NSObject, UIApplicationDelegate, UNUserNotificationCenterDelegate {
    func application(_ application: UIApplication, didFinishLaunchingWithOptions launchOptions: [UIApplication.LaunchOptionsKey: Any]? = nil) -> Bool {
        let center = UNUserNotificationCenter.current()
        center.delegate = self
        // A question with options gets a category of its own (the
        // notification extension makes it); this one is for the rest.
        let reply = UNTextInputNotificationAction(identifier: "reply", title: String(localized: "Answer…"), options: [.authenticationRequired],
                                                  textInputButtonTitle: String(localized: "Answer"), textInputPlaceholder: "")
        center.setNotificationCategories([UNNotificationCategory(identifier: "question", actions: [reply], intentIdentifiers: [])])
        return true
    }

    func application(_ application: UIApplication, didRegisterForRemoteNotificationsWithDeviceToken deviceToken: Data) {
        Push.shared.token = deviceToken.map { String(format: "%02x", $0) }.joined()
        Task { await Push.shared.register(api: AppModel.shared.api?.live) }
    }

    func application(_ application: UIApplication, didFailToRegisterForRemoteNotificationsWithError error: Error) {}

    /// A background push: notifications the owner has dealt with on another device.
    @MainActor
    func application(_ application: UIApplication, didReceiveRemoteNotification userInfo: [AnyHashable: Any]) async -> UIBackgroundFetchResult {
        let threads = NoticeSettled.threads(userInfo)
        guard !threads.isEmpty else { return .noData }
        await AppModel.shared.takeBackNotices { NoticeSettled.covers(threads, $0) }
        return .newData
    }

    /// Upright, but for Computer Control's page, which may be held sideways; any way on iPad. (-HermeshTestTurns YES: every
    /// page turns, so WideUITests reaches the wide layout on an iPhone Pro Max, as iPhone Duo's inner display does.)
    func application(_ application: UIApplication, supportedInterfaceOrientationsFor window: UIWindow?) -> UIInterfaceOrientationMask {
        if ScreenOrientation.turnsFreely { return .all }
        return UserDefaults.standard.bool(forKey: "HermeshTestTurns") ? .allButUpsideDown : ScreenOrientation.allowed
    }

    /// Match the visible page even when the notification extension did not run.
    @MainActor
    func userNotificationCenter(_ center: UNUserNotificationCenter, willPresent notification: UNNotification) async -> UNNotificationPresentationOptions {
        let envelope = notification.request.content.userInfo["hermesh"] as? [String: Any]
        let info = Push.info(notification)
        let model = AppModel.shared
        if let machine = info["her"] as? String, let bot = info["bot"] as? String,
           model.isShowingHer(machineID: machine, botID: bot) {
            model.syncBadge(force: true)
            return []
        }
        if let session = info["session"] as? String, !session.isEmpty, model.isShowing(session: session) {
            model.syncBadge(force: true)
            return []
        }
        if let code = info["pairing"] as? String, model.sheet == .pairing(code) {
            model.syncBadge(force: true)
            return []
        }
        if envelope?["k"] as? String == "session_started" { return [.list] }
        return [.banner, .list, .sound]
    }

    func userNotificationCenter(_ center: UNUserNotificationCenter, didReceive response: UNNotificationResponse) async {
        await AppModel.shared.handle(response)
    }
}
