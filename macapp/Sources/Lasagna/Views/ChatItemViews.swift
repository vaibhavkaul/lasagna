import MarkdownUI
import SwiftUI

struct ChatItemView: View {
    let item: ChatItem
    let work: Work

    var body: some View {
        let _ = RenderCount.hit("ChatItemView")
        switch item.kind {
        case ChatKind.user: UserBubble(item: item, work: work)
        case ChatKind.assistant:
            AssistantMessage(item: item)
                .overlay(alignment: .topTrailing) { MessageTakeButton(item: item, work: work) }
                .contextMenu { MessageTakeItems(item: item, work: work) }
        case ChatKind.tools: ToolGroup(item: item, native: work.agentID == "codex" || work.agentID == "muse")
        case ChatKind.question: QuestionItem(item: item)
        case ChatKind.note: NoteItem(item: item)
        case ChatKind.workflow:
            if let r = item.workflow { WorkflowChatCard(run: r, work: work) }
        case ChatKind.prereview:
            if let p = item.prereview { TakeCard(take: p, work: work) }
        case ChatKind.pair:
            if let p = item.pair { PairChatCard(item: p, work: work) }
        case ChatKind.approved:
            if let a = item.approved { ApprovedCard(approval: a) }
        default: EmptyView()
        }
    }

    /// Whether the item draws anything: a newer daemon's kinds, and cards
    /// missing what they show, don't.
    static func draws(_ item: ChatItem) -> Bool {
        switch item.kind {
        case ChatKind.user, ChatKind.assistant, ChatKind.tools, ChatKind.question, ChatKind.note: true
        case ChatKind.workflow: item.workflow != nil
        case ChatKind.prereview: item.prereview != nil
        case ChatKind.pair: item.pair != nil
        case ChatKind.approved: item.approved != nil
        default: false
        }
    }
}

/// What the user said: a soft bubble on the right.
struct UserBubble: View {
    @Environment(AppStore.self) private var store
    let item: ChatItem
    let work: Work

    var body: some View {
        let _ = RenderCount.hit("UserBubble")
        HStack {
            Spacer(minLength: 120)
            VStack(alignment: .trailing, spacing: 6) {
                if let n = item.images, n > 0 {
                    HStack(spacing: 6) {
                        ForEach(0..<n, id: \.self) { _ in
                            RoundedRectangle(cornerRadius: Theme.r(8), style: .continuous)
                                .fill(Palette.raised)
                                .frame(width: 64, height: 48)
                                .overlay(Image(systemName: "photo").foregroundStyle(Palette.muted))
                                .overlay(RoundedRectangle(cornerRadius: Theme.r(8), style: .continuous).strokeBorder(Palette.border))
                        }
                    }
                }
                if let t = item.text, !t.isEmpty {
                    Text(t)
                        .font(Theme.body)
                        .foregroundStyle(Palette.text)
                        .lineSpacing(3)
                        .textSelection(.enabled)
                        .padding(.horizontal, 14)
                        .padding(.vertical, 10)
                        .background(Palette.raised, in: RoundedRectangle(cornerRadius: Theme.r(16), style: .continuous))
                }
                Truncated(item: item)
            }
        }
        .padding(.top, 6)
    }
}

/// Messages sent from the composer that the transcript doesn't show yet,
/// at the chat's foot. Kept apart from the chat's rows, so a message going
/// out or landing redraws only these.
struct PendingMessages: View {
    @Environment(AppStore.self) private var store
    let workID: String

    var body: some View {
        let outbox = store.slot(workID).outbox
        ForEach(outbox) { m in
            PendingBubble(message: m, workID: workID)
        }
    }
}

/// A message on its way: the user's bubble, dimmed, saying it's sending,
/// or why it failed with a way to send it again.
struct PendingBubble: View {
    @Environment(AppStore.self) private var store
    let message: OutgoingMessage
    let workID: String

    /// "Sending…", or that its machine is waking first.
    private var sendingLabel: String {
        guard let w = store.work(workID), store.isWaking(w) else { return "Sending…" }
        return "Waking \(w.node ?? "its machine"), then sending…"
    }

    var body: some View {
        HStack {
            Spacer(minLength: 120)
            VStack(alignment: .trailing, spacing: 6) {
                Text(message.text)
                    .font(Theme.body)
                    .foregroundStyle(Palette.text)
                    .lineSpacing(3)
                    .textSelection(.enabled)
                    .padding(.horizontal, 14)
                    .padding(.vertical, 10)
                    .background(Palette.raised, in: RoundedRectangle(cornerRadius: Theme.r(16), style: .continuous))
                    .opacity(message.error == nil ? 0.6 : 1)
                if let queue = message.nativeQueue {
                    nativeQueueStatus(queue)
                } else if let e = message.error {
                    HStack(spacing: 8) {
                        Label("Not sent: \(e)", systemImage: "exclamationmark.circle")
                            .font(Theme.meta)
                            .foregroundStyle(Palette.danger)
                            .lineLimit(2)
                        Button("Send again") { store.retrySend(message.id, to: workID) }
                            .buttonStyle(LasagnaButton(kind: .secondary))
                            .controlSize(.small)
                        Button("Discard") { store.discardSend(message.id, to: workID) }
                            .buttonStyle(LasagnaButton(kind: .quiet))
                            .controlSize(.small)
                    }
                } else {
                    Text(message.delivered ? "Sent" : sendingLabel)
                        .font(Theme.meta)
                        .foregroundStyle(Palette.muted)
                }
            }
        }
        .padding(.top, 6)
        .accessibilityIdentifier("pending-message")
    }

    @ViewBuilder
    private func nativeQueueStatus(_ queue: OutgoingMessage.NativeQueue) -> some View {
        switch queue {
        case .queued, .cancelling:
            let cancelling: Bool = if case .cancelling = queue { true } else { false }
            HStack(spacing: 8) {
                Text(cancelling ? "Cancelling…" : "Queued")
                    .font(Theme.meta)
                    .foregroundStyle(Palette.muted)
                Button("Cancel") { store.cancelNativeSend(message.id, to: workID) }
                    .buttonStyle(LasagnaButton(kind: .secondary))
                    .controlSize(.small)
                    .disabled(cancelling)
            }
        case .failed(let error):
            nativeQueueIssue("Not sent: \(error)")
        case .unknown:
            nativeQueueIssue("Delivery unconfirmed. Check Terminal before sending again.")
        }
    }

    private func nativeQueueIssue(_ text: String) -> some View {
        HStack(spacing: 8) {
            Label(text, systemImage: "exclamationmark.circle")
                .font(Theme.meta)
                .foregroundStyle(Palette.danger)
                .lineLimit(2)
            Button("Dismiss") { store.discardSend(message.id, to: workID) }
                .buttonStyle(LasagnaButton(kind: .quiet))
                .controlSize(.small)
        }
    }
}

/// Parsed replies, so a reply's Markdown is parsed once rather than each
/// time its view is made (scrolling it back into view, a redraw).
@MainActor
enum MarkdownCache {
    private static var parsed: [String: MarkdownContent] = [:]
    static let limit = 4000

    static func content(_ markdown: String) -> MarkdownContent {
        if let c = parsed[markdown] { return c }
        let c = MarkdownContent(markdown)
        if parsed.count >= limit { parsed.removeAll(keepingCapacity: true) }
        parsed[markdown] = c
        return c
    }
}

/// The agent's reply, as markdown on the canvas.
struct AssistantMessage: View {
    let item: ChatItem

    var body: some View {
        let _ = RenderCount.hit("AssistantMessage")
        VStack(alignment: .leading, spacing: 4) {
            Markdown(MarkdownCache.content(item.markdown ?? ""))
                .markdownTheme(.lasagna)
                .textSelection(.enabled)
                .environment(\.openURL, SafeURL.action)
            Truncated(item: item)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

/// A group of tool calls: one quiet line over a hairline. A finished group
/// is closed to "Worked for 12s · Ran 3 shell commands", with where its
/// commands ran; one click opens it to a line per call. While a call runs
/// the group stays open, its line naming the call with a ticking timer,
/// and a subagent it started shows its own calls as they come.
struct ToolGroup: View {
    let item: ChatItem
    private let native: Bool
    /// nil until the user opens or closes it: open while a call runs.
    @State private var open: Bool?
    @State private var hovering = false
    @Environment(\.buildBoxName) private var boxName

    /// How many of a group's calls ran on a build box, and its name
    /// ("3 on cheesy-fettuccine"), or nil when none did.
    static func onBox(_ calls: [ChatCall], _ workBox: String?) -> (count: Int, box: String)? {
        let boxes = calls.compactMap { $0.ranOn(workBox) }
        guard let first = boxes.first else { return nil }
        return (boxes.count, first)
    }

    init(item: ChatItem, open: Bool? = nil, native: Bool = false) {
        self.item = item
        self.native = native
        _open = State(initialValue: open)
    }

    /// What a group's calls did, in a few words: "Ran 3 shell commands,
    /// edited 2 files". Kinds come in the order they were first used.
    static func summary(_ calls: [ChatCall]) -> String {
        var order: [String] = []
        var counts: [String: Int] = [:]
        var files: [String: Set<String>] = [:]
        for c in calls {
            let kind: String
            if c.helper != nil { kind = "helper" } else if c.agent != nil { kind = "agent" } else {
                switch c.tool {
                case "Bash", "BashOutput": kind = "shell"
                case "Edit", "MultiEdit", "Write", "NotebookEdit": kind = "edit"
                case "Read": kind = "read"
                case "Grep", "Glob": kind = "search"
                case "WebFetch", "WebSearch": kind = "web"
                case "TodoWrite": continue
                default: kind = "other"
                }
            }
            if counts[kind] == nil { order.append(kind) }
            counts[kind, default: 0] += 1
            if let p = c.path, !p.isEmpty { files[kind, default: []].insert(p) }
        }
        func n(_ count: Int, _ one: String, _ many: String) -> String { "\(count) \(count == 1 ? one : many)" }
        let parts = order.map { kind -> String in
            let count = counts[kind] ?? 0
            switch kind {
            case "shell": return "ran " + n(count, "shell command", "shell commands")
            case "edit": return "edited " + n(files[kind]?.count ?? count, "file", "files")
            case "read": return "read " + n(files[kind]?.count ?? count, "file", "files")
            case "search": return n(count, "search", "searches")
            case "web": return n(count, "web lookup", "web lookups")
            case "agent": return "ran " + n(count, "subagent", "subagents")
            case "helper": return "asked " + n(count, "helper", "helpers")
            default: return "used " + n(count, "other tool", "other tools")
            }
        }
        let line = parts.joined(separator: ", ")
        return line.prefix(1).uppercased() + line.dropFirst()
    }

    var body: some View {
        let _ = RenderCount.hit("ToolGroup")
        let calls = item.calls ?? []
        let live = calls.last { $0.isRunning }
        let isOpen = open ?? (live != nil)
        let liveAgents = calls.filter { c in c.agent.map { SubagentGroup.isRunning(c, $0) } ?? false }
        let helpers = calls.filter { $0.helper != nil }
        VStack(alignment: .leading, spacing: 0) {
            Button {
                withAnimation(.easeOut(duration: 0.15)) { open = !isOpen }
            } label: {
                HStack(spacing: 6) {
                    if let live {
                        RunningCallRow(call: live)
                        if calls.count > 1 {
                            Text("· \(calls.count) steps").foregroundStyle(Palette.faint)
                        }
                    } else {
                        let hasDuration = !native || (item.tookMs ?? 0) > 0
                        let failed = native && calls.contains { !$0.ok }
                        if failed {
                            Text("Failed").foregroundStyle(Palette.danger).layoutPriority(1)
                        }
                        if hasDuration {
                            if failed { Text("·").foregroundStyle(Palette.faint) }
                            let duration = native && (item.tookMs ?? 0) < 1000 ? "<1s" : Formatting.duration(ms: item.tookMs)
                            Text("Worked for \(duration)").layoutPriority(1)
                        }
                        let what = Self.summary(calls)
                        if !what.isEmpty {
                            if hasDuration || failed { Text("·").foregroundStyle(Palette.faint) }
                            Text(what).lineLimit(1)
                        } else if !hasDuration && !failed {
                            Text("Tool completed")
                        }
                        if let n = Self.onBox(calls, boxName) {
                            OnBoxBadge(name: n.box, count: n.count)
                        }
                        if let why = calls.first(where: { $0.local != nil })?.local {
                            OnThisMacBadge(reason: why)
                        }
                    }
                    Image(systemName: "chevron.right")
                        .font(.ui(size: 9, weight: .semibold))
                        .rotationEffect(.degrees(isOpen ? 90 : 0))
                    Spacer()
                }
                .font(.ui(size: 13))
                .foregroundStyle(hovering ? Palette.text2 : Palette.muted)
                .padding(.bottom, 8)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .onHover { hovering = $0 }
            .help(isOpen ? "Hide the steps" : "Show the steps")
            if isOpen {
                VStack(alignment: .leading, spacing: 6) {
                    ForEach(Array(calls.enumerated()), id: \.offset) { _, c in
                        if let a = c.agent {
                            SubagentGroup(call: c, agent: a)
                        } else if let h = c.helper {
                            HelperRunGroup(call: c, helper: h)
                        } else {
                            CallRow(call: c)
                        }
                    }
                    Truncated(item: item)
                }
                .padding(.bottom, 10)
            } else if !liveAgents.isEmpty || !helpers.isEmpty {
                // Running subagents, and helper runs with their replies, show
                // while the group is closed too.
                VStack(alignment: .leading, spacing: 6) {
                    ForEach(Array(liveAgents.enumerated()), id: \.offset) { _, c in
                        SubagentGroup(call: c, agent: c.agent!, open: true)
                    }
                    ForEach(Array(helpers.enumerated()), id: \.offset) { _, c in
                        HelperRunGroup(call: c, helper: c.helper!)
                    }
                }
                .padding(.bottom, 10)
            }
            Rectangle().fill(Palette.border).frame(height: 1)
        }
    }
}

struct QuestionItem: View {
    let item: ChatItem

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 6) {
                Image(systemName: "questionmark.circle").foregroundStyle(Palette.warning)
                Text(item.prompt ?? "").font(.ui(size: 14, weight: .medium)).foregroundStyle(Palette.text)
            }
            Text((item.options ?? []).joined(separator: "  ·  "))
                .font(.ui(size: 12))
                .foregroundStyle(Palette.muted)
            Text(item.answered == true ? "Answered" : "Waiting for your answer")
                .font(.ui(size: 12, weight: .medium))
                .foregroundStyle(item.answered == true ? Palette.faint : Palette.warning)
        }
        .padding(14)
        .frame(maxWidth: .infinity, alignment: .leading)
        .surface(Palette.card, radius: 12)
    }
}

/// A note between turns: "✱ Running scheduled task".
struct NoteItem: View {
    let item: ChatItem

    var body: some View {
        HStack(spacing: 6) {
            Image(systemName: "asterisk").font(.ui(size: 9, weight: .bold))
            Text(item.text ?? "")
        }
        .font(.ui(size: 12))
        .foregroundStyle(Palette.faint)
    }
}

struct Truncated: View {
    let item: ChatItem

    var body: some View {
        if item.truncated == true {
            Text("Cut short here; the terminal has the rest.")
                .font(.ui(size: 11))
                .foregroundStyle(Palette.faint)
        }
    }
}
