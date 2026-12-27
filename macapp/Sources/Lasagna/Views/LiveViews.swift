import SwiftUI

/// How long since a moment, as the chat shows it ("6m 32s"), ticking once a
/// second.
struct Elapsed: View {
    let since: Date?

    var body: some View {
        TimelineView(.periodic(from: .now, by: 1)) { ctx in
            Text(Self.text(since, now: ctx.date))
                .monospacedDigit()
        }
    }

    static func text(_ since: Date?, now: Date = Date()) -> String {
        guard let since else { return "" }
        return Formatting.duration(ms: Int64(max(now.timeIntervalSince(since), 0) * 1000))
    }
}

/// The line at the foot of the chat while the agent works, as the
/// terminal's spinner: "Working · 9m 28s".
struct WorkingLine: View {
    let since: Date?
    @Environment(\.boxActivity) private var box

    var body: some View {
        let _ = RenderCount.hit("WorkingLine")
        HStack(spacing: 8) {
            ProgressView().controlSize(.mini).scaleEffect(0.8)
            HStack(spacing: 4) {
                Text("Working")
                if since != nil {
                    Text("·").foregroundStyle(Palette.faint)
                    Elapsed(since: since)
                }
                if let box, box.isBusy {
                    Text("·").foregroundStyle(Palette.faint)
                    Image(systemName: "server.rack").font(.ui(size: 10, weight: .semibold)).foregroundStyle(Palette.box)
                    Text(box.isWaking ? "waking \(box.box)" : "building on \(box.box)").foregroundStyle(Palette.box)
                }
            }
        }
        .font(.ui(size: 13))
        .foregroundStyle(Palette.muted)
        .padding(.vertical, 2)
        .accessibilityElement(children: .combine)
    }
}

/// A call still running: "Running Bash: gh pr checks 815 --watch · 6m 32s".
/// On a build box it says so first ("Running on cheesy-fettuccine · Bash:
/// ./gradlew test · 2m 10s"), or "Waking cheesy-fettuccine…" while the box
/// starts for it.
struct RunningCallRow: View {
    let call: ChatCall
    @Environment(\.buildBoxName) private var boxName
    @Environment(\.boxActivity) private var activity

    var body: some View {
        let box = call.ranOn(boxName)
        let command = (call.tool == "Bash" ? BoxCommand.inner(call.summary) : nil) ?? call.summary
        HStack(spacing: 6) {
            ProgressView().controlSize(.mini).scaleEffect(0.8)
            if let h = call.helper {
                Text("Asking \(h.name)")
                    .foregroundStyle(Palette.text2)
                    .layoutPriority(1)
                if let cli = HelperRunGroup.harness(h.harness) {
                    Text("in \(cli)").foregroundStyle(Palette.muted)
                }
            } else if let box, activity?.isWaking == true {
                Image(systemName: "server.rack").font(.ui(size: 10, weight: .semibold)).foregroundStyle(Palette.box)
                Text("Waking \(box)…")
                    .fontWeight(.medium)
                    .foregroundStyle(Palette.box)
                    .layoutPriority(1)
                Text(command)
                    .font(Theme.mono)
                    .foregroundStyle(Palette.muted)
                    .lineLimit(1)
                    .truncationMode(.middle)
            } else if let box {
                Text("Running on").foregroundStyle(Palette.text2)
                OnBoxBadge(name: box)
                Text("·").foregroundStyle(Palette.faint)
                Text("\(ToolName.pretty(call.tool)):")
                    .foregroundStyle(Palette.text2)
                    .layoutPriority(1)
                Text(command)
                    .font(Theme.mono)
                    .foregroundStyle(Palette.muted)
                    .lineLimit(1)
                    .truncationMode(.middle)
            } else {
                Text("Running \(ToolName.pretty(call.tool))\(call.summary.isEmpty ? "" : ":")")
                    .foregroundStyle(Palette.text2)
                    .layoutPriority(1)
                Text(call.summary)
                    .font(Theme.mono)
                    .foregroundStyle(Palette.muted)
                    .lineLimit(1)
                    .truncationMode(.middle)
                if let why = call.local { OnThisMacBadge(reason: why) }
            }
            if let at = call.date {
                Text("·").foregroundStyle(Palette.faint)
                Elapsed(since: at)
                    .foregroundStyle(Palette.muted)
                    .layoutPriority(1)
            }
        }
        .font(.ui(size: 13))
    }
}

/// One tool call on a line: its mark, tool and main input.
struct CallRow: View {
    let call: ChatCall
    @Environment(\.buildBoxName) private var boxName
    @State private var hovering = false
    @State private var open = false

    var body: some View {
        VStack(alignment: .leading, spacing: 5) {
            header
            if open {
                ChatCallDetails(call: call)
                    .padding(.leading, 20)
            }
        }
    }

    private var header: some View {
        let box = call.ranOn(boxName)
        let onBox = call.tool == "Bash" ? BoxCommand.inner(call.summary) : nil
        let outcome = call.outcome
        return HStack(alignment: .firstTextBaseline, spacing: 8) {
            Image(systemName: outcome.symbol)
                .font(.ui(size: 10, weight: .bold))
                .foregroundStyle(outcome.color)
                .frame(width: 12)
                .accessibilityLabel(outcome.label)
            Text(ToolName.pretty(call.tool))
                .font(.ui(size: 12, weight: .medium))
                .foregroundStyle(Palette.text2)
            Text(onBox ?? call.summary)
                .font(Theme.mono)
                .lineLimit(open ? nil : 1)
                .truncationMode(.middle)
                .foregroundStyle(Palette.muted)
                .textSelection(.enabled)
            if let box { OnBoxBadge(name: box) } else if let why = call.local { OnThisMacBadge(reason: why) }
            if let a = call.added, let r = call.removed, a + r > 0 {
                LineCounts(added: a, removed: r)
            }
            if call.isRunning, let at = call.date {
                Elapsed(since: at).font(.ui(size: 12)).foregroundStyle(Palette.faint)
            }
            Spacer(minLength: 0)
            if ChatCallDetails.hasDetails(call) {
                Button { open.toggle() } label: {
                    Image(systemName: "chevron.right")
                        .font(.ui(size: 10, weight: .semibold))
                        .foregroundStyle(Palette.muted)
                        .rotationEffect(.degrees(open ? 90 : 0))
                        .frame(width: 22, height: 22)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .help(open ? "Hide tool details" : "Show tool details")
                .accessibilityLabel(open ? "Hide tool details" : "Show tool details")
            }
            let input = onBox ?? call.summary
            if !input.isEmpty {
                CopyButton(text: input, help: call.tool == "Bash" ? "Copy command" : "Copy input")
                    .opacity(hovering ? 1 : 0)
            }
        }
        .contentShape(Rectangle())
        .onHover { hovering = $0 }
    }
}

private extension ChatCall.Outcome {
    var symbol: String {
        switch self {
        case .running: "circle.dotted"
        case .succeeded: "checkmark"
        case .failed: "xmark"
        case .exitStatusUnavailable: "minus"
        }
    }

    var color: Color {
        switch self {
        case .succeeded: Palette.success
        case .failed: Palette.danger
        case .running, .exitStatusUnavailable: Palette.muted
        }
    }

    var label: String {
        switch self {
        case .running: "Running"
        case .succeeded: "Succeeded"
        case .failed: "Failed"
        case .exitStatusUnavailable: "Exit status unavailable"
        }
    }
}

struct ChatCallDetails: View {
    let call: ChatCall

    static func hasDetails(_ call: ChatCall) -> Bool {
        call.background == true || call.exitCode != nil || call.detail.nonEmpty != nil
            || (call.path.nonEmpty != nil && call.path != call.summary) || !call.webLinks.isEmpty
            || call.artifacts?.contains(where: \.canFetch) == true
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 5) {
            if call.background == true {
                Label("Background command", systemImage: "terminal")
                    .font(Theme.meta)
                    .foregroundStyle(Palette.muted)
            }
            if let code = call.exitCode {
                Text("Exit code \(code)")
                    .font(Theme.meta.monospacedDigit())
                    .foregroundStyle(code == 0 ? Palette.success : Palette.danger)
                    .textSelection(.enabled)
            }
            if let path = call.path.nonEmpty, path != call.summary {
                Text(path).font(Theme.mono).foregroundStyle(Palette.muted).textSelection(.enabled)
            }
            if let detail = call.detail.nonEmpty {
                InteractionText(text: detail)
            }
            ForEach(call.webLinks, id: \.self) { url in
                SwiftUI.Link(destination: url) {
                    Label(url.absoluteString, systemImage: "arrow.up.right")
                        .font(Theme.meta)
                        .lineLimit(1)
                        .truncationMode(.middle)
                }
                .foregroundStyle(Palette.primary)
                .help(url.absoluteString)
            }
            ChatArtifacts(artifacts: call.artifacts)
        }
    }
}

/// "+71 −2", green and red.
struct LineCounts: View {
    let added: Int
    let removed: Int

    var body: some View {
        HStack(spacing: 4) {
            Text("+\(added)").foregroundStyle(Palette.success)
            Text("−\(removed)").foregroundStyle(Palette.danger)
        }
        .font(.ui(size: 12, weight: .medium).monospacedDigit())
    }
}

/// A subagent's run under the call that started it: its type and task,
/// how long it ran, and its own calls, indented on a hairline. A running
/// one is open and ticks.
struct SubagentGroup: View {
    let call: ChatCall
    let agent: ChatAgent
    @State private var open: Bool

    init(call: ChatCall, agent: ChatAgent, open: Bool? = nil) {
        self.call = call
        self.agent = agent
        _open = State(initialValue: open ?? Self.isRunning(call, agent))
    }

    static func isRunning(_ call: ChatCall, _ agent: ChatAgent) -> Bool {
        agent.running ?? call.isRunning
    }

    var body: some View {
        let running = Self.isRunning(call, agent)
        VStack(alignment: .leading, spacing: 6) {
            Button {
                withAnimation(.easeOut(duration: 0.15)) { open.toggle() }
            } label: {
                HStack(spacing: 6) {
                    if running {
                        ProgressView().controlSize(.mini).scaleEffect(0.7)
                    } else if call.outcome == .failed {
                        Image(systemName: "xmark.circle")
                            .font(.ui(size: 10, weight: .semibold))
                            .foregroundStyle(Palette.danger)
                            .accessibilityLabel("Failed")
                    } else {
                        Image(systemName: "person.2")
                            .font(.ui(size: 10, weight: .semibold))
                            .foregroundStyle(Palette.node)
                    }
                    Text(agent.type ?? call.tool)
                        .font(.ui(size: 12, weight: .semibold))
                        .foregroundStyle(Palette.text2)
                    Text(agent.description ?? call.summary)
                        .font(.ui(size: 12))
                        .foregroundStyle(Palette.muted)
                        .lineLimit(1)
                        .truncationMode(.tail)
                    Text("·").foregroundStyle(Palette.faint)
                    Group {
                        if running {
                            Elapsed(since: call.date)
                        } else {
                            Text(Formatting.duration(ms: agent.tookMs))
                        }
                    }
                    .font(.ui(size: 12))
                    .foregroundStyle(Palette.faint)
                    Text("\(agent.calls.count + (agent.more ?? 0)) \(agent.calls.count + (agent.more ?? 0) == 1 ? "call" : "calls")")
                        .font(.ui(size: 12))
                        .foregroundStyle(Palette.faint)
                    Image(systemName: "chevron.right")
                        .font(.ui(size: 8, weight: .semibold))
                        .foregroundStyle(Palette.faint)
                        .rotationEffect(.degrees(open ? 90 : 0))
                }
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            if open {
                VStack(alignment: .leading, spacing: 5) {
                    if let more = agent.more, more > 0 {
                        Text("\(more) earlier \(more == 1 ? "call" : "calls")")
                            .font(.ui(size: 11))
                            .foregroundStyle(Palette.faint)
                    }
                    if ChatCallDetails.hasDetails(call) {
                        ChatCallDetails(call: call)
                    }
                    ForEach(Array(agent.calls.enumerated()), id: \.offset) { _, c in
                        CallRow(call: c)
                    }
                    if agent.calls.isEmpty && !ChatCallDetails.hasDetails(call) {
                        Text(running ? "Starting…" : "No tool calls")
                            .font(.ui(size: 12))
                            .foregroundStyle(Palette.faint)
                    }
                }
                .padding(.leading, 12)
                .overlay(alignment: .leading) {
                    Rectangle().fill(Palette.node.opacity(0.35)).frame(width: 2)
                }
                .padding(.leading, 5)
            }
        }
        .padding(10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .surface(Palette.card, radius: 10)
    }
}

/// A brigade run under the call that started it: the helper, a badge for
/// the CLI it ran in, its task and how long it took, and once it ended, its
/// reply. A running one ticks.
struct HelperRunGroup: View {
    let call: ChatCall
    let helper: ChatHelper
    @State private var open: Bool

    init(call: ChatCall, helper: ChatHelper, open: Bool? = nil) {
        self.call = call
        self.helper = helper
        _open = State(initialValue: open ?? (helper.isRunning || helper.reply != nil))
    }

    /// The CLI a harness name stands for.
    static func harness(_ name: String?) -> String? {
        switch name {
        case "codex": return "Codex"
        case "agy": return "Antigravity"
        case "claude": return "Claude Code"
        case let n?: return n
        default: return nil
        }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            Button {
                withAnimation(.easeOut(duration: 0.15)) { open.toggle() }
            } label: {
                HStack(spacing: 6) {
                    if helper.isRunning {
                        ProgressView().controlSize(.mini).scaleEffect(0.7)
                    } else {
                        Image(systemName: helper.status == "done" ? "sparkles" : "exclamationmark.triangle")
                            .font(.ui(size: 10, weight: .semibold))
                            .foregroundStyle(helper.status == "done" ? Palette.primary : Palette.warning)
                    }
                    Text(helper.name)
                        .font(.ui(size: 12, weight: .semibold))
                        .foregroundStyle(Palette.text2)
                    if let h = Self.harness(helper.harness) {
                        Text(h)
                            .font(.ui(size: 10, weight: .semibold))
                            .foregroundStyle(Palette.primary)
                            .padding(.horizontal, 6)
                            .frame(height: 16)
                            .background(Palette.primary.opacity(0.12), in: Pill())
                    }
                    Text(helper.task ?? call.summary)
                        .font(.ui(size: 12))
                        .foregroundStyle(Palette.muted)
                        .lineLimit(1)
                        .truncationMode(.tail)
                    Text("·").foregroundStyle(Palette.faint)
                    Group {
                        if helper.isRunning {
                            Elapsed(since: call.date)
                        } else if let s = helper.status, s != "done" {
                            Text(s)
                        } else {
                            Text(Formatting.duration(ms: helper.tookMs))
                        }
                    }
                    .font(.ui(size: 12))
                    .foregroundStyle(Palette.faint)
                    Image(systemName: "chevron.right")
                        .font(.ui(size: 8, weight: .semibold))
                        .foregroundStyle(Palette.faint)
                        .rotationEffect(.degrees(open ? 90 : 0))
                }
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            if open {
                Group {
                    if let reply = helper.reply, !reply.isEmpty {
                        Text(reply)
                            .font(.ui(size: 13))
                            .foregroundStyle(Palette.text2)
                            .textSelection(.enabled)
                            .lineSpacing(2)
                    } else {
                        Text(helper.isRunning ? "Working on it in \(Self.harness(helper.harness) ?? "its CLI")…" : "No reply")
                            .font(.ui(size: 12))
                            .foregroundStyle(Palette.faint)
                    }
                }
                .padding(.leading, 12)
                .overlay(alignment: .leading) {
                    Rectangle().fill(Palette.primary.opacity(0.35)).frame(width: 2)
                }
                .padding(.leading, 5)
            }
        }
        .padding(10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .surface(Palette.card, radius: 10)
    }
}

/// The files a turn edited: "3 changed files +71 −2", opening to the list,
/// with the work's whole diff a click away.
struct ChangesCard: View {
    @Environment(AppStore.self) private var store
    let changes: [FileChange]
    let work: Work
    @State private var open: Bool

    init(changes: [FileChange], work: Work, open: Bool = false) {
        self.changes = changes
        self.work = work
        _open = State(initialValue: open)
    }

    /// A path as the work sees it: inside its folder, relative to it.
    static func shortPath(_ path: String, folder: String?) -> String {
        if let f = folder, !f.isEmpty, path.hasPrefix(f + "/") { return String(path.dropFirst(f.count + 1)) }
        return path
    }

    var body: some View {
        let _ = RenderCount.hit("ChangesCard")
        let added = changes.reduce(0) { $0 + $1.added }
        let removed = changes.reduce(0) { $0 + $1.removed }
        VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: 8) {
                Button {
                    withAnimation(.easeOut(duration: 0.15)) { open.toggle() }
                } label: {
                    HStack(spacing: 8) {
                        Image(systemName: "doc.on.doc")
                            .font(.ui(size: 11, weight: .medium))
                            .foregroundStyle(Palette.muted)
                        Text("\(changes.count) changed \(changes.count == 1 ? "file" : "files")")
                            .font(.ui(size: 13, weight: .medium))
                            .foregroundStyle(Palette.text)
                        LineCounts(added: added, removed: removed)
                        Image(systemName: "chevron.right")
                            .font(.ui(size: 9, weight: .semibold))
                            .foregroundStyle(Palette.faint)
                            .rotationEffect(.degrees(open ? 90 : 0))
                        Spacer(minLength: 8)
                    }
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                Button("Open diff") { store.sheet = .diff(work.id) }
                    .buttonStyle(LasagnaButton(kind: .quiet))
                    .controlSize(.small)
                    .disabled(work.isOffline)
            }
            .padding(.leading, 12)
            .padding(.trailing, 4)
            .frame(height: 38)
            if open {
                Rectangle().fill(Palette.border).frame(height: 1)
                VStack(alignment: .leading, spacing: 6) {
                    ForEach(changes, id: \.path) { c in
                        let p = Self.shortPath(c.path, folder: work.folder)
                        HStack(spacing: 6) {
                            Text((p as NSString).lastPathComponent)
                                .font(.ui(size: 12, weight: .medium))
                                .foregroundStyle(Palette.text2)
                            Text((p as NSString).deletingLastPathComponent)
                                .font(.ui(size: 12))
                                .foregroundStyle(Palette.faint)
                                .lineLimit(1)
                                .truncationMode(.head)
                            Spacer(minLength: 8)
                            LineCounts(added: c.added, removed: c.removed)
                        }
                        .help(p)
                    }
                }
                .padding(.horizontal, 12)
                .padding(.vertical, 10)
            }
        }
        .surface(Palette.card, radius: 12)
    }
}

/// News about the last action, such as the PR it opened.
struct NoticeBar: View {
    let message: String
    let dismiss: () -> Void

    var body: some View {
        HStack(spacing: 10) {
            Image(systemName: "checkmark.circle.fill").foregroundStyle(Palette.success)
            Text(message).lineLimit(2).textSelection(.enabled).foregroundStyle(Palette.text)
            Spacer()
            Button("Dismiss", action: dismiss).buttonStyle(LasagnaButton(kind: .quiet))
        }
        .font(.ui(size: 13))
        .padding(.horizontal, 16)
        .padding(.vertical, 8)
        .background(Palette.success.opacity(0.1))
    }
}

/// Tool names as people read them: an MCP tool's "mcp__brigade__run"
/// reads "brigade run".
enum ToolName {
    static func pretty(_ tool: String) -> String {
        guard tool.hasPrefix("mcp__") else { return tool }
        let parts = tool.dropFirst(5).components(separatedBy: "__")
        return parts.joined(separator: " ").replacingOccurrences(of: "_", with: " ")
    }

    /// A roster state in words: "unset_var" reads "Needs setup".
    static func state(_ s: String?) -> String {
        switch s {
        case "free"?: return "Free"
        case "full"?: return "Full"
        case "unset_var"?: return "Needs setup"
        case let x? where !x.isEmpty: return x.replacingOccurrences(of: "_", with: " ").capitalized
        default: return "Busy"
        }
    }
}
