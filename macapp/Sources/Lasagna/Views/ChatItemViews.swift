import MarkdownUI
import SwiftUI

struct ChatItemView: View {
    @Environment(AppStore.self) private var store
    let item: ChatItem
    let work: Work
    var repeated: Set<String>?
    @Environment(WorkPane.self) private var injectedPane: WorkPane?

    var body: some View {
        let _ = RenderCount.hit("ChatItemView")
        VStack(alignment: .leading, spacing: 8) {
            content
            ChatArtifacts(artifacts: item.artifacts?.filter { repeated?.contains($0.id) != true })
        }
        .environment(\.chatArtifactWorkID, work.id)
        .environment(\.openURL, store.chatOpenURL(work.id, files: item.artifacts, pane: injectedPane ?? store.main))
    }

    @ViewBuilder
    private var content: some View {
        switch item.kind {
        case ChatKind.user: UserBubble(item: item, work: work)
        case ChatKind.assistant:
            AssistantMessage(item: item)
                .overlay(alignment: .topTrailing) { MessageTakeButton(item: item, work: work) }
                .contextMenu { MessageTakeItems(item: item, work: work) }
        case ChatKind.tools:
            // A successful presentation is already represented by its card.
            if item.calls?.count != 1 || item.calls?.first?.tool != "mcp__lasagna__artifact_present"
                || item.artifacts?.contains(where: \.canShow) != true {
                ToolGroup(item: item, native: work.agentID == "codex" || work.agentID == "muse")
            }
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
        if item.artifacts?.contains(where: \.canShow) == true { return true }
        return switch item.kind {
        case ChatKind.user, ChatKind.assistant, ChatKind.tools, ChatKind.question, ChatKind.note: true
        case ChatKind.workflow: item.workflow != nil
        case ChatKind.prereview: item.prereview != nil
        case ChatKind.pair: item.pair != nil
        case ChatKind.approved: item.approved != nil
        default: false
        }
    }
}

private struct UserMessageContent: View {
    let text: String
    let work: Work?
    var images: Int?

    var body: some View {
        let parts = ChatAttachmentParts(text, work: work)
        VStack(alignment: .trailing, spacing: 6) {
            if let work, !parts.files.isEmpty {
                ForEach(Array(parts.files.enumerated()), id: \.offset) { _, file in
                    ChatAttachmentPreview(work: work, file: file).id(file.n)
                }
            } else if let n = images, n > 0 {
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
            if !parts.text.isEmpty {
                Text(parts.text)
                    .font(Theme.body)
                    .foregroundStyle(Palette.text)
                    .lineSpacing(3)
                    .textSelection(.enabled)
                    .padding(.horizontal, 14)
                    .padding(.vertical, 10)
                    .background(Palette.raised, in: RoundedRectangle(cornerRadius: Theme.r(16), style: .continuous))
            }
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
                UserMessageContent(text: item.text ?? "", work: work, images: item.images)
                    .opacity(queued ? 0.6 : 1)
                Truncated(item: item)
                if queued {
                    // As Claude's terminal offers it: take it now, moving a
                    // long command to the background, not after this step.
                    HStack(spacing: 8) {
                        Text("Queued")
                            .font(Theme.meta)
                            .foregroundStyle(Palette.muted)
                        Button("Send now") { store.sendNow(work.id) }
                            .buttonStyle(LasagnaButton(kind: .secondary))
                            .controlSize(.small)
                            .disabled(work.isOffline)
                            .help("Claude takes it now instead of after its current step")
                    }
                    .accessibilityIdentifier("queued-message")
                }
            }
        }
        .padding(.top, 6)
    }

    private var queued: Bool { item.queue == "queued" }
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
    @Environment(WorkPane.self) private var injectedPane: WorkPane?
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
                UserMessageContent(text: message.text, work: store.work(workID))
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
                Text(cancelling ? "Cancelling…" : "Queued for the next turn")
                    .font(Theme.meta)
                    .foregroundStyle(Palette.muted)
                Button("Cancel") { store.cancelNativeSend(message.id, to: workID) }
                    .buttonStyle(LasagnaButton(kind: .secondary))
                    .controlSize(.small)
                    .disabled(cancelling)
            }
        case .failed(let error):
            nativeQueueIssue("Not sent: \(error)", retry: true)
        case .unknown:
            nativeQueueIssue("Delivery unconfirmed. Check Terminal before sending again.", review: true)
        }
    }

    private func nativeQueueIssue(_ text: String, retry: Bool = false, review: Bool = false) -> some View {
        HStack(spacing: 8) {
            Label(text, systemImage: "exclamationmark.circle")
                .font(Theme.meta)
                .foregroundStyle(Palette.danger)
                .lineLimit(2)
            if retry {
                Button("Retry") { store.retryNativeSend(message.id, to: workID) }
                    .buttonStyle(LasagnaButton(kind: .secondary))
                    .controlSize(.small)
                    .disabled(!store.canRetryNativeSend(message, to: workID))
            }
            if review, let work = store.work(workID), !work.isOffline {
                Button("Open Terminal") { (injectedPane ?? store.main).setTerminal(true, for: work) }
                    .buttonStyle(LasagnaButton(kind: .secondary))
                    .controlSize(.small)
            }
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
        let showsDetails = native && calls.count == 1 && calls.first.map(ChatCallDetails.hasDetails) == true
        let isOpen = open ?? (live != nil || showsDetails)
        let agents = calls.filter { c in c.agent.map { native || SubagentGroup.isRunning(c, $0) } ?? false }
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
                        let failed = native && calls.contains { $0.outcome == .failed }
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
            } else if !agents.isEmpty || !helpers.isEmpty {
                VStack(alignment: .leading, spacing: 6) {
                    ForEach(Array(agents.enumerated()), id: \.offset) { _, c in
                        SubagentGroup(call: c, agent: c.agent!)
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
        let text = item.text ?? ""
        switch NativeActivityNote(text) {
        case .context(let used, let limit):
            VStack(alignment: .leading, spacing: 5) {
                Label("Context usage", systemImage: "gauge.with.dots.needle.67percent")
                    .font(.ui(size: 12, weight: .semibold))
                ProgressView(value: Double(min(used, limit)), total: Double(limit))
                    .tint(Palette.warning)
                    .accessibilityHidden(true)
                Text("\(used.formatted()) of \(limit.formatted()) tokens")
                    .font(Theme.meta.monospacedDigit())
                    .textSelection(.enabled)
            }
            .foregroundStyle(Palette.muted)
            .frame(maxWidth: 300, alignment: .leading)
            .accessibilityElement(children: .combine)
        case .plan(let lines):
            VStack(alignment: .leading, spacing: 6) {
                Label("Plan updated", systemImage: "checklist")
                    .font(.ui(size: 12, weight: .semibold))
                    .accessibilityAddTraits(.isHeader)
                ForEach(Array(lines.enumerated()), id: \.offset) { _, line in
                    Label(line, systemImage: NativeActivityNote.planSymbol(for: line))
                        .font(Theme.meta)
                        .textSelection(.enabled)
                }
            }
            .foregroundStyle(Palette.text2)
            .padding(10)
            .frame(maxWidth: .infinity, alignment: .leading)
            .surface(Palette.card, radius: 10)
        case .none:
            Label(text, systemImage: text == "Turn interrupted" ? "stop.circle" : "asterisk")
                .font(.ui(size: 12))
                .foregroundStyle(Palette.muted)
                .textSelection(.enabled)
        }
    }
}

enum NativeActivityNote: Equatable {
    case context(used: Int64, limit: Int64)
    case plan([String])

    init?(_ text: String) {
        let lines = text.split(separator: "\n").map(String.init)
        if lines.first == "Plan updated", lines.count > 1 {
            self = .plan(Array(lines.dropFirst()))
            return
        }
        let parts = text.split(separator: " ")
        guard parts.count == 6, parts[0] == "Context", parts[1] == "usage:", parts[3] == "of", parts[5] == "tokens",
              let used = Int64(parts[2]), let limit = Int64(parts[4]), used > 0, limit > 0 else { return nil }
        self = .context(used: used, limit: limit)
    }

    static func planSymbol(for step: String) -> String {
        if step.hasPrefix("Done · ") { return "checkmark.circle" }
        if step.hasPrefix("In progress · ") { return "clock" }
        if step.hasPrefix("Cancelled · ") { return "xmark.circle" }
        if step.hasPrefix("Pending · ") { return "circle" }
        return "text.alignleft"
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
