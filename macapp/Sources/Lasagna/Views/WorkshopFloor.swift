import SwiftUI

/// The workshop's own colours: a wooden bench, its lamp, and blueprint
/// paper.
enum Shop {
    static let wood = Color(light: NSColor(hex: 0xC79A63), dark: NSColor(hex: 0x8A6238))
    static let woodEdge = Color(light: NSColor(hex: 0x9C7340), dark: NSColor(hex: 0x5B3F22))
    static let floor = Color(light: NSColor(hex: 0xF1EEE9), dark: NSColor(hex: 0x12110F))
    static let floorLine = Color(light: NSColor(hex: 0x000000, alpha: 0.045), dark: NSColor(hex: 0xFFFFFF, alpha: 0.03))
    static let wall = Color(light: NSColor(hex: 0xB9B1A5), dark: NSColor(hex: 0x3A352E))
    static let paper = Color(light: NSColor(hex: 0x24518F), dark: NSColor(hex: 0x10294A))
    static let paperLine = Color.white.opacity(0.055)
    static let ink = Color(hex: 0xDCE9FA)
    static let inkMuted = Color(hex: 0xA3BEE0)
}

/// A border that slowly blinks, on what can't go on without you. The system
/// runs the animation, so any number of them cost the app nothing.
struct BlinkRing: NSViewRepresentable {
    var color: Color
    var radius: CGFloat
    /// How much of the colour washes over the whole box with the ring.
    var wash: Double = 0

    final class Ring: NSView {
        override func hitTest(_ point: NSPoint) -> NSView? { nil }

        override func viewDidMoveToWindow() {
            super.viewDidMoveToWindow()
            guard window != nil, !NSWorkspace.shared.accessibilityDisplayShouldReduceMotion else { return }
            let a = CABasicAnimation(keyPath: "opacity")
            a.fromValue = 1; a.toValue = 0.15
            a.duration = 0.7; a.autoreverses = true; a.repeatCount = .infinity
            a.timingFunction = CAMediaTimingFunction(name: .easeInEaseOut)
            a.isRemovedOnCompletion = false
            layer?.add(a, forKey: "blink")
        }
    }

    func makeNSView(context: Context) -> Ring {
        let v = Ring()
        v.wantsLayer = true
        v.layer?.borderWidth = 3
        v.setAccessibilityHidden(true)
        return v
    }

    func updateNSView(_ v: Ring, context: Context) {
        v.layer?.borderColor = NSColor(color).cgColor
        v.layer?.backgroundColor = NSColor(color.opacity(wash)).cgColor
        v.layer?.cornerRadius = radius
    }
}

/// Evenly spaced lines both ways: floor tiles, or blueprint paper.
struct GridLines: View {
    var step: CGFloat
    var color: Color

    var body: some View {
        Canvas { ctx, size in
            var p = Path()
            for x in stride(from: step, to: size.width, by: step) { p.move(to: CGPoint(x: x, y: 0)); p.addLine(to: CGPoint(x: x, y: size.height)) }
            for y in stride(from: step, to: size.height, by: step) { p.move(to: CGPoint(x: 0, y: y)); p.addLine(to: CGPoint(x: size.width, y: y)) }
            ctx.stroke(p, with: .color(color), lineWidth: 1)
        }
        .allowsHitTesting(false)
        .accessibilityHidden(true)
    }
}

/// An area's name and count.
struct AreaSign: View {
    let title: String
    var count: Int?
    var color = Palette.text

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 7) {
            Text(title).font(.ui(size: 15, weight: .semibold)).foregroundStyle(color).accessibilityAddTraits(.isHeader)
            if let count { Text("\(count)").font(.ui(size: 13)).foregroundStyle(Palette.muted) }
        }
    }
}

/// A waiting task on a shelf.
struct Crate: View {
    let name: TaskName
    let note: String
    let open: () -> Void
    @State private var hover = false

    var body: some View {
        Button(action: open) {
            VStack(alignment: .leading, spacing: 2) {
                HStack(spacing: 6) {
                    if !name.key.isEmpty { Text(name.key).font(.ui(size: 11, weight: .medium, design: .monospaced)).foregroundStyle(Palette.muted).fixedSize() }
                    Text(name.text).font(.ui(size: 12, weight: .medium)).foregroundStyle(Palette.text).lineLimit(1)
                }
                Text(note).font(.ui(size: 11)).foregroundStyle(Palette.muted).lineLimit(1)
            }
            .padding(.horizontal, 9).padding(.vertical, 6)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(hover ? Palette.hover : Palette.card, in: RoundedRectangle(cornerRadius: Theme.r(4)))
            .overlay(RoundedRectangle(cornerRadius: Theme.r(4)).strokeBorder(Palette.border))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .onHover { hover = $0 }
        .help(name.text + "\n" + note)
    }
}

// MARK: Benches

/// The bench's top and legs, under what's on it.
struct BenchTop: View {
    var lit = true

    var body: some View {
        VStack(spacing: 0) {
            Shop.wood.frame(height: 9)
            Shop.woodEdge.frame(height: 3)
            HStack {
                Shop.woodEdge.frame(width: 7, height: 14)
                Spacer()
                Shop.woodEdge.frame(width: 7, height: 14)
            }
            .padding(.horizontal, 16)
        }
        .opacity(lit ? 1 : 0.4)
        .accessibilityHidden(true)
    }
}

/// An agent at its bench: what it said last and what it runs, under a lamp
/// that is on while it works.
struct Bench: View {
    @Environment(AppStore.self) private var store
    let work: Work
    @State private var hover = false

    var body: some View {
        let name = TaskName(work.summary)
        let stage = store.boardStage(work)
        let held = store.workshopProjects.heldUp(by: work.id)
        let on = work.isWorking || work.status == Status.starting
        let needs = store.needs(work.id), quiet = store.quiet(work), wrong = quiet?.stopped == true
        Button { store.boardDetail = work.id } label: {
            VStack(spacing: 0) {
                VStack(alignment: .leading, spacing: 9) {
                    HStack(spacing: 7) {
                        Image(systemName: on ? "lamp.desk.fill" : "lamp.desk").font(.ui(size: 13))
                            .foregroundStyle(needs != nil ? NeedsKind.amber : on ? Palette.accent : Palette.faint)
                        KeyLine(key: name.key, note: needs != nil ? "Needs you" : !on ? quiet?.why ?? stage.title : store.workshopProjects.of(work.id) != nil ? "Working on the plan" : stage.title + since)
                        Spacer(minLength: 0)
                    }
                    Text.agent(work.agentName, name.text, weight: .bold).font(.ui(size: 14, weight: .semibold)).foregroundStyle(Palette.text)
                        .lineLimit(2).multilineTextAlignment(.leading)
                    if let needs {
                        Text(needs.reason).font(.ui(size: 13)).foregroundStyle(NeedsKind.amber).lineLimit(4).multilineTextAlignment(.leading)
                            .frame(maxWidth: .infinity, minHeight: 74, alignment: .topLeading)
                    } else {
                        LiveLines(work: work)
                    }
                    if held > 0 {
                        Text("\(held) task\(held == 1 ? " waits" : "s wait") for this").font(.ui(size: 12, weight: .medium)).foregroundStyle(Palette.warning)
                    }
                    if case .noBox(let why, let waits) = store.waitReason(work) {
                        Text((waits ? "No box to build on: " : "On this Mac, not a box: ") + why).font(.ui(size: 12)).foregroundStyle(Palette.warning).lineLimit(2)
                    }
                    HStack(spacing: 8) {
                        Label(work.placeName, systemImage: work.isBoxed ? "cloud" : "desktopcomputer")
                        Spacer(minLength: 0)
                        if let usd = store.cost(of: work.id)?.usd, usd >= 0.01 { Text(CostFormat.usd(usd)).monospacedDigit() }
                    }
                    .font(.ui(size: 11.5)).foregroundStyle(Palette.muted)
                }
                .padding(13)
                .frame(maxWidth: .infinity, alignment: .topLeading)
                .background {
                    hover ? Palette.hover : Palette.card
                    if on, needs == nil {
                        RadialGradient(colors: [Palette.accent.opacity(0.18), .clear], center: UnitPoint(x: 0.07, y: 0.06), startRadius: 4, endRadius: 210)
                    }
                }
                .clipShape(UnevenRoundedRectangle(topLeadingRadius: Theme.r(8), topTrailingRadius: Theme.r(8)))
                .overlay(UnevenRoundedRectangle(topLeadingRadius: Theme.r(8), topTrailingRadius: Theme.r(8))
                    .strokeBorder(needs != nil ? NeedsKind.amber.opacity(0.7) : on ? Palette.accent.opacity(0.45) : Palette.border))
                .overlay { if needs != nil || wrong { BlinkRing(color: needs != nil ? NeedsKind.amber : Palette.danger, radius: Theme.r(8)) } }
                .padding(.horizontal, 8)
                BenchTop()
            }
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .onHover { hover = $0 }
        .contextMenu { TaskMenu(work: work, ask: { _, _ in }) }
        .task(id: work.id) { await store.loadChat(work.id) }
    }

    private var since: String {
        guard let s = store.stages.of(work.id)?.since else { return "" }
        return " for " + BoxRunView.span(Int64(Date().timeIntervalSince1970) - s)
    }
}

/// Says what to change; the task goes back to its agent.
struct SendBackField: View {
    @Environment(AppStore.self) private var store
    let work: Work
    var opening = "Sent back from testing: "
    var stage = BoardStage.building
    var verb = "Send back"
    let close: () -> Void
    @State private var note = ""
    @FocusState private var typing: Bool

    var body: some View {
        HStack(alignment: .bottom, spacing: 8) {
            TextField("What should change?", text: $note, axis: .vertical)
                .lineLimit(1...4).lasagnaField().focused($typing)
                .onSubmit(send)
            Button(verb, action: send).buttonStyle(LasagnaButton(kind: .primary)).disabled(trimmed.isEmpty)
            Button("Cancel", action: close).buttonStyle(LasagnaButton(kind: .quiet))
        }
        .onAppear { typing = true }
    }

    private var trimmed: String { note.trimmingCharacters(in: .whitespacesAndNewlines) }

    private func send() {
        guard !trimmed.isEmpty else { return }
        store.send(opening + trimmed, to: work.id)
        store.moveTask(work.id, to: stage)
        close()
    }
}

/// What a task has to show: its newest picture, or its files, or a button
/// that has its agent make something to look at.
struct Demo: View {
    @Environment(AppStore.self) private var store
    let work: Work
    @State private var files: [ChatArtifact]?
    @State private var image: CGImage?
    @State private var html: Data?
    @State private var failed = false
    @State private var asked = false

    var body: some View {
        ZStack {
            RoundedRectangle(cornerRadius: Theme.r(10)).fill(Palette.canvas)
            if let html {
                // The page as on a desktop, shrunk to the card.
                GeometryReader { g in
                    let scale = g.size.width / 960
                    ArtifactRenderer(kind: .html, bytes: html, source: false, phone: false)
                        .frame(width: 960, height: g.size.height / scale)
                        .scaleEffect(scale, anchor: .topLeading)
                }
                .allowsHitTesting(false)
            } else if let image {
                Image(decorative: image, scale: 1).resizable().scaledToFit()
            } else if let files, !files.isEmpty, files.allSatisfy({ $0.webLink != nil }) {
                VStack(spacing: 10) {
                    Image(systemName: "play.circle.fill").font(.ui(size: 38)).foregroundStyle(Palette.primary)
                    Text("Running on \(work.node.nonEmpty ?? "this Mac")").font(.ui(size: 12.5)).foregroundStyle(Palette.muted)
                }
            } else if let files, !files.isEmpty {
                VStack(alignment: .leading, spacing: 8) {
                    ForEach(files.prefix(5)) { f in
                        Label(f.displayName, systemImage: f.webLink == nil ? "doc.richtext" : "globe")
                            .font(.ui(size: 13)).foregroundStyle(Palette.text2).lineLimit(1)
                    }
                }
                .padding(16)
            } else if files != nil {
                VStack(spacing: 10) {
                    Text(asked ? "Its agent is making a demo" : "Its agent handed over without a demo")
                        .font(.ui(size: 12.5)).foregroundStyle(Palette.muted)
                    if !asked {
                        Button("Ask it to show you") {
                            store.askForDemo(work.id)
                            asked = true
                        }
                        .buttonStyle(LasagnaButton())
                        .help("It comes back with a screenshot, a recording, a live preview or a page you can click")
                    }
                }
            } else if failed {
                Text("Couldn't load what it made").font(.ui(size: 12.5)).foregroundStyle(Palette.muted)
            } else {
                ProgressView().controlSize(.small)
            }
        }
        .clipShape(RoundedRectangle(cornerRadius: Theme.r(10)))
        .overlay(RoundedRectangle(cornerRadius: Theme.r(10)).strokeBorder(Palette.border))
        .contentShape(Rectangle())
        .onTapGesture { if files?.isEmpty == false { store.boardDetail = work.id } }
        .task(id: work.id + work.status) { await load() }
    }

    private func load() async {
        guard let index = try? await store.client.artifactIndex(work.id) else {
            failed = files == nil
            return
        }
        let found = index.artifacts ?? []
        (files, failed) = (found, false)
        // The newest page or picture is the demo.
        if let page = found.last(where: { $0.canFetch && (ArtifactKind($0) == .html || $0.canPreview) }), ArtifactKind(page) == .html {
            html = try? await store.client.artifactPreview(page, workID: work.id, html: true)
            if html != nil { return }
        }
        html = nil
        if let pic = found.last(where: \.canPreview),
           let data = try? await store.client.chatArtifact(pic, workID: work.id, download: false) {
            image = ArtifactPreviewData.image(data)
        }
    }
}

/// The end of an agent's conversation: its last words and its last step.
struct LiveLines: View {
    @Environment(AppStore.self) private var store
    let work: Work

    var body: some View {
        let items = store.thread(work.id).items
        let said = items.last { $0.kind == ChatKind.assistant && $0.markdown?.isEmpty == false }?.markdown
        let call = items.last { $0.kind == ChatKind.tools }?.calls?.last
        VStack(alignment: .leading, spacing: 8) {
            if let said {
                Text(LocalizedStringKey(said)).font(.ui(size: 13)).foregroundStyle(Palette.text2)
                    .lineLimit(3).multilineTextAlignment(.leading)
            } else {
                Text(work.statusDetail.nonEmpty ?? "Starting").font(.ui(size: 13)).foregroundStyle(Palette.muted).lineLimit(2)
            }
            if work.buildBox?.id.isEmpty == false {
                BoxRunView(work: work.id)
            } else if let call {
                HStack(spacing: 6) {
                    Text(Image(systemName: call.isRunning ? "play.fill" : "terminal")).font(.ui(size: 9))
                        .foregroundStyle(call.isRunning ? Palette.accent : Palette.faint)
                    Text(call.summary).font(.ui(size: 11, design: .monospaced)).foregroundStyle(Palette.muted)
                        .lineLimit(1).truncationMode(.middle)
                }
            }
        }
        .frame(maxWidth: .infinity, minHeight: 74, alignment: .topLeading)
    }
}

enum WaitText {
    /// "Waits for ABC-12, building for 1h", with every task it waits on.
    @MainActor static func of(_ r: WaitReason, _ work: Work, _ store: AppStore) -> String {
        switch r {
        case .starting: return "Its agent is starting"
        case .box: return "Waits for its build box to start"
        case .noBox(let why, let waits): return (waits ? "Waits for a box: " : "Builds on this Mac: ") + why
        case .phase(let phase): return "Waits for all of \(phase) to be merged or done"
        case .tasks(let keys):
            let subs = store.workshopProjects.parent(of: work.id)?.project.subtasks ?? []
            return "Waits for " + keys.map { k in
                guard let t = subs.first(where: { $0.key == k }), let id = t.workId else { return k }
                if store.needs(id) != nil { return "\(k), which needs you" }
                return "\(k), \(BoardStage(rawValue: t.stage ?? "")?.title.lowercased() ?? "not started")"
            }.joined(separator: " and ")
        }
    }
}

/// "ABC-12 · Building for 1h".
struct KeyLine: View {
    let key: String
    let note: String

    var body: some View {
        HStack(spacing: 7) {
            if !key.isEmpty { Text(key).font(.ui(size: 12, weight: .medium, design: .monospaced)).foregroundStyle(Palette.text2) }
            Text(note).font(.ui(size: 12)).foregroundStyle(Palette.muted).lineLimit(1)
        }
    }
}

/// A PR as a small button: its number and how its checks are.
struct PRChip: View {
    let pr: PR

    var body: some View {
        let failing = (pr.ci ?? "").lowercased().hasPrefix("fail")
        Button {
            if let u = SafeURL.web(pr.url) { NSWorkspace.shared.open(u) }
        } label: {
            HStack(spacing: 5) {
                Image(systemName: "arrow.triangle.pull").font(.ui(size: 10, weight: .semibold))
                    .foregroundStyle(failing ? Palette.danger : (pr.ci == "pending" ? Palette.warning : Palette.success))
                Text(verbatim: "#\(pr.number)").font(.ui(size: 12))
                if failing { Text("checks failing").font(.ui(size: 12)).foregroundStyle(Palette.danger) }
            }
            .foregroundStyle(Palette.text2)
            .padding(.horizontal, 8).padding(.vertical, 3)
            .background(Palette.selected, in: Pill())
        }
        .buttonStyle(.plain)
        .help(pr.title ?? pr.url)
    }
}

