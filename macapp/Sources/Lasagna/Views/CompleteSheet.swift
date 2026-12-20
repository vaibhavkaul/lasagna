import SwiftUI

/// ⌘⌫: completing a work stops its agent and removes its worktrees and
/// folder; its summary, tickets, PRs and docs stay in History. Work that
/// isn't saved anywhere stops it, unless the user discards it.
struct CompleteSheet: View {
    @Environment(AppStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    let workID: String
    @State private var unsaved: [Unsaved]?
    @State private var busy = false
    @State private var error: String?
    /// An Everyday work's files (nil while loading), and the ones ticked
    /// for the Trash.
    @State private var files: [OutputFile]?
    @State private var trash: Set<String> = []

    var body: some View {
        let w = store.work(workID)
        VStack(alignment: .leading, spacing: 14) {
            Text("Complete this work?").font(.ui(size: 17, weight: .semibold)).foregroundStyle(Palette.text)
            Text(w?.summary ?? workID).font(.ui(size: 14)).foregroundStyle(Palette.text2).lineLimit(3)
            let plain = w?.plain == true
            if !plain || !(w?.repos ?? []).isEmpty {
                VStack(alignment: .leading, spacing: 8) {
                    Text("The agent stops, and these go:").font(.ui(size: 12, weight: .medium)).foregroundStyle(Palette.muted)
                    ForEach(w?.repos ?? [], id: \.name) { r in
                        HStack(spacing: 8) {
                            RepoBadge(name: r.name)
                            Text("\(r.name) worktree").foregroundStyle(Palette.text)
                            if let b = r.branch { Text(b).font(Theme.mono).foregroundStyle(Palette.muted).lineLimit(1) }
                        }
                    }
                    if !plain {
                        HStack(spacing: 8) {
                            Image(systemName: "folder").font(.ui(size: 11)).foregroundStyle(Palette.muted).frame(width: 16)
                            Text("The work's folder and attachments").foregroundStyle(Palette.text)
                        }
                    }
                }
                .font(.ui(size: 13))
                .padding(12)
                .frame(maxWidth: .infinity, alignment: .leading)
                .surface(Palette.canvas, radius: 12)
            }
            if plain, let files {
                if files.isEmpty {
                    Text("Nothing was saved by this work, so nothing is removed.").font(.ui(size: 13)).foregroundStyle(Palette.text2)
                } else {
                    OutputKeepList(folder: keptIn(w), files: files, trash: $trash)
                }
            }
            Text("Its summary, tickets, PRs and docs stay in History.").font(.ui(size: 12)).foregroundStyle(Palette.muted)
            if let unsaved, !unsaved.isEmpty {
                VStack(alignment: .leading, spacing: 6) {
                    Label("Not completed: this holds work saved nowhere else", systemImage: "exclamationmark.triangle.fill")
                        .font(.ui(size: 13, weight: .semibold))
                        .foregroundStyle(Palette.warning)
                    ForEach(unsaved, id: \.self) { u in
                        Text("\(u.repo) (\(u.branch)): \(u.reason)").font(.ui(size: 12)).foregroundStyle(Palette.text2)
                    }
                    Text("Discarding throws this work away for good.").font(.ui(size: 12)).foregroundStyle(Palette.danger)
                }
                .padding(12)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(Palette.warning.opacity(0.08), in: RoundedRectangle(cornerRadius: Theme.r(12), style: .continuous))
            } else if unsaved == nil {
                ProgressView().controlSize(.small)
            }
            if let error { ErrorText(error) }
            HStack(spacing: 8) {
                Spacer()
                Button("Cancel") { dismiss() }
                    .buttonStyle(LasagnaButton())
                    .keyboardShortcut(.cancelAction)
                if let unsaved, !unsaved.isEmpty {
                    Button("Discard and complete") { complete(discard: true) }
                        .buttonStyle(LasagnaButton(kind: .danger))
                        .disabled(busy)
                } else {
                    Button(trash.isEmpty ? "Complete" : "Complete and move \(trash.count) to Trash") { complete(discard: false) }
                        .buttonStyle(LasagnaButton(kind: .primary))
                        .keyboardShortcut(.defaultAction)
                        .disabled(busy || unsaved == nil)
                }
            }
        }
        .padding(22)
        .frame(width: 480)
        .background(Palette.card)
        .task {
            if store.work(workID)?.plain == true {
                files = (try? await store.client.outputFiles(workID)) ?? []
            }
            do {
                unsaved = try await store.client.unsaved(workID)
            } catch {
                unsaved = []
                self.error = error.localizedDescription
            }
        }
    }

    /// Where kept files end up: the work's output folder, or a new one in
    /// the Everyday folder.
    private func keptIn(_ w: Work?) -> String {
        if let out = w?.output, !out.isEmpty { return "Kept in \((out as NSString).abbreviatingWithTildeInPath)" }
        return "Kept in a new folder in \((store.use.folder as NSString).abbreviatingWithTildeInPath)"
    }

    private func complete(discard: Bool) {
        busy = true
        error = nil
        Task {
            do {
                _ = try await store.client.complete(workID, discard: discard, trash: (files ?? []).map(\.name).filter(trash.contains))
                // As the daemon's event would: the main window moves on,
                // and the work's own window closes.
                store.receive(Event(type: .removed, id: workID))
                await store.refreshSide()
                dismiss()
            } catch let e as DaemonError where e.status == 409 {
                if case .http(_, let body) = e, let refused = try? JSON.decoder.decode(CompleteRefused.self, from: Data(body.utf8)) {
                    unsaved = refused.unsaved
                } else {
                    error = e.localizedDescription
                }
            } catch {
                self.error = error.localizedDescription
            }
            busy = false
        }
    }
}

/// Complete's list of an Everyday work's files: everything is kept unless
/// ticked, and ticked files go to the Trash, where they can be put back.
struct OutputKeepList: View {
    /// Where the kept files go, as a line.
    let folder: String
    let files: [OutputFile]
    @Binding var trash: Set<String>
    static let shown = 12

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            Text("Files from this work").font(.ui(size: 12, weight: .medium)).foregroundStyle(Palette.muted)
            Text(folder).font(.ui(size: 12)).foregroundStyle(Palette.muted).lineLimit(1).truncationMode(.middle)
            ForEach(files.prefix(Self.shown), id: \.name) { f in
                Toggle(isOn: Binding(get: { trash.contains(f.name) }, set: { if $0 { trash.insert(f.name) } else { trash.remove(f.name) } })) {
                    HStack(spacing: 8) {
                        Image(systemName: f.dir == true ? "folder" : "doc").font(.ui(size: 11)).foregroundStyle(Palette.muted)
                        Text(f.name).foregroundStyle(Palette.text).lineLimit(1).truncationMode(.middle)
                        Spacer(minLength: 8)
                        Text(ByteCountFormatter.string(fromByteCount: f.size, countStyle: .file))
                        Text(Formatting.age(seconds: Int(Date().timeIntervalSince1970) - Int(f.modified)))
                            .frame(minWidth: 32, alignment: .trailing)
                    }
                    .font(.ui(size: 12)).foregroundStyle(Palette.muted)
                }
                .toggleStyle(.checkbox)
            }
            if files.count > Self.shown {
                Text("and \(files.count - Self.shown) more, kept").font(.ui(size: 12)).foregroundStyle(Palette.muted)
            }
            Text(trash.isEmpty ? "Everything here is kept. Tick files to move them to the Trash."
                 : "Ticked files go to the Trash, where you can put them back. The rest is kept.")
                .font(.ui(size: 12)).foregroundStyle(trash.isEmpty ? Palette.muted : Palette.warning)
        }
        .font(.ui(size: 13))
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .surface(Palette.canvas, radius: 12)
    }
}
