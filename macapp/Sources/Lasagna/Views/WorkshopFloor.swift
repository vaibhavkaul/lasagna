import SwiftUI

/// The workshop's own colours: a wooden bench, its lamp, and blueprint
/// paper.
enum Shop {
    static let wood = Color(light: NSColor(hex: 0xC79A63), dark: NSColor(hex: 0x8A6238))
    static let woodEdge = Color(light: NSColor(hex: 0x9C7340), dark: NSColor(hex: 0x5B3F22))
    static let lamp = Color(light: NSColor(hex: 0xF2B544), dark: NSColor(hex: 0xFFCF70))
    static let floor = Color(light: NSColor(hex: 0xF1EEE9), dark: NSColor(hex: 0x12110F))
    static let floorLine = Color(light: NSColor(hex: 0x000000, alpha: 0.045), dark: NSColor(hex: 0xFFFFFF, alpha: 0.03))
    static let wall = Color(light: NSColor(hex: 0xB9B1A5), dark: NSColor(hex: 0x3A352E))
    static let paper = Color(light: NSColor(hex: 0x24518F), dark: NSColor(hex: 0x10294A))
    static let paperLine = Color.white.opacity(0.055)
    static let ink = Color(hex: 0xDCE9FA)
    static let inkMuted = Color(hex: 0xA3BEE0)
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
        Button { store.boardDetail = work.id } label: {
            VStack(spacing: 0) {
                VStack(alignment: .leading, spacing: 9) {
                    HStack(spacing: 7) {
                        Image(systemName: on ? "lamp.desk.fill" : "lamp.desk").font(.ui(size: 13))
                            .foregroundStyle(on ? Shop.lamp : Palette.faint)
                        KeyLine(key: name.key, note: on ? stage.title + since : "Stopped without handing over")
                        Spacer(minLength: 0)
                    }
                    Text(name.text).font(.ui(size: 14, weight: .semibold)).foregroundStyle(Palette.text)
                        .lineLimit(2).multilineTextAlignment(.leading)
                    LiveLines(work: work)
                    if held > 0 {
                        Text("\(held) task\(held == 1 ? " waits" : "s wait") for this").font(.ui(size: 12, weight: .medium)).foregroundStyle(Palette.warning)
                    }
                    if case .noBox(let why) = store.waitReason(work) {
                        Text("On this Mac, not a box: \(why)").font(.ui(size: 12)).foregroundStyle(Palette.warning).lineLimit(2)
                    }
                    HStack(spacing: 8) {
                        Label(place, systemImage: boxed ? "cloud" : "desktopcomputer")
                        Spacer(minLength: 0)
                        if let usd = store.cost(of: work.id)?.usd, usd >= 0.01 { Text(CostFormat.usd(usd)).monospacedDigit() }
                    }
                    .font(.ui(size: 11.5)).foregroundStyle(Palette.muted)
                }
                .padding(13)
                .frame(maxWidth: .infinity, alignment: .topLeading)
                .background {
                    hover ? Palette.hover : Palette.card
                    if on {
                        RadialGradient(colors: [Shop.lamp.opacity(0.2), .clear], center: UnitPoint(x: 0.07, y: 0.06), startRadius: 4, endRadius: 210)
                    }
                }
                .clipShape(UnevenRoundedRectangle(topLeadingRadius: Theme.r(8), topTrailingRadius: Theme.r(8)))
                .overlay(UnevenRoundedRectangle(topLeadingRadius: Theme.r(8), topTrailingRadius: Theme.r(8))
                    .strokeBorder(on ? Shop.lamp.opacity(0.35) : Palette.border))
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

    private var boxed: Bool { work.buildBox?.id.isEmpty == false }
    private var place: String {
        if let b = work.buildBox, boxed { return b.provider.isEmpty ? "Build box" : b.provider.capitalized + " box" }
        return work.node.nonEmpty ?? "This Mac"
    }

    private var since: String {
        guard let s = store.stages.of(work.id)?.since else { return "" }
        return " for " + BoxRunView.span(Int64(Date().timeIntervalSince1970) - s)
    }
}

// MARK: Your table

/// What only you can do: unblock, fill in, or try what's finished.
struct YourTable: View {
    @Environment(AppStore.self) private var store
    /// Only this room's; nil is every room's.
    var room: ShopRoom?

    private func here(_ w: Work) -> Bool { room.map { r in r.works.contains { $0.id == w.id } } ?? true }

    var body: some View {
        // A plan shown in this room is answered there, not here.
        let blocked = store.needsYou().flatMap(\.works).filter { here($0) && !($0.id == room?.id && store.needs($0.id)?.kind == .plan) }
        let back = store.atIntake().filter { $0.intake.phase != .reviewing && here($0.work) }
        let review = store.workshopReview.filter(here)
        let n = blocked.count + back.count + review.count
        let done = store.workshopWorks.filter { store.boardStage($0) == .done }.count
        VStack(alignment: .leading, spacing: 14) {
            AreaSign(title: "Your table", count: n)
            if n == 0 {
                Text("Clear. Finished work and anything an agent can't get past lands here.")
                    .font(.ui(size: 12.5)).foregroundStyle(Palette.muted).fixedSize(horizontal: false, vertical: true)
            }
            ForEach(blocked) { w in
                if store.needs(w.id)?.kind == .plan, store.workshopProjects.of(w.id) != nil { PlanReadyCard(work: w) } else { BlockedCard(work: w) }
            }
            ForEach(back, id: \.work.id) { ReturnedCard(work: $0.work, intake: $0.intake) }
            ForEach(review) { ReviewCard(work: $0) }
            if room == nil, done + store.completedCount > 0 {
                Button("\(done + store.completedCount) finished") { store.openCompleted() }
                    .buttonStyle(.plain).font(.ui(size: 12.5)).foregroundStyle(Palette.muted)
            }
        }
    }
}

/// A finished task, led by what its agent made.
struct ReviewCard: View {
    @Environment(AppStore.self) private var store
    let work: Work
    @State private var sendingBack = false

    var body: some View {
        let name = TaskName(work.summary)
        let decisions = store.stages.of(work.id)?.decisions?.count ?? 0
        VStack(alignment: .leading, spacing: 11) {
            Demo(work: work).frame(height: 170)
            VStack(alignment: .leading, spacing: 4) {
                KeyLine(key: name.key, note: "Ready to try")
                Button { store.boardDetail = work.id } label: {
                    Text(name.text).font(.ui(size: 14, weight: .semibold)).foregroundStyle(Palette.text)
                        .lineLimit(2).multilineTextAlignment(.leading)
                }
                .buttonStyle(.plain)
            }
            HStack(spacing: 8) {
                ForEach(work.allPRs.prefix(3), id: \.pr.url) { PRChip(pr: $0.pr) }
                if decisions > 0 {
                    Text("\(decisions) decision\(decisions == 1 ? "" : "s")").font(.ui(size: 12)).foregroundStyle(Palette.muted)
                }
            }
            if sendingBack {
                SendBackField(work: work) { sendingBack = false }
            } else {
                HStack(spacing: 6) {
                    Button("Looks good") { store.moveTask(work.id, to: .done) }
                        .buttonStyle(LasagnaButton(kind: .primary)).help("Marks it done. Merging stays yours.")
                    Button("Send back…") { sendingBack = true }.buttonStyle(LasagnaButton())
                    Button("Open") { store.boardDetail = work.id }.buttonStyle(LasagnaButton(kind: .quiet))
                }
            }
        }
        .padding(12)
        .surface(Palette.card, radius: 10)
        .contextMenu { TaskMenu(work: work, ask: { _, _ in }) }
    }
}

/// A task stopped for you: what it needs, and the way past it.
struct BlockedCard: View {
    @Environment(AppStore.self) private var store
    let work: Work

    var body: some View {
        let needs = store.needs(work.id)
        let name = TaskName(work.summary)
        VStack(alignment: .leading, spacing: 10) {
            KeyLine(key: name.key, note: name.text)
            Text(needs?.reason ?? "").font(.ui(size: 13.5, weight: .medium)).foregroundStyle(Palette.text)
                .fixedSize(horizontal: false, vertical: true).textSelection(.enabled)
            HStack(spacing: 6) {
                Button(needs?.kind == .plan ? "Build it" : "Done, carry on") { store.unblock(work.id) }
                    .buttonStyle(LasagnaButton(kind: .primary))
                Button("Open") { store.boardDetail = work.id }.buttonStyle(LasagnaButton(kind: .quiet))
            }
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Palette.card, in: RoundedRectangle(cornerRadius: Theme.r(10)))
        .surface(NeedsKind.amber.opacity(0.1), radius: 10, stroke: NeedsKind.amber.opacity(0.5))
        .contextMenu { TaskMenu(work: work, ask: { _, _ in }) }
    }
}

/// A task intake sent back, with what it lacks.
struct ReturnedCard: View {
    @Environment(AppStore.self) private var store
    let work: Work
    let intake: Intake

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text("Sent back by intake").font(.ui(size: 12)).foregroundStyle(Palette.danger)
            Text(work.summary).font(.ui(size: 13.5, weight: .medium)).foregroundStyle(Palette.text).lineLimit(2)
            Text(intake.phase == .failed ? (intake.error ?? "Intake didn't finish")
                 : "Missing: " + (intake.missing ?? []).map(\.what).joined(separator: "; "))
                .font(.ui(size: 12.5)).foregroundStyle(Palette.muted).lineLimit(3)
            Button("Fill it in") { store.sheet = .intake(work.id) }.buttonStyle(LasagnaButton())
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .surface(Palette.card, radius: 10)
    }
}

/// Say what to build and it starts, in one version or several to compare.
struct BuildBar: View {
    @Environment(AppStore.self) private var store
    /// Where it goes: a room's id, or "new" for a project of its own.
    @State private var to: String
    @State private var sent = false

    init(to: String = ShopRoom.oddJobs) { _to = State(initialValue: to) }
    @State private var text = ""
    @State private var versions = 1
    @State private var busy = false
    @State private var error: String?

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 10) {
                TextField("Build something", text: $text,
                          prompt: Text("Describe something to build, or paste a ticket, doc or link").foregroundStyle(Palette.muted), axis: .vertical)
                    .textFieldStyle(.plain)
                    .font(.ui(size: 14))
                    .lineLimit(1...6)
                    .onSubmit(go)
                Menu {
                    Button("Odd jobs") { to = ShopRoom.oddJobs }
                    ForEach(store.areas.list) { a in Button(a.name) { to = "area:" + a.id } }
                    Divider()
                    ForEach(projects) { r in Button(r.title) { to = r.id } }
                    Button("A new project") { to = "new" }
                } label: {
                    Text("Goes to: " + place).font(.ui(size: 12.5)).lineLimit(1)
                }
                .modifier(ThemedMenuStyle())
                .frame(maxWidth: 230).fixedSize(horizontal: true, vertical: false)
                .help(to == "new" ? "Its agent plans the PRs and shows you before any is built" : "The room it's built in")
                if loose { Menu {
                    ForEach(1...3, id: \.self) { n in
                        Button(n == 1 ? "1 version" : "\(n) versions to compare") { versions = n }
                    }
                } label: {
                    Text(versions == 1 ? "1 version" : "\(versions) versions").font(.ui(size: 12.5))
                }
                .modifier(ThemedMenuStyle())
                .fixedSize()
                .help("Agents can build it more than one way at once, so you pick by looking") }
                Button(busy ? "Starting…" : to == "new" ? "Plan it" : loose ? "Build" : "Add", action: go)
                    .buttonStyle(LasagnaButton(kind: .primary))
                    .disabled(busy || trimmed.isEmpty)
            }
            .padding(.leading, 14).padding(.trailing, 8).padding(.vertical, 8)
            .surface(Palette.card, radius: 12, stroke: Palette.input)
            if sent { Text("Sent to the project's agent. It adds the PR to the plan.").font(.ui(size: 12)).foregroundStyle(Palette.muted) }
            if let error { ErrorText(error) }
        }
    }

    private var trimmed: String { text.trimmingCharacters(in: .whitespacesAndNewlines) }
    private var projects: [ShopRoom] { store.workshopRooms.filter { $0.project != nil } }
    private var loose: Bool { to.hasPrefix("area:") }
    private var place: String {
        if to == "new" { return "A new project" }
        if to == ShopRoom.oddJobs { return "Odd jobs" }
        if loose { return store.areas.list.first { "area:" + $0.id == to }?.name ?? "Odd jobs" }
        return projects.first { $0.id == to }?.title ?? "Odd jobs"
    }

    private func go() {
        guard !busy, !trimmed.isEmpty else { return }
        error = nil
        sent = false
        if to != "new", !loose {
            store.send("Add this to the project: " + trimmed, to: to)
            (text, sent) = ("", true)
            return
        }
        busy = true
        Task {
            do {
                try await store.build(trimmed, versions: loose ? versions : 1,
                                      area: loose ? String(to.dropFirst("area:".count)) : "", project: to == "new")
                text = ""
                versions = 1
            } catch { self.error = error.localizedDescription }
            busy = false
        }
    }
}

/// Says what to change; the task goes back to its agent.
struct SendBackField: View {
    @Environment(AppStore.self) private var store
    let work: Work
    var opening = "Sent back from testing: "
    var stage = BoardStage.building
    let close: () -> Void
    @State private var note = ""
    @FocusState private var typing: Bool

    var body: some View {
        HStack(alignment: .bottom, spacing: 8) {
            TextField("What should change?", text: $note, axis: .vertical)
                .lineLimit(1...4).lasagnaField().focused($typing)
                .onSubmit(send)
            Button("Send back", action: send).buttonStyle(LasagnaButton(kind: .primary)).disabled(trimmed.isEmpty)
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
                    Image(systemName: call.isRunning ? "play.fill" : "terminal").font(.ui(size: 9))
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
        case .noBox(let why): return "Builds on this Mac: \(why)"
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

