import AppKit
import Foundation
import UserNotifications

/// Posts the app's notifications and turns their actions into answers.
/// Permission prompts get Allow and Decline, Lasagna's approvals Approve and
/// Decline, the rest Open; clicking one opens its work.
final class Notifier: NSObject, UNUserNotificationCenterDelegate, @unchecked Sendable {
    enum Action {
        case open(work: String)
        case answer(work: String, seen: String, key: String)
        case decide(approval: String, approve: Bool)
    }

    private let onAction: @MainActor (Action) -> Void
    /// Whether a work is shown in Lasagna's frontmost window: a banner
    /// about it is left out, one about any other work shows.
    private let isFront: @MainActor (String) -> Bool
    /// The center, or nil when the app runs outside its bundle (swift run,
    /// tests), where macOS has no app to post for.
    private let center: UNUserNotificationCenter?

    init(isFront: @escaping @MainActor (String) -> Bool = { _ in false }, onAction: @escaping @MainActor (Action) -> Void) {
        self.onAction = onAction
        self.isFront = isFront
        center = Bundle.main.bundleIdentifier == nil ? nil : UNUserNotificationCenter.current()
        super.init()
        guard let center else { return }
        center.delegate = self
        let allow = UNNotificationAction(identifier: "ALLOW", title: "Allow")
        let decline = UNNotificationAction(identifier: "DECLINE", title: "Decline", options: [.destructive])
        let approve = UNNotificationAction(identifier: "APPROVE", title: "Approve")
        let open = UNNotificationAction(identifier: "OPEN", title: "Open", options: [.foreground])
        center.setNotificationCategories([
            UNNotificationCategory(identifier: NoteCategory.permission, actions: [allow, decline], intentIdentifiers: []),
            UNNotificationCategory(identifier: NoteCategory.approval, actions: [approve, decline], intentIdentifiers: []),
            UNNotificationCategory(identifier: NoteCategory.open, actions: [open], intentIdentifiers: []),
        ])
    }

    /// Asks once for permission to notify; macOS remembers the answer.
    func requestPermission() {
        center?.requestAuthorization(options: [.alert, .sound, .badge]) { _, _ in }
    }

    func apply(_ d: NoteDiff, settings: AppSettings) {
        guard let center else { return }
        if !d.remove.isEmpty {
            center.removeDeliveredNotifications(withIdentifiers: d.remove)
            center.removePendingNotificationRequests(withIdentifiers: d.remove)
        }
        for n in d.post where settings.notifies(n.kind) {
            let c = UNMutableNotificationContent()
            c.title = n.title
            c.subtitle = n.subtitle
            c.body = n.body
            c.categoryIdentifier = n.category
            c.threadIdentifier = n.workID ?? n.id
            var info = n.info
            info["work"] = n.workID ?? ""
            c.userInfo = info
            if n.kind == .prompt || n.kind == .approval { c.sound = .default }
            // The same id replaces the notification about the same thing.
            center.add(UNNotificationRequest(identifier: n.id, content: c, trigger: nil))
        }
    }

    /// Posts what a workflow wants the user to see: a "notify" event,
    /// which changes nothing the store keeps, so it isn't a NoteDiff.
    func post(_ n: Notice, workTitle: String?, front: String?, settings: AppSettings) {
        guard let center, settings.notifies(.workflow) else { return }
        if let w = n.work, w == front, NSApp.isActive { return }
        let c = UNMutableNotificationContent()
        c.title = n.title
        c.subtitle = workTitle ?? ""
        c.body = n.body ?? ""
        c.categoryIdentifier = NoteCategory.open
        c.threadIdentifier = n.work ?? "workflows"
        c.userInfo = ["work": n.work ?? ""]
        center.add(UNNotificationRequest(identifier: "workflow-" + UUID().uuidString, content: c, trigger: nil))
    }

    // Shown as a banner even while the app is active, on another work: only
    // the work in Lasagna's frontmost window goes without.
    func userNotificationCenter(_ center: UNUserNotificationCenter, willPresent notification: UNNotification,
                                withCompletionHandler done: @escaping (UNNotificationPresentationOptions) -> Void) {
        let work = (notification.request.content.userInfo["work"] as? String) ?? ""
        let front = isFront
        Task { @MainActor in
            done(!work.isEmpty && front(work) ? [] : [.banner, .sound, .list])
        }
    }

    func userNotificationCenter(_ center: UNUserNotificationCenter, didReceive response: UNNotificationResponse,
                                withCompletionHandler done: @escaping () -> Void) {
        let info = response.notification.request.content.userInfo as? [String: String] ?? [:]
        let work = info["work"] ?? ""
        let action: Action
        switch response.actionIdentifier {
        case "ALLOW":
            action = .answer(work: work, seen: info["seen"] ?? "", key: info["allow"] ?? "")
        case "DECLINE" where info["approval"] != nil:
            action = .decide(approval: info["approval"]!, approve: false)
        case "DECLINE":
            action = .answer(work: work, seen: info["seen"] ?? "", key: info["decline"] ?? "")
        case "APPROVE":
            action = .decide(approval: info["approval"] ?? "", approve: true)
        default:
            action = .open(work: work)
        }
        center.removeDeliveredNotifications(withIdentifiers: [response.notification.request.identifier])
        let run = onAction
        Task { @MainActor in
            run(action)
            done()
        }
    }
}
