import AppKit
import Foundation
import Observation
import OSLog

/// One work's chat as far as it was loaded: the newest page first, older
/// pages as the user scrolls up, and live items from events.
///
/// It also keeps an index of its items by id and a short log of where each
/// recent change started, so taking in an event and redrawing after one
/// never walks or compares the whole chat. Neither counts for equality.
struct ChatThread: Equatable {
    var items: [ChatItem] {
        get { stored }
        set {
            stored = newValue
            index = nil
            edited(from: 0)
        }
    }
    /// Pages further back start from here; nil when there is nothing older.
    var cursor: String?
    var loaded = false
    var loading = false
    var error: String?
    private let nativeSource: Work.NativeChatSource?
    private(set) var latestNativeReplyID: String?
    private(set) var nativeTurn: NativeTurn?

    private var stored: [ChatItem] = []
    private var index: [String: Int]?
    /// Tells this chat from another one, such as the same work's chat
    /// loaded again.
    private(set) var token = Int.random(in: 0...Int.max)
    /// How many changes the items have had.
    private(set) var revision = 0
    /// The most recent changes: each one's revision and its first item.
    private var edits: [(revision: Int, from: Int)] = []
    private static let kept = 32

    init(items: [ChatItem] = [], cursor: String? = nil, loaded: Bool = false, loading: Bool = false,
         error: String? = nil, nativeSource: Work.NativeChatSource? = nil) {
        stored = items
        self.cursor = cursor
        self.loaded = loaded
        self.loading = loading
        self.error = error
        self.nativeSource = nativeSource
    }

    static func == (a: ChatThread, b: ChatThread) -> Bool {
        a.stored == b.stored && a.cursor == b.cursor && a.loaded == b.loaded && a.loading == b.loading
            && a.error == b.error && a.nativeSource == b.nativeSource && a.nativeTurn == b.nativeTurn
    }

    /// The first item changed since `revision` of this same chat (count
    /// when only items were added), or nil when that isn't known any more
    /// and the reader should look at the whole chat.
    func firstChange(since revision: Int, token: Int) -> Int? {
        guard token == self.token, revision <= self.revision else { return nil }
        if revision == self.revision { return stored.count }
        guard let oldest = edits.first, oldest.revision <= revision + 1 else { return nil }
        return edits.filter { $0.revision > revision }.map(\.from).min()
    }

    private mutating func edited(from i: Int) {
        revision += 1
        edits.append((revision, i))
        if edits.count > Self.kept { edits.removeFirst(edits.count - Self.kept) }
    }

    /// The index by id, made again when it doesn't cover the items.
    private mutating func ensureIndex() {
        if let index, index.count == stored.count { return }
        var map: [String: Int] = [:]
        map.reserveCapacity(stored.count)
        for (i, item) in stored.enumerated() { map[item.id] = i }
        index = map
    }

    /// Puts items from an event in: a known item is replaced (a group of
    /// tool calls grew), a new one goes at the end. Says whether anything
    /// changed.
    @discardableResult
    mutating func merge(_ new: [ChatItem], turn: NativeTurn? = nil) -> Bool {
        // A turn can finish without adding a message. Ignore late updates
        // from a previous session, including when a new chat is loading.
        var turnChanged = false
        if let turn, turn.session == nativeSource?.session, turn != nativeTurn {
            nativeTurn = turn
            turnChanged = true
        }
        guard !new.isEmpty else { return turnChanged }
        ensureIndex()
        var first = Int.max
        for item in new where accepts(item.id) {
            if let i = index?[item.id] {
                if stored[i] != item, nativeToolTransition(from: stored[i], to: item) != false {
                    stored[i] = item
                    first = min(first, i)
                }
            } else {
                index?[item.id] = stored.count
                first = min(first, stored.count)
                stored.append(item)
                if nativeSource != nil && item.kind == ChatKind.assistant { latestNativeReplyID = item.id }
            }
        }
        guard first != .max else { return turnChanged }
        edited(from: first)
        return true
    }

    /// Native tools keep their row through foreground execution, a possible
    /// background continuation, and the final result. Compare those stages
    /// before considering which source delivered the update.
    private func nativeToolTransition(from current: ChatItem, to incoming: ChatItem) -> Bool? {
        guard nativeSource != nil, current.kind == ChatKind.tools, incoming.kind == ChatKind.tools,
              let calls = current.calls, calls.count == 1,
              let updates = incoming.calls, updates.count == 1 else { return nil }
        let before = calls[0], after = updates[0]
        if (before.background == true) != (after.background == true) { return after.background == true }
        if before.isRunning != after.isRunning { return before.isRunning }
        guard !after.isRunning else { return nil }
        if (before.exitCode != nil) != (after.exitCode != nil) { return after.exitCode != nil }

        // The daemon can append excerpts or links to an already stopped call.
        let oldDetail = before.detail ?? "", newDetail = after.detail ?? ""
        if oldDetail != newDetail {
            if newDetail.hasPrefix(oldDetail) { return true }
            if oldDetail.hasPrefix(newDetail) { return false }
        }
        let oldLinks = before.links ?? [], newLinks = after.links ?? []
        if oldLinks != newLinks {
            if newLinks.starts(with: oldLinks) { return true }
            if oldLinks.starts(with: newLinks) { return false }
        }
        return nil
    }

    func accepts(_ itemID: String) -> Bool {
        guard let nativeSource else { return true }
        guard let session = nativeSource.session else { return false }
        // Work updates and chat updates can arrive in either order.
        return itemID.hasPrefix(session + ":")
    }

    mutating func replaceNative(_ reset: NativeReset, items: [ChatItem], turn: NativeTurn?) -> Bool {
        guard let source = nativeSource, source.session == reset.session else { return false }
        // A new token also rejects pre-rotation HTTP pages still in flight.
        self = ChatThread(loaded: true, nativeSource: source)
        if accepts(reset.cursor) { cursor = reset.cursor }
        merge(items, turn: turn)
        return true
    }

    /// The same chat at the same change, told apart without comparing
    /// items.
    func isSame(as other: ChatThread) -> Bool {
        token == other.token && revision == other.revision && cursor == other.cursor
            && loaded == other.loaded && loading == other.loading && error == other.error && nativeTurn == other.nativeTurn
    }

    func showsWorking(for work: Work) -> Bool {
        guard loaded, !work.isOffline, !work.isWaitingForCodexConversation else { return false }
        guard work.nativeChatSource != nil else { return work.isWorking }
        return nativeTurn?.working ?? (work.activity == "active")
    }

    /// The live items a reload keeps: those that arrived while it loaded
    /// (not held before it started) and aren't in the page it got.
    static func heardDuringLoad(_ live: [ChatItem], held: Set<String>, page: [ChatItem]) -> [ChatItem] {
        let inPage = Set(page.map(\.id))
        return live.filter { !held.contains($0.id) && !inPage.contains($0.id) }
    }

    /// Puts new older rows in front. An overlapping page can also advance
    /// an already visible tool without moving the row.
    mutating func prepend(_ page: ChatPage) {
        ensureIndex()
        var older: [ChatItem] = []
        var olderIndex: [String: Int] = [:]
        var first = Int.max
        for item in page.items where accepts(item.id) {
            if let i = index?[item.id] {
                if nativeToolTransition(from: stored[i], to: item) == true {
                    stored[i] = item
                    first = min(first, i)
                }
            } else if let i = olderIndex[item.id] {
                if nativeToolTransition(from: older[i], to: item) == true { older[i] = item }
            } else {
                olderIndex[item.id] = older.count
                older.append(item)
            }
        }
        if !older.isEmpty {
            items = older + stored
        } else if first != .max {
            edited(from: first)
        }
        cursor = !page.cursor.isEmpty && accepts(page.cursor) ? page.cursor : nil
    }
}

/// Plan helpers: where a chat's plan round is.
extension StoreState {
    /// The plan round that waits with a plan, from a chat's items: the
    /// latest workflow item with a round that isn't approved or ended.
    static func planRound(in items: [ChatItem]) -> WorkflowRun? {
        for it in items.reversed() where it.kind == ChatKind.workflow {
            if let r = it.workflow, let p = r.planning {
                return p.isOpen ? r : nil
            }
        }
        return nil
    }

    /// The round whose card shows with no plan dialog on screen.
    static func planCardRound(in items: [ChatItem]) -> WorkflowRun? {
        guard let r = planRound(in: items), r.planning?.needsCard == true else { return nil }
        return r
    }
}

/// What the app knows, and how each event changes it. Kept apart from the
/// store's actions so it can be tested without a daemon.
struct StoreState: Equatable {
    var works: [Work] = []
    var chats: [String: ChatThread] = [:]
    var prompts: [String: Prompt] = [:]
    /// What each work's build box is doing for it now.
    var boxes: [String: BoxActivity] = [:]
    /// What the reconcile and client answers go by. Never counts for
    /// equality.
    var book = Book()

    /// Which works went, and when each work was last heard of, so a late
    /// answer can't bring a gone work back and a reconcile can't drop one
    /// that came while it asked.
    struct Book: Equatable {
        /// Works removed or completed since the last snapshot listed them.
        var gone: Set<String> = []
        /// Counts the events that add or change works.
        var seq = 0
        /// The seq of each work's last "created" or "updated".
        var touched: [String: Int] = [:]
        /// The seq of the last snapshot.
        var snapshot = 0

        static func == (_: Book, _: Book) -> Bool { true }
    }

    /// Takes an event in, and says whether it changed anything. Each case
    /// compares only what it touched, so a big chat isn't compared whole.
    @discardableResult
    mutating func apply(_ ev: Event) -> Bool {
        switch ev.type {
        case .snapshot:
            // The list is exactly the daemon's open works.
            let new = (ev.works ?? []).filter { $0.status != Status.completed }
            let ids = Set(new.map(\.id))
            let kept = prompts.filter { ids.contains($0.key) }
            let sources = Dictionary(new.compactMap { w in w.nativeChatSource.map { (w.id, $0) } }, uniquingKeysWith: { a, _ in a })
            for old in works where old.nativeChatSource != sources[old.id] { chats[old.id] = nil }
            book.seq += 1
            book.snapshot = book.seq
            book.gone = book.gone.union(works.map(\.id)).subtracting(ids)
            book.touched = book.touched.filter { ids.contains($0.key) }
            defer {
                works = new
                prompts = kept
            }
            return new != works || kept.count != prompts.count
        case .created, .updated:
            guard let w = ev.work else { return false }
            if w.status == Status.completed {
                // Its record, not an open work: gone from the list.
                return apply(Event(type: .removed, id: w.id))
            }
            book.seq += 1
            book.touched[w.id] = book.seq
            book.gone.remove(w.id)
            if let i = works.firstIndex(where: { $0.id == w.id }) {
                if works[i] == w { return false }
                if works[i].nativeChatSource != w.nativeChatSource { chats[w.id] = nil }
                works[i] = w
            } else {
                works.append(w)
            }
            return true
        case .removed:
            guard let id = ev.id else { return false }
            book.gone.insert(id)
            book.touched[id] = nil
            let had = works.contains { $0.id == id } || chats[id] != nil || prompts[id] != nil || boxes[id] != nil
            works.removeAll { $0.id == id }
            chats[id] = nil
            prompts[id] = nil
            boxes[id] = nil
            return had
        case .status:
            guard let id = ev.id, let i = works.firstIndex(where: { $0.id == id }) else { return false }
            let status = ev.status ?? works[i].status
            if works[i].status == status && works[i].statusDetail == ev.detail { return false }
            let source = works[i].nativeChatSource
            works[i].status = status
            works[i].statusDetail = ev.detail
            if source != works[i].nativeChatSource { chats[id] = nil }
            return true
        case .chat:
            // A chat not opened yet loads whole when it is.
            guard let id = ev.id, var t = chats[id], t.loaded || t.loading else { return false }
            let changed: Bool
            if let reset = ev.nativeReset {
                changed = t.replaceNative(reset, items: ev.items ?? [], turn: ev.nativeTurn)
            } else {
                changed = t.merge(ev.items ?? [], turn: ev.nativeTurn)
            }
            if changed { chats[id] = t }
            return changed
        case .box:
            guard let id = ev.id else { return false }
            let new = (ev.boxActivity?.isBusy ?? false) ? ev.boxActivity : nil
            if boxes[id] == new { return false }
            boxes[id] = new
            return true
        case .prompt:
            guard let id = ev.id else { return false }
            let new = ev.prompt.flatMap { $0.isEmpty ? nil : $0 }
            if prompts[id] == new { return false }
            prompts[id] = new
            return true
        default:
            return false // a newer daemon's event
        }
    }

    /// Takes in the work a client call answered with (pinning, a build
    /// box, a PR taken off, a move, a new work). Unlike the daemon's
    /// events, an answer can be older than what came since: it changes a
    /// work the app lists, or adds a new one, but never brings back one
    /// that was removed or completed.
    @discardableResult
    mutating func applyAnswer(_ w: Work) -> Bool {
        if w.status == Status.completed {
            return apply(Event(type: .removed, id: w.id))
        }
        if book.gone.contains(w.id) && !works.contains(where: { $0.id == w.id }) { return false }
        return apply(Event(type: .updated, work: w))
    }

    /// The works to drop after asking the daemon for its list (GET
    /// /works): those it no longer lists, as they were when asking began
    /// at seq `since`. A work created or changed since, or any work after a
    /// snapshot came meanwhile, is left for the next time, so a work being
    /// made never flickers away.
    func stale(listed: [Work], since: Int) -> [String] {
        guard book.snapshot <= since else { return [] }
        let open = Set(listed.filter { $0.status != Status.completed }.map(\.id))
        return works.map(\.id).filter { id in
            !open.contains(id) && (book.touched[id] ?? 0) <= since
        }
    }

    /// The sidebar's order: pinned works first, then the rest in the daemon's
    /// order. A work's status doesn't move it, so the list stays put.
    static func sidebarOrder(_ works: [Work]) -> [Work] {
        works.filter(\.isPinned) + works.filter { !$0.isPinned }
    }

    /// The files each turn of a chat edited, by the id of the turn's last
    /// item: where its card goes. A turn runs from one thing the user said
    /// to the next. Edits by a turn's subagents count too.
    static func turnChanges(_ items: [ChatItem]) -> [String: [FileChange]] {
        turnChanges(items, from: 0)
    }

    /// The same for the turns from index `start` on, which must begin a
    /// turn (the first item, or something the user said).
    static func turnChanges(_ items: [ChatItem], from start: Int) -> [String: [FileChange]] {
        var out: [String: [FileChange]] = [:]
        var files: [FileChange] = []
        var last: String?
        func close() {
            if let last, !files.isEmpty { out[last] = files }
            files = []
        }
        func add(_ c: ChatCall) {
            if let path = c.path, !path.isEmpty, c.ok {
                if let i = files.firstIndex(where: { $0.path == path }) {
                    files[i].added += c.added ?? 0
                    files[i].removed += c.removed ?? 0
                } else {
                    files.append(FileChange(path: path, added: c.added ?? 0, removed: c.removed ?? 0))
                }
            }
            for sub in c.agent?.calls ?? [] { add(sub) }
        }
        for item in items[start...] {
            if item.kind == ChatKind.user { close() }
            for c in item.calls ?? [] { add(c) }
            last = item.id
        }
        close()
        return out
    }

    /// When the agent started on the turn it is working on: when the user
    /// last said something.
    static func turnStart(_ items: [ChatItem]) -> Date? {
        items.last { $0.kind == ChatKind.user }?.date
    }

    /// Works whose summary, tickets, repos or PRs match the search: the
    /// sidebar's search and the ⌘K switcher.
    static func filter(_ works: [Work], _ query: String) -> [Work] {
        let q = query.trimmingCharacters(in: .whitespaces).lowercased()
        guard !q.isEmpty else { return works }
        return works.filter { w in
            var hay = [w.summary, w.id, w.agentName ?? ""] + w.repoNames
            for t in w.tickets ?? [] { hay += [t.key, t.title ?? ""] }
            for (_, p) in w.allPRs { hay += ["#\(p.number)", p.title ?? "", p.url] }
            return hay.contains { $0.lowercased().contains(q) }
        }
    }
}

/// One file a turn edited, with the lines it added and removed.
struct FileChange: Hashable {
    var path: String
    var added: Int
    var removed: Int
}

enum SheetKind: Identifiable, Equatable {
    case newWork
    case newProject
    case complete(String)
    case addLink(String)
    /// Renaming a work's doc, by its number.
    case renameLink(String, Int)
    case renameProject(String)
    case renameAgent(String)
    case diff(String)
    /// A work's plan, big.
    case plan(String)
    case ship(String)
    /// Moving a work to the named machine.
    case move(String, String)
    /// Open on Phone, for a work or for Lasagna as a whole.
    case phone(String?)
    /// Sending a work to the workshop, through intake.
    case intake(String)

    var id: String {
        switch self {
        case .newWork: return "new"
        case .newProject: return "new-project"
        case .complete(let id): return "complete-" + id
        case .addLink(let id): return "link-" + id
        case .renameLink(let id, let n): return "rename-link-\(id)-\(n)"
        case .renameProject(let id): return "rename-" + id
        case .renameAgent(let id): return "rename-agent-" + id
        case .diff(let id): return "diff-" + id
        case .plan(let id): return "plan-" + id
        case .ship(let id): return "ship-" + id
        case .move(let id, let machine): return "move-" + id + "-" + machine
        case .phone(let id): return "phone-" + (id ?? "")
        case .intake(let id): return "intake-" + id
        }
    }
}

/// A message the user sent that the agent's transcript doesn't show yet.
/// The chat shows it as a pending bubble until the transcript's own item
/// for it comes, which takes its place.
struct OutgoingMessage: Identifiable, Equatable {
    enum NativeQueue: Equatable {
        case queued(String)
        case cancelling(String)
        case failed(String)
        case unknown
    }

    let id = UUID()
    let text: String
    /// The daemon took it; it waits for the transcript.
    var delivered = false
    /// Why sending it failed; the bubble offers to retry.
    var error: String?
    var nativeQueue: NativeQueue?

    /// Text compared without the spacing the transcript may change.
    static func key(_ text: String) -> String {
        text.split(whereSeparator: \.isWhitespace).joined(separator: " ")
    }
}

enum NativeSendState: Equatable {
    case sending
    case sent(draft: String)
    case failed(String)
}

enum NativeDelivery: Equatable {
    case sent, command
}

/// One work's live pieces, observed on their own: a change to one work
/// redraws only the views that show that work, not every view that reads
/// the store. The store keeps them in step with its state.
@Observable
@MainActor
final class WorkSlot {
    var work: Work? {
        didSet {
            guard let old = oldValue?.nativeChatSource, old != work?.nativeChatSource else { return }
            nativeInteraction = NativeInteractionMonitor()
            // An unbound first turn can acquire its session during the send.
            if let new = work?.nativeChatSource, old.agent == new.agent, old.node == new.node, old.session == nil { return }
            outbox.removeAll()
            nativeRequest = nil
            nativeSend = nil
            nativeDelivery = nil
        }
    }
    var thread = ChatThread()
    /// Messages sent from the composer that the chat doesn't show yet.
    var outbox: [OutgoingMessage] = []
    var nativeSend: NativeSendState?
    var nativeDelivery: NativeDelivery?
    var nativeRequest: UUID?
    @ObservationIgnored private var nativeCursor: String?
    var nativeChatReady = false
    var nativeInteraction = NativeInteractionMonitor()
    var nativeReplyID: String?
    var prompt: Prompt?
    var box: BoxActivity?
    /// The work's pairing, once loaded or heard of; the right panel's tab
    /// chosen; and how far the pair's thread was seen (an item's time).
    var pair: Pairing?
    var rightTab: RightTab?
    var pairSeen: Int64?
    /// Text for the composer to take, such as "@Dana " from Reply.
    var composerFill: String?
    /// Bumped to put the cursor in the composer, as a click on the chat's
    /// empty space does.
    var composerFocus = 0
    /// The hold-to-talk key's last word to the composer.
    var holdTalk = HoldSignal()
    /// When the work last did something the app heard of.
    var lastActive: Date?
    /// Bumped when the sidebar's age label for the work would read
    /// differently: the row redraws then, not on every event ("now" stays
    /// "now"). The row still reads the exact time when it draws.
    private(set) var ageTick = 0

    init() {}

    func enqueueNative(_ message: OutgoingMessage) {
        if outbox.isEmpty { nativeCursor = thread.items.last?.id }
        outbox.append(message)
        nativeRequest = message.id
        nativeSend = .sending
        nativeDelivery = nil
    }

    func restoreNative(_ queued: ChatPage.QueuedMessage) -> UUID? {
        guard queued.session == work?.nativeChatSource?.session,
              !outbox.contains(where: { $0.nativeQueue == .queued(queued.id) || $0.nativeQueue == .cancelling(queued.id) }) else { return nil }
        if outbox.isEmpty { nativeCursor = thread.items.last?.id }
        let message = OutgoingMessage(text: queued.text, nativeQueue: .queued(queued.id))
        outbox.append(message)
        return message.id
    }

    func setThread(_ chat: ChatThread) {
        thread = chat
        // Settle only new, accepted rows, even across a reconnect. Replayed
        // events and older pages must not consume another identical send.
        if work?.nativeChatSource != nil, chat.loaded, !outbox.isEmpty, let last = chat.items.last, last.id != nativeCursor {
            let start = nativeCursor.flatMap { id in chat.items.lastIndex { $0.id == id } }.map { $0 + 1 } ?? 0
            settle(Array(chat.items[start...]))
            nativeCursor = last.id
        }
        if let reply = chat.latestNativeReplyID, chat.loaded, nativeReplyID != reply { nativeReplyID = reply }
    }

    /// lastActive, read without making the reader redraw when it changes:
    /// the sidebar row reads it along with ageTick.
    @ObservationIgnored private(set) var lastActiveUntracked: Date?

    func heard(at now: Date) {
        if let w = work, WorkRow.age(w, last: lastActiveUntracked, now: now) != WorkRow.age(w, last: now, now: now) {
            ageTick &+= 1
        }
        lastActive = now
        lastActiveUntracked = now
    }

    /// The logins whose take on this work is still running, lower-cased,
    /// worked out once per change to the chat.
    func runningTakes() -> Set<String> {
        let t = thread
        if let takes, takes.token == t.token, takes.revision == t.revision { return takes.logins }
        var logins: Set<String> = []
        for item in t.items {
            if let p = item.prereview, p.state == TakeState.running { logins.insert(p.login.lowercased()) }
        }
        takes = (t.token, t.revision, logins)
        return logins
    }

    @ObservationIgnored private var takes: (token: Int, revision: Int, logins: Set<String>)?

    /// The plan round that waits with a plan (StoreState.planRound),
    /// worked out once per change to the chat.
    func planRound() -> WorkflowRun? {
        let t = thread
        if let plan, plan.token == t.token, plan.revision == t.revision { return plan.round }
        let round = StoreState.planRound(in: t.items)
        plan = (t.token, t.revision, round)
        return round
    }

    @ObservationIgnored private var plan: (token: Int, revision: Int, round: WorkflowRun?)?

    /// Takes out the pending messages that items from the transcript now
    /// show: each user item settles the oldest pending message with the
    /// same text.
    func settle(_ items: [ChatItem]) {
        guard !outbox.isEmpty else { return }
        var left = outbox
        for item in items where item.kind == ChatKind.user {
            guard let text = item.text else { continue }
            let key = OutgoingMessage.key(text)
            if let i = left.firstIndex(where: {
                if case .failed = $0.nativeQueue { return false }
                let sent = OutgoingMessage.key($0.text)
                return sent == key || (item.truncated == true && !key.isEmpty && sent.hasPrefix(key))
            }) { left.remove(at: i) }
        }
        if left.count != outbox.count { outbox = left }
    }
}

enum MainPage: Equatable {
    case work, workflows, teammates, machines, settings, completed, board

    var title: String {
        switch self {
        case .work: "Tasks"
        case .workflows: "Workflows"
        case .teammates: "Review profiles"
        case .machines: "Machines"
        case .settings: "Settings"
        case .completed: "Completed"
        case .board: "Workshop"
        }
    }
}

@Observable
@MainActor
final class AppStore {
    let thumbnails = ChatThumbnails()
    /// What the app knows. Kept out of observation: views read it through
    /// the work slots, sidebarIDs and waitingIDs, so each redraws only for
    /// what it shows. `state` reads and writes it whole.
    @ObservationIgnored private var core = StoreState()
    @ObservationIgnored private var slots: [String: WorkSlot] = [:]
    /// The works in the sidebar's order, as last worked out.
    @ObservationIgnored private var ordered: [Work] = []
    /// Bumped on any change, for the few readers of the whole state.
    private(set) var revision = 0
    /// The sidebar's works, by id, in order.
    private(set) var sidebarIDs: [String] = []
    /// The works waiting on the user, by id, in the sidebar's order.
    private(set) var waitingIDs: [String] = []
    /// The pinned works, by id: shown above the areas.
    private(set) var pinnedIDs: [String] = []
    /// Every waiting approval of every work, oldest first (syncApprovals).
    var pendingApprovals: [PendingApproval] = []

    /// The whole state. Reading it in a view redraws the view on any change
    /// at all; the narrower readers (work, thread, prompt, box) don't.
    var state: StoreState {
        get {
            _ = revision
            return core
        }
        set {
            core = newValue
            syncAll()
        }
    }

    var selectedID: String?
    var connection: EventStream.State = .connecting
    /// Set once the event stream has been live: from then on, losing it
    /// shows the reconnecting banner rather than a blank wait.
    var everLive = false
    /// The ⌘K quick switcher is open.
    var showSwitcher = false
    /// The sidebar's and the details panel's widths, as last dragged.
    var sidebarWidth = PaneWidth.sidebar.load() {
        didSet { PaneWidth.sidebar.save(sidebarWidth) }
    }
    var artifactWidth = PaneWidth.artifacts.load() {
        didSet { PaneWidth.artifacts.save(artifactWidth) }
    }
    var detailsWidth = PaneWidth.details.load() {
        didSet { PaneWidth.details.save(detailsWidth) }
    }
    /// Each work's half-typed message.
    @ObservationIgnored var drafts = Drafts()
    /// Set while the daemon can't be reached: the app shows its offline
    /// state.
    var daemonDown = false
    var nodes: [Node] = []
    /// This machine and the joined ones, with how much room each has.
    /// Empty until loaded, or from a daemon too old to say.
    var machines: [Machine] = []
    /// Cloud providers and whether each is set up (Settings > Providers).
    var providers: [Provider] = []
    /// Cloud Lasagna machines being woken from here, by name, until they're
    /// back: their works say "waking".
    var wakingMachines: Set<String> = []
    var completedCount = 0
    var search = ""
    /// Settings > Workspace, as the daemon last said.
    var use = UseInfo.initial
    let agentSettings = AgentSettingsStatus()
    let portForwards: PortForwards
    /// The machine's speech-to-text (Settings > Voice); nil until asked.
    var voice: VoiceInfo?
    /// The first-run question was put off until the app opens again.
    var welcomeLater = false
    /// The first-run question shows: the daemon asks, nothing else is up.
    var showsWelcome: Bool { use.ask != nil && !welcomeLater && !daemonDown && sheet == nil }
    /// The main window's chat-or-terminal, summary editing and details
    /// panel. Each pop-out has a pane of its own.
    let main = WorkPane()
    var showTerminal: Bool {
        get { main.showTerminal }
        set { main.showTerminal = newValue }
    }
    var showDetails: Bool {
        get { main.showDetails }
        set { main.showDetails = newValue }
    }
    var editingSummary: Bool {
        get { main.editingSummary }
        set { main.editingSummary = newValue }
    }
    var sheet: SheetKind?

    /// Works open in windows of their own, in the order they popped out. A
    /// work is never in two places: the main window doesn't show these.
    var popouts: [String] = []
    /// Each pop-out's pane, by work.
    @ObservationIgnored var popoutPanes: [String: WorkPane] = [:]
    /// Each pop-out's window, once it is up, and the frame it opens at.
    @ObservationIgnored var popoutWindows: [String: WeakWindow] = [:]
    @ObservationIgnored var popoutFrames: [String: CGRect] = [:]
    /// Opens a work's own window; set by the main window.
    @ObservationIgnored var openWorkWindow: ((String) -> Void)?
    /// Set once the pop-outs saved last time were looked at, so they
    /// aren't written over before then.
    @ObservationIgnored var restoredWorkWindows = false
    /// Set while the app quits: its windows closing don't pop works back in.
    @ObservationIgnored var terminating = false
    @ObservationIgnored var savedWindows = SavedWorkWindows()
    /// The last action's error, shown over the chat until dismissed.
    var error: String?
    /// A line of news about the last action, such as the PR it opened.
    var notice: String?
    /// Each work's model and permission mode, as last read.
    var agentStates: [String: AgentState] = [:]
    /// Set while the mode is being changed: Shift+Tab, one press at a time.
    var changingMode = false
    /// Each work's diff, as last loaded.
    var diffs: [String: Diff] = [:]
    /// Works being completed, as last heard of. They are out of the list.
    @ObservationIgnored var completing: [String: Work] = [:]
    /// Why a work that came back wasn't completed, until its sheet shows it.
    @ObservationIgnored var notCompleted: [String: String] = [:]
    /// Works with a PR request waiting on the user's OK.
    var shipping: Set<String> = []
    var startingDaemon = false
    /// When a work last did something the app heard of.
    func lastActive(_ id: String) -> Date? { slot(id).lastActive }

    /// The workflows, how many are on, and the lists their menus offer.
    var workflows: [Workflow] = []
    var workflowsOn = 0
    var catalog = WorkflowCatalog.standard
    // A page appears at most once. Reopening it unwinds the path so Back
    // never cycles between two destinations. Selecting work clears the path.
    private var pages: [MainPage] = []
    var mainPage: MainPage { pages.last ?? .work }
    var previousPage: MainPage { pages.dropLast().last ?? .work }

    private func visit(_ page: MainPage) {
        guard mainPage != page else { return }
        if page == .work {
            pages.removeAll()
        } else if let index = pages.firstIndex(of: page) {
            pages.removeSubrange((index + 1)...)
        } else {
            pages.append(page)
        }
    }

    /// Back to the tasks, from whichever page.
    func showTasks() { visit(.work) }

    func closePage() {
        _ = pages.popLast()
    }

    var showWorkflows: Bool {
        get { mainPage == .workflows }
        set {
            if newValue { visit(.workflows) }
            else if mainPage == .workflows { visit(.work) }
        }
    }
    /// The machine, build box, or provider requested by a direct link.
    var machineDestination: String?
    /// A rule the Workflows page scrolls to and opens for editing.
    var revealRule: String?
    /// Ask-first firings being run or skipped now.
    var decidingRuns: Set<String> = []
    /// Each work's plan card action that failed, shown on the card.
    var planErrors: [String: String] = [:]
    /// Works whose plan card action is on its way.
    var planBusy: Set<String> = []

    /// The sidebar's areas and where each work is (AppStore+Areas).
    var areas = Areas()
    /// Every task's place on the workshop board (AppStore+Board).
    var stages = TaskStages()
    var setups = Setups()
    /// Every task sent to intake (AppStore+Intake).
    var intakes = Intakes()
    /// Every workshop project's plan and subtasks.
    var workshopProjects = Projects()
    /// What each work's agents have cost, from GET /costs; nil until read.
    var costs: Costs?
    /// The workshop's page: its projects, Setup, Capacity or Cost.
    var workshopTab = WorkshopTab.board
    /// The task open in the board's detail panel.
    var boardDetail: String?
    /// The verifier's screenshots of one check, over the whole window.
    var proofShow: ProofShow?
    /// Your word on checks still being saved, by TrialTick.id: what the
    /// screen shows over what the daemon last said.
    @ObservationIgnored var trialTicks: [String: TrialTick] = [:]
    /// The last save started, and the last one whose answer was taken.
    @ObservationIgnored var trialSaves = (started: 0, taken: 0)
    /// What you wrote on a check that couldn't be saved, by TrialTick.id.
    var trialDrafts: [String: String] = [:]
    /// The room you're in, by ShopRoom.id; nil sees all of them.
    var workshopRoom: String?
    var roomTab = RoomTab.plan
    /// What of the plan is open beside it.
    var planPick: PlanPick?
    /// What you picked covers the chat until you ask for the chat again.
    var planOver = false
    var planSection = PlanSection.phases
    /// You closed the phase that was open in the details.
    var planShut = false
    /// The one phase its drawing shows, by number from 0; nil for all.
    var planPhase: Int?
    /// What build boxes may cost a day, once read.
    var boxBudget: BoxBudget?
    /// The area editor open in the sidebar, if any.
    var areaEditor: AreaEditing?
    /// The work or area being dragged in the sidebar, if any, and where
    /// it would land.
    var draggingWork: String?
    var draggingArea: String?
    var dropSpot: DropSpot?
    /// Whether the drag is over the area list now: the drop targets and
    /// the dimmed tile show only then.
    var dragOverList = false
    /// The text the current drag carries, to tell it from text dragged in.
    @ObservationIgnored var dragText = ""

    /// Teammates, and the Teammates page (with a profile open, by login).
    var teammates: [Teammate] = []
    var showTeammates: Bool {
        get { mainPage == .teammates }
        set {
            if newValue { visit(.teammates) }
            else if mainPage == .teammates { visit(.work) }
        }
    }
    var openTeammate: String?
    /// Avatars as loaded, by login.
    var avatars: [String: NSImage] = [:]
    @ObservationIgnored var avatarLoads: Set<String> = []
    /// Each work's likely reviewers, as last loaded.
    var reviewers: [String: WorkReviewers] = [:]
    /// Takes whose card buttons are busy.
    var busyTakes: Set<String> = []
    /// Cards (or deliveries) whose Send again is on its way.
    var resending: Set<String> = []
    /// The sidebar is folded away; its width is kept for when it opens.
    var sidebarCollapsed = UserDefaults.standard.bool(forKey: AppStore.sidebarKey) {
        didSet { if remembersSidebar { UserDefaults.standard.set(sidebarCollapsed, forKey: AppStore.sidebarKey) } }
    }
    static let sidebarKey = "sidebarCollapsed"
    /// Off for previews, which don't keep what they change.
    @ObservationIgnored var remembersSidebar = true

    func toggleSidebar() { sidebarCollapsed.toggle() }

    /// Updates: what the daemon says, and the update window.
    let updates: UpdateController

    let settings = AppSettings()
    @ObservationIgnored private(set) var client: DaemonClient

    init(client: DaemonClient = DaemonClient()) {
        self.client = client
        self.portForwards = PortForwards(client: client)
        self.updates = UpdateController(client: client)
    }
    @ObservationIgnored private var events: EventStream?
    @ObservationIgnored private var reconcileTask: Task<Void, Never>?
    @ObservationIgnored private var notifier: Notifier?
    @ObservationIgnored private var hotKey: HotKey?
    @ObservationIgnored private var holdToTalk: HoldToTalkMonitor?
    @ObservationIgnored private var newWorkHotKey: HotKey?
    @ObservationIgnored private var quickPanel: QuickPanelController?
    @ObservationIgnored private var launched = false
    /// Opens the main window again after it was closed; set by the window.
    @ObservationIgnored var openMainWindow: (() -> Void)?
    /// Opens the workshop board.
    func openBoard() {
        visit(.board)
        bringForward()
    }

    func openSettings() {
        visit(.settings)
        bringForward()
    }

    func closeSettings() {
        if mainPage == .settings { closePage() }
    }

    func openCompleted() {
        visit(.completed)
        bringForward()
    }

    /// Opens Machines in the main window, optionally at a specific row.
    func showMachines(selection: String? = nil) {
        if mainPage != .machines || selection != nil { machineDestination = selection }
        visit(.machines)
        bringForward()
    }

    func closeMachines() {
        if mainPage == .machines { closePage() }
    }

    /// Works waiting on the user, for the menu bar and the dock.
    var waiting: [Work] { waitingIDs.compactMap { slot($0).work } }

    var works: [Work] {
        _ = revision
        return ordered
    }
    var shownWorks: [Work] { StoreState.filter(works, search) }
    /// The ids the sidebar lists: all works, or those matching the search.
    /// Without a search this changes only when works come, go or move.
    var shownIDs: [String] { search.isEmpty ? sidebarIDs : shownWorks.map(\.id) }
    var selected: Work? { selectedID.flatMap { slot($0).work } }

    func work(_ id: String) -> Work? { slot(id).work }
    func thread(_ id: String) -> ChatThread { slot(id).thread }
    func prompt(_ id: String) -> Prompt? { slot(id).prompt }
    func box(_ id: String) -> BoxActivity? { slot(id).box }

    /// A work's slot, made on first use from the state.
    func slot(_ id: String) -> WorkSlot {
        if let s = slots[id] { return s }
        let s = WorkSlot()
        s.work = core.works.first { $0.id == id }
        s.setThread(core.chats[id] ?? ChatThread())
        s.nativeChatReady = s.work?.nativeChatSource != nil && s.thread.loaded
        s.prompt = core.prompts[id]
        s.box = core.boxes[id]
        slots[id] = s
        return s
    }

    /// Changes the state in one go.
    func mutate(_ change: (inout StoreState) -> Void) {
        change(&core)
        syncAll()
    }

    /// Brings every slot and list in step with the state.
    private func syncAll() {
        revision &+= 1
        if connection == .live { portForwards.reconcile(core.works) }
        syncOrder()
        let byID = Dictionary(core.works.map { ($0.id, $0) }) { a, _ in a }
        for (id, s) in slots {
            let w = byID[id]
            if s.work != w { s.work = w }
            syncThread(id, slot: s)
            let p = core.prompts[id]
            if s.prompt != p { s.prompt = p }
            let b = core.boxes[id]
            if s.box != b { s.box = b }
        }
    }

    private func syncThread(_ id: String, slot: WorkSlot) {
        if let t = core.chats[id] {
            if !slot.thread.isSame(as: t) { slot.setThread(t) }
        } else if slot.thread.loaded || slot.thread.loading || !slot.thread.items.isEmpty || slot.thread.error != nil {
            slot.thread = ChatThread()
        }
        let ready = slot.work?.nativeChatSource != nil && slot.thread.loaded
        if slot.nativeChatReady != ready { slot.nativeChatReady = ready }
    }

    /// The sidebar's order and the waiting list, after works changed.
    private func syncOrder() {
        ordered = StoreState.sidebarOrder(core.works)
        let ids = ordered.map(\.id)
        if ids != sidebarIDs { sidebarIDs = ids }
        let pins = ordered.filter(\.isPinned).map(\.id)
        if pins != pinnedIDs { pinnedIDs = pins }
        let wait = ordered.filter { $0.waitsOnUser && !$0.isOffline }.map(\.id)
        if wait != waitingIDs { waitingIDs = wait }
        syncApprovals()
    }

    /// The approval bar's list, set only when an approval came, went or
    /// changed: the windows that show the bar redraw for that alone.
    private func syncApprovals() {
        let list = Self.approvals(of: core.works)
        if list != pendingApprovals { pendingApprovals = list }
    }

    /// Brings what an event changed into step: one work's slot for most
    /// events, everything for the rest.
    private func sync(after ev: Event) {
        revision &+= 1
        syncApprovals()
        let id = ev.id ?? ev.work?.id
        guard let id else { return syncAll() }
        switch ev.type {
        case .status:
            if connection == .live { portForwards.reconcile(core.works) }
            // A status doesn't move a work in the sidebar: only its entry
            // and the waiting list can change.
            guard let w = core.works.first(where: { $0.id == id }),
                  let j = ordered.firstIndex(where: { $0.id == id }) else { return syncAll() }
            ordered[j] = w
            if (w.waitsOnUser && !w.isOffline) != waitingIDs.contains(id) {
                waitingIDs = ordered.filter { $0.waitsOnUser && !$0.isOffline }.map(\.id)
            }
            if let s = slots[id], s.work != w {
                s.work = w
                syncThread(id, slot: s)
            }
        case .created, .updated:
            if connection == .live { portForwards.reconcile(core.works) }
            syncOrder()
            if let s = slots[id] {
                let w = core.works.first { $0.id == id }
                if s.work != w { s.work = w }
                syncThread(id, slot: s)
            }
        case .chat:
            // apply said it changed: no need to compare the chats.
            if let s = slots[id], let t = core.chats[id] { s.setThread(t) }
        case .box:
            if let s = slots[id], s.box != core.boxes[id] { s.box = core.boxes[id] }
        case .prompt:
            if let s = slots[id], s.prompt != core.prompts[id] { s.prompt = core.prompts[id] }
        default:
            syncAll()
        }
    }

    // MARK: connection

    /// Starts the app's side of things once: notifications, the hotkey, the
    /// update check, and the daemon itself when it isn't running and
    /// Settings says to start it. Then connects.
    func launch() {
        guard !launched else { return }
        launched = true
        // The look cached from last time, until the daemon says.
        ThemeStore.applyMode(ThemeStore.shared.mode)
        notifier = Notifier(isFront: { [weak self] id in self?.front == id },
                            onAction: { [weak self] action in self?.perform(action) })
        notifier?.requestPermission()
        hotKey = HotKey { [weak self] in self?.bringForward() }
        newWorkHotKey = HotKey { [weak self] in self?.newWorkFromAnywhere() }
        registerHotKey()
        registerNewWorkHotKey()
        holdToTalk = HoldToTalkMonitor(store: self)
        Task {
            if settings.startDaemon, (try? await client.health()) == nil {
                try? await DaemonLauncher.start(home: client.config.home)
                await DaemonLauncher.waitForDaemon(tries: 25)
            }
            connect()
            await Updater.finishStagedUpdate()
        }
    }

    @discardableResult
    func registerHotKey() -> Bool {
        let ok = hotKey?.register(settings.hotKey) ?? false
        Self.log.notice("hotkey \(self.settings.hotKey.display, privacy: .public) (bring forward) registered: \(ok)")
        return ok
    }

    @discardableResult
    func registerNewWorkHotKey() -> Bool {
        let ok = newWorkHotKey?.register(settings.newWorkHotKey) ?? false
        Self.log.notice("hotkey \(self.settings.newWorkHotKey.display, privacy: .public) (new work) registered: \(ok)")
        return ok
    }

    /// The New work shortcut, from any app: the Quick new work panel over
    /// whatever is in front, without bringing Lasagna's window forward.
    /// Pressed again, it closes the panel (the draft stays).
    func newWorkFromAnywhere() {
        Self.log.notice("hotkey: quick new work")
        quickNewWork()
    }

    /// Opens or closes the Quick new work panel.
    func quickNewWork() {
        if quickPanel == nil { quickPanel = QuickPanelController(store: self) }
        quickPanel?.toggle()
    }

    static let log = Logger(subsystem: "dev.lasagna.app", category: "app")

    /// Brings the main window to the front, opening it again if it was
    /// closed.
    func bringForward() {
        NSApp?.activate(ignoringOtherApps: true)
        if let w = NSApp?.windows.first(where: { $0.identifier?.rawValue.hasPrefix("main") == true && $0.isVisible }) {
            w.makeKeyAndOrderFront(nil)
        } else {
            openMainWindow?()
        }
    }

    /// Shows a work wherever it is: its own window when it has one, else
    /// the main window with it selected (notifications, the menu bar).
    func reveal(_ id: String) {
        if popouts.contains(id) {
            focusWorkWindow(id)
        } else {
            bringForward()
            if !id.isEmpty { select(id) }
        }
    }

    func connect() {
        events?.stop()
        let stream = EventStream(
            client: { [weak self] in
                let c = DaemonClient()
                Task { @MainActor in
                    self?.client = c
                    self?.updates.client = c
                    self?.portForwards.replaceClient(c)
                    if let self, self.connection == .live { self.portForwards.reconcile(self.core.works) }
                }
                return c
            },
            onEvent: { [weak self] ev in self?.enqueue(ev) },
            onState: { [weak self] st in self?.connectionChanged(st) })
        events = stream
        stream.start()
    }

    func retry() { events?.retryNow() }

    /// The daemon was reached before and the live stream is down now: the
    /// window says so and keeps trying, instead of looking stuck.
    var reconnecting: Bool {
        everLive && !daemonDown && connection != .live
    }

    /// Reads the machine's look from the daemon. A daemon from before
    /// themes has none, and the app keeps what it had (Lasagna at first).
    func loadAppearance() async {
        if let a = try? await client.appearance() { ThemeStore.shared.apply(a) }
    }

    /// Reads Workspace settings from the daemon. One from before the setting has
    /// none, and the app stays as it was.
    func loadUse() async {
        if let u = try? await client.use() { use = u }
    }

    /// Changes Workspace settings; every UI on the machine follows.
    func setUse(mode: String? = nil, show: UseShow? = nil, folder: String? = nil, codeFolder: String? = nil) async throws {
        use = try await client.setUse(mode: mode, show: show, folder: folder, codeFolder: codeFolder)
    }

    /// Changes the machine's look; every UI on it follows.
    func setAppearance(mode: String? = nil, theme: String? = nil) async throws {
        ThemeStore.shared.apply(try await client.setAppearance(mode: mode, theme: theme))
    }

    private func connectionChanged(_ st: EventStream.State) {
        connection = st
        switch st {
        case .live:
            daemonDown = false
            everLive = true
            startReconciling()
            Task { await refreshSide() }
            Task { await loadWorkflows() }
            // Chats missed events while away: each loads again when opened.
            mutate { s in
                let native = Set(s.works.filter { $0.nativeChatSource != nil }.map(\.id))
                for id in Array(s.chats.keys) {
                    if native.contains(id) { s.chats[id] = nil }
                    else { s.chats[id]?.loaded = false }
                }
            }
            Task { await loadAppearance() }
            // For the composer's mic, which shows once voice is set up.
            Task { if let v = try? await client.voice() { voice = v } }
            Task { await loadUse() }
            for id in [selectedID].compactMap({ $0 }) + popouts {
                // Missed while away: load the chat again.
                Task { await loadChat(id); await loadPrompt(id) }
            }
        case .down:
            reconcileTask?.cancel()
            portForwards.stopAll()
            Task {
                do {
                    try await client.health()
                } catch {
                    daemonDown = true
                }
            }
        case .connecting:
            reconcileTask?.cancel()
            portForwards.stopAll()
        }
    }

    /// How often the works are checked against the daemon's list while
    /// connected.
    static let reconcileEvery: TimeInterval = 60

    /// Checks the works against the daemon's list now and every
    /// reconcileEvery while the stream stays live.
    private func startReconciling() {
        reconcileTask?.cancel()
        reconcileTask = Task { [weak self] in
            await self?.reconcile()
            while !Task.isCancelled {
                try? await Task.sleep(nanoseconds: UInt64(Self.reconcileEvery * 1_000_000_000))
                guard !Task.isCancelled, let self, self.connection == .live else { return }
                await self.reconcile()
            }
        }
    }

    /// Drops the works the daemon no longer lists: a "removed" the app
    /// missed (the daemon drops events for a client that falls behind)
    /// can't leave a gone work in the sidebar for good. Works heard of
    /// while asking are kept.
    func reconcile() async {
        let since = core.book.seq
        guard let listed = try? await client.works(), connection == .live else { return }
        for id in core.stale(listed: listed, since: since) {
            receive(Event(type: .removed, id: id))
        }
    }

    /// Events from the live stream not taken in yet.
    @ObservationIgnored private var pending: [Event] = []
    @ObservationIgnored private var flushing = false
    /// How long events gather before they are taken in together, so a
    /// burst redraws the window a few times rather than once per event.
    static let gather: TimeInterval = 0.004
    /// The most main-thread time one pass over gathered events takes; the
    /// rest wait for the next pass, after the window has drawn.
    static let passBudget: TimeInterval = 0.008

    /// Takes an event from the live stream. Events are taken in a few
    /// milliseconds later, in order, with any that came meanwhile.
    func enqueue(_ ev: Event) {
        pending.append(ev)
        scheduleFlush(after: Self.gather)
    }

    private func scheduleFlush(after delay: TimeInterval) {
        guard !flushing else { return }
        flushing = true
        DispatchQueue.main.asyncAfter(deadline: .now() + delay) { [weak self] in
            MainActor.assumeIsolated { self?.flushEvents() }
        }
    }

    /// Takes in the gathered events, for up to passBudget.
    func flushEvents() {
        flushing = false
        let start = CFAbsoluteTimeGetCurrent()
        var n = 0
        while n < pending.count {
            receive(pending[n])
            n += 1
            if CFAbsoluteTimeGetCurrent() - start > Self.passBudget { break }
        }
        pending.removeFirst(n)
        if !pending.isEmpty { scheduleFlush(after: 0) }
    }

    func receive(_ event: Event) {
        guard let ev = holdingCompleted(event) else { return }
        let before = core
        if ev.type == .created, let w = ev.work, !before.works.contains(where: { $0.id == w.id }) {
            WorkDisplayModes.shared.begin(w.id)
        }
        let changed = core.apply(ev)
        if changed { sync(after: ev) }
        if ev.type == .nodes {
            Task { await refreshSide() }
        }
        if ev.type == .update || ev.type == .snapshot { Task { await updates.refresh() } }
        if ev.type == .workflows, let l = ev.workflows { applyWorkflows(l) }
        if ev.type == .teammates, let l = ev.teammates { applyTeammates(l) }
        if let a = ev.areas, ev.type == .areas || ev.type == .snapshot { applyAreas(a) }
        if let t = ev.stages, ev.type == .stages || ev.type == .snapshot { applyStages(t) }
        if let s = ev.setups, ev.type == .setups || ev.type == .snapshot { setups = s }
        if let i = ev.intakes, ev.type == .intakes || ev.type == .snapshot, i != intakes { intakes = i }
        if let p = ev.projects, ev.type == .projects || ev.type == .snapshot { takeProjects(p) }
        if ev.type == .pair, let id = ev.id, let p = ev.pair { applyPair(id, p) }
        if ev.type == .snapshot { Task { await loadTeammates() } }
        if ev.type == .notify, let n = ev.notice {
            notifier?.post(n, workTitle: n.work.flatMap { work($0)?.titleLine }, front: front, settings: settings)
        }
        if ev.type == .use, let u = ev.use { use = u }
        if ev.type == .voice, let v = ev.voice { voice = v }
        if ev.type == .appearance, let a = ev.appearance {
            ThemeStore.shared.apply(a)
            if ThemeStore.shared.current == nil { Task { await loadAppearance() } }
        }
        // Chats and build boxes don't post notifications or change the
        // dock's count.
        if changed, ev.type != .chat, ev.type != .box {
            notifier?.apply(NoteDiff.between(before, core, oldNodes: nodes, newNodes: nodes, front: front),
                            settings: settings)
            updateDock()
        }
        if let id = ev.id ?? ev.work?.id, [.status, .chat, .prompt, .updated].contains(ev.type) {
            slot(id).heard(at: Date())
        }
        if ev.type == .chat, let id = ev.id, let items = ev.items, slots[id]?.work?.hasClaudeControls == true {
            slots[id]?.settle(items)
        }
        if ev.type == .snapshot || ev.type == .removed { closeGoneWorkWindows(before: before) }
        if ev.type == .snapshot, !restoredWorkWindows { restoreWorkWindows() }
        if ev.type == .snapshot, selectedID == nil || !core.works.contains(where: { $0.id == selectedID }) {
            selectedID = firstInMain
            if let id = selectedID { Task { await opened(id) } }
        }
        if ev.type == .removed, ev.id == selectedID {
            selectedID = firstInMain
        }
        if ev.type == .removed, let id = ev.id {
            drafts.clear(id)
            WorkDisplayModes.shared.remove(id)
        }
        if ev.type == .snapshot {
            let ids = Set(core.works.map(\.id))
            drafts.keep(only: ids)
            forget { !ids.contains($0) }
        } else if let id = ev.id ?? ev.work?.id, ev.type == .removed || ev.work?.status == Status.completed {
            forget { $0 == id }
        }
        if ev.type == .status, let id = ev.id, ev.status == Status.needsInput ? isShowing(id) && core.prompts[id] == nil : core.prompts[id] != nil {
            Task { await loadPrompt(id) }
        }
        if ev.type == .status, let id = ev.id, isShowing(id), !changingMode {
            // A turn's start or end can change the model or the mode.
            Task { await loadAgentState(id) }
        }
    }

    /// Drops what the app keeps per work for works that are gone: their
    /// slots and the lists loaded for them.
    private func forget(where gone: (String) -> Bool) {
        for id in slots.keys where gone(id) { slots[id] = nil }
        if agentStates.keys.contains(where: gone) { agentStates = agentStates.filter { !gone($0.key) } }
        if diffs.keys.contains(where: gone) { diffs = diffs.filter { !gone($0.key) } }
        if commands.keys.contains(where: gone) { commands = commands.filter { !gone($0.key) } }
        if commandScopes.keys.contains(where: gone) { commandScopes = commandScopes.filter { !gone($0.key) } }
        if reviewers.keys.contains(where: gone) { reviewers = reviewers.filter { !gone($0.key) } }
        if planErrors.keys.contains(where: gone) { planErrors = planErrors.filter { !gone($0.key) } }
    }

    /// The work in front of the user: shown in Lasagna's frontmost window
    /// while the app is active. It gets no notification; every other work
    /// does.
    var front: String? {
        guard let app = NSApp else { return nil }
        let key = app.keyWindow ?? app.mainWindow
        return Self.frontWork(active: app.isActive,
                              keyPopout: key.flatMap { k in popoutWindows.first(where: { $0.value.window === k })?.key },
                              keyIsMain: key?.identifier?.rawValue.hasPrefix("main") == true,
                              mainShowsWork: mainPage == .work, selected: selectedID)
    }

    /// The work Lasagna's frontmost window shows: a pop-out's, or the main
    /// window's when it is in front showing a work (not a page). None while
    /// another app, or another of Lasagna's windows (Settings), is in front.
    nonisolated static func frontWork(active: Bool, keyPopout: String?, keyIsMain: Bool,
                                      mainShowsWork: Bool, selected: String?) -> String? {
        guard active else { return nil }
        if let keyPopout { return keyPopout }
        return keyIsMain && mainShowsWork ? selected : nil
    }

    /// The work is on screen somewhere: selected in the main window or in
    /// a window of its own.
    func isShowing(_ id: String) -> Bool { id == selectedID || popouts.contains(id) }

    /// The first work the main window can show.
    private var firstInMain: String? { works.first { !popouts.contains($0.id) }?.id }

    func updateDock() {
        let n = callingYou.count
        let label = n > 0 ? String(n) : nil
        if NSApp.dockTile.badgeLabel != label { NSApp.dockTile.badgeLabel = label }
    }

    /// Completes a work: it leaves the list at once, and comes back with why
    /// (the sheet open again) when the daemon refuses, as it does for work
    /// saved nowhere else.
    func complete(_ id: String, discard: Bool = false, trash: [String] = []) async {
        guard let w = work(id), completing[id] == nil else { return }
        let draft = drafts.text(id)
        receive(Event(type: .removed, id: id))
        completing[id] = w
        do {
            _ = try await client.complete(id, discard: discard, trash: trash)
            completing[id] = nil
            await refreshSide()
        } catch {
            let back = completing.removeValue(forKey: id) ?? w
            receive(Event(type: .updated, work: back))
            drafts.set(id, draft)
            let unsaved = (error as? DaemonError)?.status == 409
            if !unsaved { notCompleted[id] = error.localizedDescription }
            if sheet == nil {
                sheet = .complete(id)
            } else {
                self.error = "“\(back.titleLine)” wasn't completed: " + (unsaved ? "it holds work saved nowhere else." : error.localizedDescription)
            }
        }
    }

    /// The daemon still tells of a work while it completes it: that is kept
    /// for if it comes back, and stays out of the list.
    private func holdingCompleted(_ ev: Event) -> Event? {
        guard !completing.isEmpty else { return ev }
        if let w = ev.work, completing[w.id] != nil {
            if w.status != Status.completed { completing[w.id] = w }
            return nil
        }
        guard ev.type == .snapshot, let works = ev.works else { return ev }
        for w in works where completing[w.id] != nil && w.status != Status.completed { completing[w.id] = w }
        var ev = ev
        ev.works = works.filter { completing[$0.id] == nil }
        return ev
    }

    /// Reloads the joined machines and the completed works' count.
    func refreshSide() async {
        await refreshNodes()
        completedCount = (try? await client.completed().count) ?? completedCount
    }

    /// Reloads the joined machines, telling of any that came or went.
    func refreshNodes() async {
        let before = nodes
        nodes = (try? await client.nodes()) ?? []
        updates.offerMachines(nodes)
        if before != nodes {
            notifier?.apply(NoteDiff.between(state, state, oldNodes: before, newNodes: nodes, front: front),
                            settings: settings)
        }
    }

    /// Reloads the cloud providers. An older daemon has none.
    func refreshProviders() async {
        if let p = try? await client.providers() { providers = p }
    }

    /// Reloads the machines and their room. An older daemon has no
    /// /machines; the list then stays empty.
    func refreshMachines() async {
        if let m = try? await client.machines() {
            machines = m
            wakingMachines = wakingMachines.filter { name in m.contains { $0.name == name && !$0.online } }
        }
        await loadBoxBudget()
    }

    /// The room hint for running on a machine: by name, or this Mac for "".
    func roomHint(node: String) -> RoomHint {
        let m = node.isEmpty ? machines.first(where: \.isThis) : machines.first { $0.name == node }
        return RoomHint(m?.stats)
    }

    /// Starts the daemon as `lasagna` does, detached, and tries to connect.
    func startDaemon() {
        startingDaemon = true
        Task {
            do {
                try await DaemonLauncher.start(home: client.config.home)
            } catch {
                self.error = error.localizedDescription
            }
            await DaemonLauncher.waitForDaemon(tries: 30)
            startingDaemon = false
            retry()
        }
    }

    // MARK: notifications and updates

    private func perform(_ action: Notifier.Action) {
        switch action {
        case .open(let work):
            reveal(work)
        case .answer(let work, let seen, let key):
            guard !key.isEmpty else {
                reveal(work)
                return
            }
            Task {
                do {
                    try await client.answer(work, Answer(seen: seen, choose: key))
                } catch {
                    // Changed or gone since: show it.
                    reveal(work)
                    await loadPrompt(work)
                }
            }
        case .decide(let approval, let approve):
            run { try await self.client.decide(approval, approve: approve) }
        }
    }

    // MARK: selection and chat

    /// Shows a work in the main window. One in a window of its own has
    /// that window brought forward instead.
    func select(_ id: String?) {
        if let id, popouts.contains(id) {
            focusWorkWindow(id)
            return
        }
        if id != nil { visit(.work) }
        guard id != selectedID else { return }
        selectedID = id
        editingSummary = false
        if let id {
            // Opening a work on a sleeping machine wakes it at the daemon.
            noteWaking(for: id)
            Task { await opened(id) }
        }
    }

    /// ⌘1 to ⌘9: the nth work in the sidebar, as it shows now.
    func selectIndex(_ n: Int) {
        if let id = WorkNav.numbered(n + 1, in: shownWorks) { select(id) }
    }

    func selectNext(_ step: Int) {
        let inMain = shownWorks.filter { !popouts.contains($0.id) }
        if let id = WorkNav.neighbour(of: selectedID, step: step, in: inMain) { select(id) }
    }

    func opened(_ id: String) async {
        guard let w = work(id), w.supportsChat else { return }
        await loadChat(id)
        guard w.hasClaudeControls else { return }
        await loadPrompt(id)
        await loadAgentState(id)
    }

    func loadChat(_ id: String) async {
        if let work = work(id), let source = work.nativeChatSource {
            if work.canQueueOfflineNativeMessage, asleepMachine(for: work) == nil {
                guard let page = try? await client.nativeOutbox(id), self.work(id)?.nativeChatSource == source else { return }
                restoreNativeOutbox(page.outbox, workID: id)
                return
            }
            await loadNativeChat(id, source: source)
            return
        }
        if work(id)?.hasClaudeControls == false || core.chats[id]?.loaded == true { return }
        // What the chat held before this load: older pages scrolled to, and
        // items from before a reconnect. Only items heard while it loads go
        // back in; the rest would land after the newest ones.
        let held = Set((state.chats[id]?.items ?? []).map(\.id))
        do {
            let page = try await client.chat(id)
            var t = ChatThread()
            t.items = page.items
            t.cursor = page.cursor.isEmpty ? nil : page.cursor
            t.loaded = true
            if let live = state.chats[id] { t.merge(ChatThread.heardDuringLoad(live.items, held: held, page: page.items)) }
            state.chats[id] = t
        } catch {
            var t = state.chats[id] ?? ChatThread()
            t.error = error.localizedDescription
            state.chats[id] = t
        }
    }

    private func loadNativeChat(_ id: String, source: Work.NativeChatSource) async {
        guard core.chats[id]?.loaded != true, core.chats[id]?.loading != true else { return }
        let request = ChatThread(loading: true, nativeSource: source)
        updateThread(id, request)
        do {
            let page = try await client.chat(id)
            guard let live = core.chats[id] else { return }
            if live.token == request.token {
                var thread = ChatThread(loaded: true, nativeSource: source)
                if !page.cursor.isEmpty && thread.accepts(page.cursor) { thread.cursor = page.cursor }
                thread.merge(page.items, turn: page.nativeTurn)
                thread.merge(live.items, turn: live.nativeTurn)
                updateThread(id, thread)
            } else if !live.loaded || slot(id).work?.nativeChatSource != source {
                return
            }
            // A replacement log supersedes the page, but the queue belongs
            // to the conversation and survives log rotation.
            restoreNativeOutbox(page.outbox, workID: id)
        } catch {
            guard var thread = core.chats[id], thread.token == request.token else { return }
            thread.loading = false
            thread.error = error.localizedDescription
            updateThread(id, thread)
        }
    }

    private func restoreNativeOutbox(_ queued: [ChatPage.QueuedMessage]?, workID: String) {
        guard let queued, !queued.isEmpty else { return }
        let s = slot(workID)
        for entry in queued {
            if let message = s.restoreNative(entry) { watchNativeQueue(message, workID: workID, slot: s) }
        }
    }

    private func updateThread(_ id: String, _ thread: ChatThread) {
        core.chats[id] = thread
        if let s = slots[id] { syncThread(id, slot: s) }
    }

    func loadOlder(_ id: String) async {
        guard let t = state.chats[id], let cursor = t.cursor else { return }
        do {
            let page = try await client.chat(id, after: cursor)
            guard let current = core.chats[id], current.token == t.token, current.cursor == cursor else { return }
            state.chats[id]?.prepend(page)
        } catch {
            self.error = error.localizedDescription
        }
    }

    /// Keeps the draft until the guarded send is acknowledged.
    func sendNative(_ draft: String, to work: Work) {
        sendNative(draft, to: work, retrying: nil)
    }

    private func sendNative(_ draft: String, to work: Work, retrying: UUID?) {
        let text = draft.trimmingCharacters(in: .whitespacesAndNewlines)
        guard let source = work.nativeChatSource, !text.isEmpty else { return }
        let id = work.id
        let s = slot(id)
        guard let current = s.work, current.nativeChatSource == source, s.nativeSend != .sending else { return }
        let ready = current.isOffline && asleepMachine(for: current) == nil
            ? current.canQueueOffline(text) : s.nativeChatReady
        guard ready else { return }
        if let retrying { s.outbox.removeAll { $0.id == retrying } }
        let message = OutgoingMessage(text: text)
        s.enqueueNative(message)
        if retrying == nil { drafts.set(id, draft) }
        noteWaking(for: id)
        let ownsDraft = retrying == nil
        let sent = NativeSendState.sent(draft: ownsDraft ? draft : "")
        Task {
            do {
                let receipt = try await client.sendText(id, text, agentSessionId: work.agentSessionId.nonEmpty ?? "")
                guard slots[id] === s, s.nativeRequest == message.id else { return }
                s.nativeRequest = nil
                if ownsDraft, drafts.text(id) == draft { drafts.clear(id) }
                s.nativeSend = sent
                switch receipt {
                case .sent:
                    s.nativeDelivery = .sent
                    await markDelivered(message.id, in: s)
                case .terminal:
                    s.nativeDelivery = .command
                    s.outbox.removeAll { $0.id == message.id }
                    s.nativeInteraction.commandSent()
                case .queued(let queueID):
                    guard let i = s.outbox.firstIndex(where: { $0.id == message.id }) else { return }
                    if s.outbox.contains(where: { $0.nativeQueue == .queued(queueID) || $0.nativeQueue == .cancelling(queueID) }) {
                        s.outbox.remove(at: i)
                        return
                    }
                    s.outbox[i].nativeQueue = .queued(queueID)
                    watchNativeQueue(message.id, workID: id, slot: s)
                }
            } catch {
                guard slots[id] === s, s.nativeRequest == message.id else { return }
                s.nativeRequest = nil
                guard let i = s.outbox.firstIndex(where: { $0.id == message.id }) else {
                    // The transcript confirmed the send before the request failed.
                    if ownsDraft, drafts.text(id) == draft { drafts.clear(id) }
                    s.nativeSend = sent
                    s.nativeDelivery = .sent
                    return
                }
                let status = (error as? DaemonError)?.status
                if let status, (400..<500).contains(status), status != 408,
                   !error.localizedDescription.hasPrefix("Could not confirm submission.") {
                    if ownsDraft {
                        s.outbox.remove(at: i)
                        s.nativeSend = .failed(error.localizedDescription)
                    } else {
                        s.outbox[i].nativeQueue = .failed(error.localizedDescription)
                        s.nativeSend = nil
                    }
                } else {
                    s.outbox[i].nativeQueue = .unknown
                    if ownsDraft, drafts.text(id) == draft { drafts.clear(id) }
                    s.nativeSend = sent
                }
            }
        }
    }

    private func watchNativeQueue(_ message: UUID, workID: String, slot: WorkSlot) {
        Task { [weak self] in
            while !Task.isCancelled {
                try? await Task.sleep(for: .seconds(2))
                guard !Task.isCancelled, let self, slots[workID] === slot,
                      let pending = slot.outbox.first(where: { $0.id == message }) else { return }
                switch pending.nativeQueue {
                case .cancelling: continue
                case .queued(let queueID):
                    await refreshNativeQueue(message, queueID: queueID, workID: workID, slot: slot, cancel: false)
                default: return
                }
            }
        }
    }

    func cancelNativeSend(_ message: UUID, to workID: String) {
        let s = slot(workID)
        guard let i = s.outbox.firstIndex(where: { $0.id == message }),
              case .queued(let queueID) = s.outbox[i].nativeQueue else { return }
        s.outbox[i].nativeQueue = .cancelling(queueID)
        Task { await refreshNativeQueue(message, queueID: queueID, workID: workID, slot: s, cancel: true) }
    }

    func canRetryNativeSend(_ message: OutgoingMessage, to workID: String) -> Bool {
        let s = slot(workID)
        guard case .failed = message.nativeQueue, s.nativeSend != .sending, let work = s.work else { return false }
        return work.isOffline && asleepMachine(for: work) == nil ? work.canQueueOffline(message.text) : s.nativeChatReady
    }

    func retryNativeSend(_ id: UUID, to workID: String) {
        guard let work = work(workID), let message = slot(workID).outbox.first(where: { $0.id == id }),
              canRetryNativeSend(message, to: workID) else { return }
        sendNative(message.text, to: work, retrying: id)
    }

    private func refreshNativeQueue(_ message: UUID, queueID: String, workID: String, slot: WorkSlot, cancel: Bool) async {
        let expected: OutgoingMessage.NativeQueue = cancel ? .cancelling(queueID) : .queued(queueID)
        do {
            let result = try await client.nativeOutbox(workID, message: queueID, cancel: cancel)
            guard slots[workID] === slot,
                  let i = slot.outbox.firstIndex(where: { $0.id == message && $0.nativeQueue == expected }) else { return }
            switch result.state {
            case .queued:
                slot.outbox[i].nativeQueue = .queued(queueID)
            case .sent:
                slot.outbox[i].nativeQueue = nil
                await markDelivered(message, in: slot)
            case .failed:
                if result.failureAllowsRetry {
                    slot.outbox[i].nativeQueue = .failed(result.error ?? "The queued message failed.")
                } else {
                    slot.outbox[i].nativeQueue = .unknown
                }
            case .cancelled:
                slot.outbox.remove(at: i)
            }
        } catch {
            guard slots[workID] === slot,
                  let i = slot.outbox.firstIndex(where: { $0.id == message && $0.nativeQueue == expected }) else { return }
            if (error as? DaemonError)?.status == 404 {
                slot.outbox[i].nativeQueue = .unknown
            } else if cancel {
                slot.outbox[i].nativeQueue = .queued(queueID)
                notice = "Couldn't confirm cancellation. Lasagna is still checking this message."
            }
        }
    }

    func loadPrompt(_ id: String) async {
        guard work(id)?.hasClaudeControls != false else { return }
        guard let p = try? await client.prompt(id) else { return }
        state.prompts[id] = p.isEmpty ? nil : p
    }

    // MARK: actions

    func run(_ what: @escaping () async throws -> Void) {
        Task {
            do { try await what() } catch { self.error = error.localizedDescription }
        }
    }

    /// Sends a message to a work. A command that opens its own screen
    /// (/model, /mcp, ...) shows up in the terminal, so the window showing
    /// the work goes there.
    ///
    /// The chat shows the message at once as pending, until the agent's
    /// transcript shows it; a command that opens its own screen doesn't
    /// wait there, as the terminal shows it.
    func send(_ text: String, to id: String) {
        noteWaking(for: id)
        let opens = SlashMenu.opensTerminal(text, commands: commands[id] ?? [])
        guard !opens else {
            run {
                try await self.client.sendText(id, text)
                if let work = self.work(id) { self.pane(for: id).setTerminal(true, for: work) }
            }
            return
        }
        let m = OutgoingMessage(text: text)
        slot(id).outbox.append(m)
        deliver(m.id, to: id)
    }

    /// Sends a pending message that failed again.
    func retrySend(_ message: UUID, to id: String) {
        let s = slot(id)
        guard s.work?.hasClaudeControls != false,
              let i = s.outbox.firstIndex(where: { $0.id == message && $0.error != nil }) else { return }
        s.outbox[i].error = nil
        deliver(message, to: id)
    }

    /// Drops a pending message that failed, without sending it.
    func discardSend(_ message: UUID, to id: String) {
        slot(id).outbox.removeAll { $0.id == message }
    }

    /// How long a delivered message stays pending without the transcript
    /// showing it, such as one Claude Code queued behind a long turn.
    static let pendingFor: Duration = .seconds(120)

    private func markDelivered(_ message: UUID, in s: WorkSlot) async {
        guard let i = s.outbox.firstIndex(where: { $0.id == message }) else { return }
        s.outbox[i].delivered = true
        try? await Task.sleep(for: Self.pendingFor)
        s.outbox.removeAll { $0.id == message && $0.delivered }
    }

    private func deliver(_ message: UUID, to id: String) {
        let s = slot(id)
        guard let text = s.outbox.first(where: { $0.id == message })?.text else { return }
        Task {
            do {
                try await client.sendText(id, text)
                await markDelivered(message, in: s)
            } catch {
                if let i = s.outbox.firstIndex(where: { $0.id == message }) {
                    s.outbox[i].error = error.localizedDescription
                } else {
                    // The transcript already showed it, so the failure was
                    // only in hearing back.
                    self.error = error.localizedDescription
                }
            }
        }
    }

    /// The pane of the window showing a work: its pop-out's, else the main
    /// window's.
    func pane(for id: String) -> WorkPane { popouts.contains(id) ? popoutPane(id) : main }

    /// Each work's slash commands, as its daemon lists them.
    var commands: [String: [SlashCommand]] = [:]
    private var commandScopes: [String: SlashMenu.Scope] = [:]

    func slashCommands(for work: Work) -> [SlashCommand] {
        let source = commandScopes[work.id]
        let current = SlashMenu.Scope(work)
        if work.hasClaudeControls {
            if source == nil || source == current, let list = commands[work.id] { return list }
            return SlashMenu.builtins
        }
        return source == current ? commands[work.id] ?? [] : []
    }

    /// Loads a work's slash commands for the "/" menu, once per work. A
    /// daemon or machine too old to list them gets Claude Code's own.
    func loadCommands(_ id: String) {
        guard let work = work(id), work.supportsChat, !work.isOffline else { return }
        let current = SlashMenu.Scope(work)
        let source = commandScopes[id]
        guard commands[id] == nil || (source != current && !(source == nil && work.hasClaudeControls)) else { return }
        commandScopes[id] = current
        commands[id] = work.hasClaudeControls ? SlashMenu.builtins : nil
        Task {
            let list = try? await client.commands(id)
            guard commandScopes[id] == current, self.work(id).map(SlashMenu.Scope.init) == current else { return }
            if work.hasClaudeControls {
                if let list, !list.isEmpty { commands[id] = list }
            } else {
                commands[id] = list
            }
        }
    }

    func interrupt(_ id: String) {
        run { try await self.client.keys(id, ["Escape"]) }
    }

    func sendNow(_ id: String) {
        run { try await self.client.sendNow(id) }
    }

    /// A draft upload can finish before the work event reaches the composer.
    func attach(_ id: String, name: String, data: Data) async throws -> Attachment {
        guard work(id) != nil else { throw DaemonError.http(404, "The task is unavailable.") }
        let file = try await client.attach(id, name: name, data: data, draft: true)
        if var current = work(id), current.attachments?.contains(where: { $0.n == file.n }) != true {
            current.attachments = (current.attachments ?? []) + [file]
            mutate { $0.applyAnswer(current) }
        }
        return file
    }

    /// Answers the dialog of the selected work. A dialog that changed
    /// meanwhile is read again.
    func answer(_ id: String, choose: String? = nil, text: String? = nil) {
        guard let p = state.prompts[id], let seen = p.seen else { return }
        Task {
            do {
                try await client.answer(id, Answer(seen: seen, choose: choose, text: text))
                // The daemon says when the screen moves on; look too, so an
                // answered question never stays up.
                for wait in [0.6, 3] where state.prompts[id]?.seen == seen {
                    try? await Task.sleep(for: .seconds(wait))
                    if state.prompts[id]?.seen == seen { await loadPrompt(id) }
                }
            } catch let e as DaemonError where e.status == 409 {
                await loadPrompt(id)
            } catch {
                self.error = error.localizedDescription
            }
        }
    }

    // MARK: model, mode, diff, PR and pin

    func agentState(_ id: String) -> AgentState? { agentStates[id] }

    func loadAgentState(_ id: String) async {
        guard let w = work(id), w.hasClaudeControls, !w.isOffline else { return }
        if let st = try? await client.mode(id) { agentStates[id] = st }
    }

    /// Switches the agent's model as `/model <alias>` does.
    func setModel(_ id: String, alias: String) {
        run {
            try await self.client.sendText(id, "/model " + alias)
            try? await Task.sleep(nanoseconds: 1_500_000_000)
            await self.loadAgentState(id)
        }
    }

    /// Changes Claude's permission mode: Shift+Tab steps through the modes,
    /// so it is pressed once at a time, reading the screen after each press,
    /// until the screen shows the mode asked for.
    func setMode(_ id: String, to target: String) {
        guard !changingMode else { return }
        changingMode = true
        Task {
            defer { changingMode = false }
            do {
                guard let start = try await client.mode(id).mode, !start.isEmpty else {
                    throw DaemonError.http(0, "Claude's mode can't be read while a dialog is up. Answer it first.")
                }
                var now = start
                var presses = 0
                while now != target {
                    if presses == ModeSwitch.maxPresses || (presses > 0 && now == start) {
                        throw DaemonError.http(0, "Claude didn't offer \(ModeSwitch.label(target).lowercased()) mode. Its settings decide which modes Shift+Tab steps through.")
                    }
                    try await client.keys(id, ["BTab"])
                    presses += 1
                    now = try await ModeSwitch.settle(from: now) { try await self.client.mode(id).mode ?? "" }
                }
            } catch {
                self.error = error.localizedDescription
            }
            await loadAgentState(id)
        }
    }

    func loadDiff(_ id: String) async throws -> Diff {
        let diff = try await client.diff(id)
        diffs[id] = diff
        return diff
    }

    /// Asks the daemon to commit, push and open a PR.
    func ship(_ id: String, _ pr: NewPR) {
        shipping.insert(id)
        Task {
            defer { shipping.remove(id) }
            do {
                let opened = try await client.openPR(id, pr)
                notice = "Opened " + opened.url
            } catch {
                self.error = error.localizedDescription
            }
        }
    }

    /// The cloud build boxes a work can build on.
    var buildBoxes: [Machine] { machines.filter { $0.cloud != nil && !$0.isCloudMachine } }

    /// Where the work's heavy commands run: a box, or this Mac with nil.
    func setBuildBox(_ id: String, _ m: Machine?) {
        setBuildBox(id, to: m?.cloud.map { BuildBox(provider: $0.provider, id: $0.id, name: m?.name) } ?? .thisMac)
    }

    func setBuildBox(_ id: String, to box: BuildBox) {
        run {
            let w = try await self.client.setBuildBox(id, box)
            self.mutate { $0.applyAnswer(w) }
        }
    }

    func pin(_ id: String, _ pinned: Bool) {
        run {
            let w = try await self.client.setPinned(id, pinned)
            self.mutate { $0.applyAnswer(w) }
        }
    }

    func decide(_ approval: Approval, approve: Bool) {
        run { try await self.client.decide(approval.id, approve: approve) }
    }

    /// Stops an approved move that waits for the work's agent's turn.
    func cancelMove(_ id: String) {
        run { try await self.client.cancelMove(id) }
    }

    func setSummary(_ id: String, _ summary: String) {
        editingSummary = false
        let s = summary.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !s.isEmpty, s != work(id)?.summary else { return }
        run { _ = try await self.client.setSummary(id, s) }
    }

    func addLink(_ id: String, url: String, title: String) {
        run { _ = try await self.client.addLink(id, url: url, title: title) }
    }

    /// Takes a PR off the work: a linked one is forgotten, one found from
    /// the work's branch stays hidden. The PR itself is untouched.
    func removePR(_ id: String, _ pr: PR) {
        run {
            let w = try await self.client.unlinkPR(id, url: pr.url)
            self.mutate { $0.applyAnswer(w) }
        }
    }

    func renameLink(_ id: String, n: Int, title: String) {
        run { _ = try await self.client.renameLink(id, n: n, title: title) }
    }

    func removeLink(_ id: String, _ link: Link) {
        run { _ = try await self.client.deleteLink(id, n: link.n) }
    }

    func resume(_ id: String, fresh: Bool = false) {
        guard let w = work(id), w.status == Status.ended, !w.isOffline else { return }
        guard w.hasClaudeControls ? !fresh : (fresh || w.hasSavedConversation) else { return }
        run { _ = try await self.client.resume(id, fresh: fresh) }
    }

    /// Starts a queued work's agent.
    func start(_ id: String) {
        run { _ = try await self.client.start(id) }
    }

    /// Makes a new work, attaches its images and starts it, and selects it
    /// in the main window (which stays where it is).
    @discardableResult
    func create(_ r: NewWorkRequest) async throws -> Work {
        var req = r.createWork
        req.place(byPriority: UserDefaults.standard.bool(forKey: "sidebarByPriority"))
        var w = try await client.create(req)
        if !r.images.isEmpty {
            for (name, data) in r.images { _ = try await client.attach(w.id, name: name, data: data) }
            w = try await client.start(w.id)
        }
        WorkDisplayModes.shared.begin(w.id)
        mutate { $0.applyAnswer(w) }
        if r.project {
            await openNewProject(w.id)
            return w
        }
        // From the board, a new task opens in its detail there.
        if mainPage == .board { boardDetail = w.id } else { select(w.id) }
        return w
    }

    // MARK: workflows

    func applyWorkflows(_ l: WorkflowList) {
        workflows = l.workflows
        workflowsOn = l.on
    }

    /// Reads the workflows and the lists their menus offer. A daemon from
    /// before workflows has neither; the page then stays empty.
    func loadWorkflows() async {
        if let l = try? await client.workflows() { applyWorkflows(l) }
        if let c = try? await client.workflowCatalog() { catalog = c }
    }

    func openWorkflows(rule: String? = nil) {
        showWorkflows = true
        revealRule = rule
        Task { await loadWorkflows() }
    }

    /// What the daemon says keeps a rule from being saved, and its notes.
    func checkWorkflow(_ w: Workflow) async throws -> WorkflowProblems {
        try await client.checkWorkflow(w)
    }

    /// Turns a sentence into a draft rule; the daemon asks Claude Code.
    func parseWorkflow(_ sentence: String) async throws -> WorkflowDraft {
        try await client.parseWorkflow(sentence)
    }

    /// Saves a rule; throws what keeps it from being saved.
    func saveWorkflow(_ w: Workflow) async throws {
        _ = try await client.saveWorkflow(w)
        await loadWorkflows()
    }

    func setWorkflowOn(_ w: Workflow, _ on: Bool) {
        if let i = workflows.firstIndex(where: { $0.id == w.id }) {
            workflows[i].on = on
            workflowsOn = workflows.filter(\.on).count
        }
        run {
            _ = try await self.client.setWorkflowOn(w.id, on)
            await self.loadWorkflows()
        }
    }

    func deleteWorkflow(_ w: Workflow) {
        workflows.removeAll { $0.id == w.id }
        workflowsOn = workflows.filter(\.on).count
        run {
            try await self.client.deleteWorkflow(w.id)
            await self.loadWorkflows()
        }
    }

    // MARK: plans

    /// The work's plan round that waits with its plan: the latest one not
    /// approved or ended.
    func planRound(_ id: String) -> WorkflowRun? { slot(id).planRound() }

    /// Keeps a run the daemon answered with in the work's chat.
    private func keepRun(_ workID: String, _ r: WorkflowRun) {
        var item = ChatItem.synthetic(id: "wf-" + r.id, kind: ChatKind.workflow, at: r.date)
        item.workflow = r
        mergeIntoChat(workID, item)
    }

    /// Adds an item the app made to a work's chat, when the chat is loaded:
    /// one that isn't loads whole when it's opened.
    func mergeIntoChat(_ workID: String, _ item: ChatItem) {
        if core.chats[workID]?.loaded == true { mutate { $0.chats[workID]?.merge([item]) } }
    }

    /// The round whose card shows with no plan dialog on screen: a plan
    /// held for Start, starting or being revised, or takes back after
    /// approval.
    func planCardRound(_ id: String) -> WorkflowRun? {
        guard let r = planRound(id), r.planning?.needsCard == true else { return nil }
        return r
    }

    /// The plan card's buttons. A work on a joined machine has no rounds:
    /// approving answers its dialog as any other. A failure shows on the
    /// card.
    func planAct(_ workID: String, _ action: String, run: WorkflowRun? = nil, concerns: [String] = [], text: String? = nil) {
        let p = prompt(workID)
        if work(workID)?.isRemote == true {
            if let p { answer(workID, choose: p.approveKey) }
            return
        }
        planErrors[workID] = nil
        planBusy.insert(workID)
        Task {
            defer { planBusy.remove(workID) }
            do {
                let r = try await client.planAct(workID, PlanAction(seen: p?.seen, action: action, run: run?.id,
                                                                    concerns: concerns.isEmpty ? nil : concerns, text: text))
                if !r.id.isEmpty { keepRun(workID, r) }
                await loadPrompt(workID)
                await loadAgentState(workID)
            } catch let e as DaemonError where e.status == 409 {
                await loadPrompt(workID)
                planErrors[workID] = e.localizedDescription
            } catch {
                planErrors[workID] = error.localizedDescription
            }
        }
    }

    /// "Get takes" from one teammate on the plan the agent shows.
    func planTake(_ workID: String, login: String) {
        planErrors[workID] = nil
        Task {
            do {
                keepRun(workID, try await client.planTake(workID, login: login))
            } catch {
                planErrors[workID] = error.localizedDescription
            }
        }
    }

    /// Runs an ask-first firing now, or skips it.
    func decideRun(_ workID: String, _ r: WorkflowRun, run yes: Bool) {
        decidingRuns.insert(r.id)
        Task {
            defer { decidingRuns.remove(r.id) }
            do {
                keepRun(workID, try await client.decideRun(workID, r.id, run: yes))
            } catch {
                self.error = error.localizedDescription
            }
        }
    }

    func openFolder(_ w: Work) {
        guard let f = w.folder, !f.isEmpty, !w.isRemote else { return }
        NSWorkspace.shared.open(URL(fileURLWithPath: f))
    }

    /// Shows a plain work's output folder in Finder.
    func showOutput(_ w: Work) {
        guard let f = w.output, !f.isEmpty, !w.isRemote else { return }
        NSWorkspace.shared.activateFileViewerSelecting([URL(fileURLWithPath: f)])
    }

    func open(_ url: String) {
        SafeURL.open(url)
    }
}

/// Starts `lasagna daemon` in the background, as the CLI does, with its
/// output in the state folder's daemon.log.
enum DaemonLauncher {
    static func binary(env: [String: String] = ProcessInfo.processInfo.environment) -> String? {
        let home = FileManager.default.homeDirectoryForCurrentUser.path
        var candidates = [env["LASAGNA_BIN"], "\(home)/.local/bin/lasagna", "/opt/homebrew/bin/lasagna", "/usr/local/bin/lasagna"]
        for dir in (env["PATH"] ?? "").split(separator: ":") { candidates.append("\(dir)/lasagna") }
        return candidates.compactMap { $0 }.first { FileManager.default.isExecutableFile(atPath: $0) }
    }

    /// Runs the launch off the main thread, which waits for the shell.
    static func start(home: URL) async throws {
        guard let bin = binary() else {
            throw DaemonError.http(0, "Can't find the lasagna command. Install it with install.sh, or set LASAGNA_BIN.")
        }
        try await Task.detached {
            try FileManager.default.createDirectory(at: home, withIntermediateDirectories: true)
            let log = home.appendingPathComponent("daemon.log").path
            let p = Process()
            p.executableURL = URL(fileURLWithPath: "/bin/sh")
            // nohup and & leave it running on its own once the shell exits.
            p.arguments = ["-c", "nohup \"$0\" daemon >>\"$1\" 2>&1 &", bin, log]
            try p.run()
            p.waitUntilExit()
        }.value
    }

    /// Waits up to tries × 0.2 s for a just-started daemon to answer. The
    /// address is read again on each try: the daemon writes it as it
    /// starts, and it can differ from the one read before.
    static func waitForDaemon(tries: Int) async {
        for _ in 0..<tries {
            try? await Task.sleep(nanoseconds: 200_000_000)
            if (try? await DaemonClient().health()) != nil { return }
        }
    }
}
