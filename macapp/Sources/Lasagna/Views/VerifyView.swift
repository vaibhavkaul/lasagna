import SwiftUI

/// Where you verify a project: one running app with its finished PRs in it,
/// and what to check there. Its lead agent puts it together and keeps it up.
struct VerifyView: View {
    @Environment(AppStore.self) private var store
    let work: Work
    let project: Project
    let chat: () -> Void

    var body: some View {
        let trial = project.trial
        let apps = trial?.apps ?? []
        VStack(alignment: .leading, spacing: 18) {
            if trial?.isAsked == true { settingUp(first: apps.isEmpty) }
            if apps.isEmpty {
                if trial?.isAsked != true { nothing }
            } else if let trial {
                ForEach(apps, id: \.self) { TrialAppCard(work: work, app: $0, asked: trial.isAsked) }
                contents(trial)
                checks(trial)
            }
        }
        .frame(maxWidth: 860, alignment: .leading)
    }

    private var nothing: some View {
        let ready = (project.subtasks ?? []).filter { !$0.isLinked && ($0.stage == "testing" || $0.stage == "done") }.count
        return VStack(alignment: .leading, spacing: 10) {
            Text("Nothing is running to try yet").font(.ui(size: 17, weight: .semibold)).foregroundStyle(Palette.text)
            Text(ready == 0 ? "No PR is finished yet. Once some are, the lead agent runs them together here."
                 : "\(ready) PR\(ready == 1 ? " is" : "s are") finished. The lead agent can put \(ready == 1 ? "it" : "them") together in one running app, with what to check in it.")
                .font(.ui(size: 13.5)).foregroundStyle(Palette.text2).fixedSize(horizontal: false, vertical: true)
            Button("Get it running") { store.askTrial(work.id) }.buttonStyle(LasagnaButton(kind: .primary)).disabled(ready == 0)
        }
        .padding(18)
        .frame(maxWidth: .infinity, alignment: .leading)
        .surface(Palette.card, radius: 10)
    }

    /// While the lead agent is at it, or stopped before it was there.
    @ViewBuilder private func settingUp(first: Bool) -> some View {
        let needs = store.needs(work.id)
        let stopped = !work.isWorking && work.status != Status.starting && Int64(Date().timeIntervalSince1970) - (project.trial?.asked ?? 0) > 90
        VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 8) {
                if needs == nil && !stopped { ProgressView().controlSize(.small) }
                Text(needs != nil ? "The lead agent needs you before it can run" : stopped ? "The lead agent stopped before it was running"
                     : first ? "The lead agent is getting it running" : "The lead agent is updating the running app")
                    .font(.ui(size: 15, weight: .semibold)).foregroundStyle(needs != nil || stopped ? NeedsKind.amber : Palette.text)
            }
            if let needs { Text(needs.reason).font(.ui(size: 13)).foregroundStyle(Palette.text).fixedSize(horizontal: false, vertical: true).textSelection(.enabled) } else { LiveLines(work: work) }
            HStack(spacing: 8) {
                Button(needs != nil ? "Answer it" : "Open its chat", action: chat).buttonStyle(LasagnaButton(kind: needs != nil || stopped ? .primary : .secondary))
                if stopped, needs == nil { Button("Ask again") { store.askTrial(work.id) }.buttonStyle(LasagnaButton()) }
            }
        }
        .padding(18)
        .frame(maxWidth: .infinity, alignment: .leading)
        .surface(Palette.card, radius: 10)
        .task(id: work.id) { await store.loadChat(work.id) }
    }

    @ViewBuilder private func contents(_ trial: Trial) -> some View {
        let inside = (project.subtasks ?? []).filter { trial.includes?.contains($0.key) == true }
        let new = store.notInTrial(project)
        VStack(alignment: .leading, spacing: 8) {
            if !inside.isEmpty {
                Text("\(inside.count) PR\(inside.count == 1 ? "" : "s") in it").font(.ui(size: 13, weight: .medium)).foregroundStyle(Palette.text)
                LazyVGrid(columns: [GridItem(.adaptive(minimum: 250), spacing: 8, alignment: .leading)], alignment: .leading, spacing: 6) {
                    ForEach(inside) { t in
                        HStack(spacing: 6) {
                            if let pr = store.planPR(t) { PRChip(pr: pr) }
                            Text(store.planTitle(t)).font(.ui(size: 12.5)).foregroundStyle(Palette.text2).lineLimit(1)
                        }
                        .help(store.planTitle(t))
                    }
                }
            }
            if let out = trial.leftOut, !out.isEmpty {
                Text("Not in it: " + out).font(.ui(size: 12.5)).foregroundStyle(Palette.muted).fixedSize(horizontal: false, vertical: true).textSelection(.enabled)
            }
            if !new.isEmpty, !trial.isAsked {
                HStack(spacing: 10) {
                    Text(new.count == 1 ? "Finished since: " + store.planTitle(new[0]) : "\(new.count) more PRs have finished since").font(.ui(size: 12.5)).foregroundStyle(Palette.text)
                        .help(new.map { store.planTitle($0) }.joined(separator: "\n"))
                    Button("Add to the app") { store.askTrial(work.id, note: "Finished since you last put it together: " + new.map(\.key).joined(separator: ", ")) }
                        .buttonStyle(LasagnaButton())
                }
            }
        }
    }

    @ViewBuilder private func checks(_ trial: Trial) -> some View {
        let all = trial.checks ?? []
        if !all.isEmpty {
            let left = store.toVerify(project)
            VStack(alignment: .leading, spacing: 10) {
                HStack(alignment: .firstTextBaseline, spacing: 8) {
                    AreaSign(title: "What to check")
                    Text("\(trial.worked) of \(all.count) work").font(.ui(size: 13)).monospacedDigit().foregroundStyle(Palette.muted)
                }
                VStack(spacing: 0) {
                    ForEach(Array(all.enumerated()), id: \.element.id) { i, c in
                        if i > 0 { Divider() }
                        TrialCheckRow(project: work.id, number: i + 1, check: c)
                    }
                }
                .surface(Palette.card, radius: 10)
                if trial.worked == all.count {
                    HStack(spacing: 12) {
                        Text("Everything you checked works").font(.ui(size: 14, weight: .semibold)).foregroundStyle(Palette.success)
                        if !left.isEmpty {
                            Button("Mark its \(left.count) PR\(left.count == 1 ? "" : "s") verified") {
                                for t in left { if let id = t.workId { store.moveTask(id, to: .done) } }
                            }
                            .buttonStyle(LasagnaButton(kind: .primary)).help("Moves their tasks to Done. Merging stays yours.")
                        }
                    }
                }
            }
        }
    }
}

/// The app to open: whether it's up, and how to get in.
private struct TrialAppCard: View {
    @Environment(AppStore.self) private var store
    let work: Work
    let app: Trial.App
    let asked: Bool
    @State private var up: Bool?

    var body: some View {
        let url = URL(string: app.url)
        VStack(alignment: .leading, spacing: 12) {
            HStack(spacing: 12) {
                VStack(alignment: .leading, spacing: 4) {
                    Text(app.name).font(.ui(size: 17, weight: .semibold)).foregroundStyle(Palette.text)
                    HStack(spacing: 7) {
                        StatusDot(color: up == true ? Palette.success : up == false ? Palette.danger : Palette.faint, size: 8)
                        Text(up == true ? "Running" : up == false ? "Not running" : "Looking for it").foregroundStyle(up == false ? Palette.danger : Palette.text2)
                        Text(app.url).foregroundStyle(Palette.muted).textSelection(.enabled).lineLimit(1)
                    }
                    .font(.ui(size: 12.5))
                }
                Spacer(minLength: 8)
                if up == false, !asked {
                    Button("Start it again") { store.askTrial(work.id, note: "\(app.name) at \(app.url) isn't running any more.") }.buttonStyle(LasagnaButton(kind: .primary))
                } else {
                    Button("Open it") { if let url { NSWorkspace.shared.open(url) } }.buttonStyle(LasagnaButton(kind: .primary)).disabled(up == false)
                }
            }
            if let s = app.signIn, !s.isEmpty {
                HStack(alignment: .firstTextBaseline, spacing: 10) {
                    Text("Sign in").font(.ui(size: 12.5, weight: .medium)).foregroundStyle(Palette.muted)
                    Text(s).font(.ui(size: 13)).foregroundStyle(Palette.text).textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
                }
            }
        }
        .padding(18)
        .surface(Palette.card, radius: 10)
        .task(id: app.url) {
            while !Task.isCancelled {
                if let url { up = await Self.answers(url) }
                try? await Task.sleep(for: .seconds(5))
            }
        }
    }

    /// Whether anything answers there, whatever it says.
    private static func answers(_ url: URL) async -> Bool {
        var r = URLRequest(url: url, cachePolicy: .reloadIgnoringLocalCacheData, timeoutInterval: 4)
        r.httpMethod = "HEAD"
        return (try? await URLSession.shared.data(for: r, delegate: StayPut.shared)) != nil
    }

    /// A redirect is an answer; it isn't followed.
    private final class StayPut: NSObject, URLSessionTaskDelegate {
        static let shared = StayPut()
        func urlSession(_ session: URLSession, task: URLSessionTask, willPerformHTTPRedirection response: HTTPURLResponse, newRequest request: URLRequest) async -> URLRequest? { nil }
    }
}

/// One check: what to do, what to see, and how it went.
private struct TrialCheckRow: View {
    @Environment(AppStore.self) private var store
    let project: String
    let number: Int
    let check: Trial.Check
    @State private var telling = false
    @State private var note = ""

    var body: some View {
        let works = check.result == Trial.Check.works, wrong = check.result == Trial.Check.wrong
        HStack(alignment: .top, spacing: 12) {
            Group {
                if works { Image(systemName: "checkmark.circle.fill").foregroundStyle(Palette.success) }
                else if wrong { Image(systemName: "exclamationmark.circle.fill").foregroundStyle(NeedsKind.amber) }
                else { Text("\(number)").monospacedDigit().foregroundStyle(Palette.muted) }
            }
            .font(.ui(size: 15, weight: .medium)).frame(width: 20)
            VStack(alignment: .leading, spacing: 6) {
                Text(check.title).font(.ui(size: 14, weight: .medium)).foregroundStyle(works ? Palette.muted : Palette.text)
                if !works {
                    if let h = check.how, !h.isEmpty { Text(h).font(.ui(size: 13)).foregroundStyle(Palette.text2) }
                    if let e = check.expect, !e.isEmpty { Text("You should see: " + e).font(.ui(size: 13)).foregroundStyle(Palette.muted) }
                }
                if wrong, let n = check.note, !n.isEmpty { Text("You said: " + n + " The lead agent is on it.").font(.ui(size: 12.5)).foregroundStyle(NeedsKind.amber) }
                if telling {
                    HStack(alignment: .bottom, spacing: 8) {
                        TextField("What's off?", text: $note, axis: .vertical).lineLimit(1...4).lasagnaField().onSubmit(tell)
                        Button("Send", action: tell).buttonStyle(LasagnaButton(kind: .primary)).disabled(trimmed.isEmpty)
                        Button("Cancel") { telling = false }.buttonStyle(LasagnaButton(kind: .quiet))
                    }
                }
            }
            .fixedSize(horizontal: false, vertical: true).textSelection(.enabled)
            .frame(maxWidth: .infinity, alignment: .leading)
            if works {
                Button("Undo") { store.checkTrial(project, check.key, "") }.buttonStyle(LasagnaButton(kind: .quiet))
            } else if !telling {
                Button("Works") { store.checkTrial(project, check.key, Trial.Check.works) }.buttonStyle(LasagnaButton())
                Button("Something's off") { note = ""; telling = true }.buttonStyle(LasagnaButton(kind: .quiet))
            }
        }
        .padding(14)
    }

    private var trimmed: String { note.trimmingCharacters(in: .whitespacesAndNewlines) }
    private func tell() {
        guard !trimmed.isEmpty else { return }
        store.checkTrial(project, check.key, Trial.Check.wrong, note: trimmed)
        telling = false
    }
}
