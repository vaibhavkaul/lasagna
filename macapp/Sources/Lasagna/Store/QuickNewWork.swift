import AppKit
import Foundation
import Observation

/// What a key press in the Quick new work panel does.
enum QuickKey: Equatable {
    /// Makes the work. plan starts it in Plan mode whatever the switch
    /// says; open shows it in the main window afterwards.
    case start(plan: Bool, open: Bool)
    case newline
    case close

    /// ↩ starts, ⇧↩ plans first, ⌘↩ starts and opens (⇧⌘↩ both), ⌥↩
    /// (with or without ⇧) is a new line, esc closes. Other keys are the
    /// text field's.
    static func action(keyCode: UInt16, modifiers: NSEvent.ModifierFlags) -> QuickKey? {
        let m = modifiers.intersection([.shift, .option, .command, .control])
        switch Int(keyCode) {
        case 53: // esc
            return m.isEmpty ? .close : nil
        case 36, 76: // return, keypad enter
            if m.contains(.control) { return nil }
            if m.contains(.option) { return m.contains(.command) ? nil : .newline }
            return .start(plan: m.contains(.shift), open: m.contains(.command))
        default:
            return nil
        }
    }

    /// The footer's hints, in order. Everyday work has no Plan mode.
    static func hints(everyday: Bool = false) -> [(key: String, label: String)] {
        everyday ? [("↩", "Start"), ("⌘↩", "Start and open"), ("⌥↩", "New line"), ("esc", "Close")]
            : [("↩", "Start"), ("⇧↩", "Plan first"), ("⌘↩", "Start and open"), ("⌥↩", "New line"), ("esc", "Close")]
    }
}

/// The small note after a work starts from the panel.
struct WorkStartedToast: Equatable {
    var workID: String
    var planning: Bool
    var summary: String
    /// "repo · machine", or just the machine.
    var detail: String

    var title: String { planning ? "Work started · planning first" : "Work started" }
}

/// The Quick new work panel's state and what its keys do, apart from the
/// window: the draft it keeps between openings, and starting a work from
/// it. QuickPanelController shows it; the tests drive it directly.
@MainActor
@Observable
final class QuickNewWork {
    let draft: NewWorkDraft
    /// Whether the Jira space field is open in the pills row.
    var editingSpace = false
    /// Bumped to put the cursor in the summary.
    private(set) var focusToken = 0

    @ObservationIgnored private weak var store: AppStore?
    /// Makes the work; the store's create unless a test sets it.
    @ObservationIgnored var make: (NewWorkDraft, _ forcePlan: Bool) async -> Work?
    /// Shows a work in the main window; the store's reveal unless a test
    /// sets it.
    @ObservationIgnored var reveal: (String) -> Void
    /// Set by the controller: hides the panel, and shows the toast.
    @ObservationIgnored var hide: () -> Void = {}
    @ObservationIgnored var toast: (WorkStartedToast) -> Void = { _ in }

    init(store: AppStore, draft: NewWorkDraft? = nil) {
        self.store = store
        self.draft = draft ?? NewWorkDraft()
        make = { [weak store] d, plan in
            guard let store else { return nil }
            return await d.create(in: store, forcePlan: plan)
        }
        reveal = { [weak store] id in store?.reveal(id) }
    }

    var repos: [String] { store?.catalog.repos ?? [] }

    /// Puts the cursor back in the summary.
    func focusSummary() { focusToken += 1 }

    /// The panel opened: the draft as it was, with fresh machines and
    /// helpers, Plan mode following the repo, and the cursor in place.
    func opened() {
        guard let store else { return }
        draft.everyday = store.use.isEveryday
        if draft.space.isEmpty { draft.space = store.client.config.lastJiraSpace }
        draft.followPlanMemory(repos: repos)
        focusSummary()
        Task {
            await store.refreshMachines()
            await draft.loadHelpers(store.client)
        }
    }

    /// Runs a key's action; it reports whether the key was the panel's.
    @discardableResult
    func perform(_ key: QuickKey) -> Bool {
        switch key {
        case .newline:
            return false
        case .close:
            editingSpace = false
            hide()
            return true
        case .start(let plan, let open):
            guard !draft.busy else { return true }
            Task { await start(plan: plan && !draft.everyday, open: open) }
            return true
        }
    }

    /// Makes the work. On success the panel closes, the draft empties and
    /// the toast shows (or, with open, the work shows in the main window).
    /// A failure keeps the panel open with the reason under the summary.
    func start(plan: Bool, open: Bool) async {
        guard draft.canCreate else { return }
        if store?.daemonDown == true {
            draft.error = "Lasagna isn't running. Start it from the menu bar, then try again."
            return
        }
        let note = WorkStartedToast(workID: "", planning: !draft.everyday && (draft.planMode || plan),
                                    summary: draft.trimmedSummary.isEmpty ? "New work" : draft.trimmedSummary, detail: detail)
        guard let w = await make(draft, plan) else {
            if draft.error == nil { draft.error = "The work couldn't be made." }
            return
        }
        draft.clear()
        editingSpace = false
        hide()
        if open {
            reveal(w.id)
        } else {
            var n = note
            n.workID = w.id
            toast(n)
        }
    }

    /// "repo · machine" for the toast.
    var detail: String {
        let machine = draft.node.isEmpty ? "This Mac" : draft.node
        if draft.everyday { return machine }
        return [draft.repo(in: repos), machine].compactMap { $0 }.joined(separator: " · ")
    }

    /// Images pasted into the summary: attached as the sheet does.
    func pasteImage() -> Bool {
        guard let pasted = Attachments.pasted() else { return false }
        let draft = draft
        Task { draft.images += await Attachments.load(pasted) }
        return true
    }
}
