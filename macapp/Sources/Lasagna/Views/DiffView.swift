import SwiftUI

/// The work's changes against the branch it started from: its repos and
/// their files on the left, the chosen file's hunks on the right, added
/// lines green and removed lines red.
struct DiffSheet: View {
    @Environment(AppStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    let workID: String
    @State private var selected: String?
    @State private var loading = false
    @State private var loadError: String?

    /// A file's key in the list: its repo and path.
    static func key(_ repo: RepoDiff, _ file: FileDiff) -> String { repo.repo + "\u{0}" + file.path }

    var body: some View {
        let diff = store.diffs[workID]
        VStack(spacing: 0) {
            HStack(spacing: 10) {
                Text("Changes").font(.ui(size: 15, weight: .semibold)).foregroundStyle(Palette.text)
                if let d = diff {
                    let files = d.repos.reduce(0) { $0 + $1.files.count }
                    Text("\(files) \(files == 1 ? "file" : "files")").foregroundStyle(Palette.muted)
                    LineCounts(added: d.repos.reduce(0) { $0 + $1.added }, removed: d.repos.reduce(0) { $0 + $1.removed })
                }
                Spacer()
                if loading && diff != nil { ProgressView().controlSize(.small) }
                IconButton(symbol: "arrow.clockwise", help: "Reload diff") { Task { await reload() } }
                    .disabled(loading)
                Button("Done") { dismiss() }
                    .buttonStyle(LasagnaButton(kind: .secondary))
                    .keyboardShortcut(.cancelAction)
            }
            .font(.ui(size: 13))
            .padding(.horizontal, 16)
            .frame(height: 52)
            Rectangle().fill(Palette.border).frame(height: 1)
            if let loadError {
                HStack {
                    ErrorText(loadError)
                    Spacer()
                    Button("Retry") { Task { await reload() } }
                        .buttonStyle(LasagnaButton())
                }
                .padding(16)
                .frame(maxHeight: diff == nil ? .infinity : nil)
            }
            if let d = diff {
                if d.repos.isEmpty || d.repos.allSatisfy({ $0.files.isEmpty && $0.error == nil }) {
                    EmptyNote(symbol: "checkmark.seal", title: "No changes",
                              detail: d.repos.isEmpty ? "This work has no worktree yet." : "Its branches match where they started.")
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                } else {
                    HStack(spacing: 0) {
                        fileList(d)
                            .frame(width: 280)
                            .background(Palette.sidebar)
                        Rectangle().fill(Palette.border).frame(width: 1)
                        fileView(d)
                    }
                }
            } else if loadError == nil {
                VStack(spacing: 10) {
                    ProgressView().controlSize(.small)
                    Text("Reading the diff…").font(Theme.meta).foregroundStyle(Palette.muted)
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
            }
        }
        .frame(minWidth: 960, idealWidth: 1100, minHeight: 620, idealHeight: 760)
        .background(Palette.canvas)
        .task { await reload() }
    }

    private func reload() async {
        guard !loading else { return }
        loading = true
        loadError = nil
        defer { loading = false }
        do {
            selected = current(try await store.loadDiff(workID))
        } catch {
            if !Task.isCancelled {
                loadError = "Couldn't load changes. " + error.localizedDescription
            }
        }
    }

    private func fileList(_ d: Diff) -> some View {
        let currentFile = current(d)
        return ScrollView {
            LazyVStack(alignment: .leading, spacing: 2) {
                ForEach(d.repos) { r in
                    VStack(alignment: .leading, spacing: 3) {
                        HStack(spacing: 6) {
                            RepoBadge(name: r.repo)
                            Text(r.repo).font(.ui(size: 13, weight: .semibold)).foregroundStyle(Palette.text)
                            Spacer()
                            LineCounts(added: r.added, removed: r.removed)
                        }
                        Text("\(r.branch ?? "") → \(r.base ?? "?")")
                            .font(.ui(size: 11))
                            .foregroundStyle(Palette.faint)
                            .lineLimit(1)
                            .truncationMode(.middle)
                        if r.uncommitted > 0 || r.unpushed > 0 {
                            Text(Self.pending(r)).font(.ui(size: 11)).foregroundStyle(Palette.warning)
                        }
                        if let e = r.error {
                            Text(e).font(.ui(size: 11)).foregroundStyle(Palette.danger)
                        }
                    }
                    .padding(.horizontal, 10)
                    .padding(.top, 12)
                    .padding(.bottom, 6)
                    ForEach(r.files) { f in
                        let key = Self.key(r, f)
                        Button { selected = key } label: {
                            HStack(spacing: 6) {
                                Text(Self.mark(f.status))
                                    .font(.ui(size: 10, weight: .bold, design: .monospaced))
                                    .foregroundStyle(Self.markColor(f.status))
                                    .frame(width: 12)
                                VStack(alignment: .leading, spacing: 1) {
                                    Text((f.path as NSString).lastPathComponent)
                                        .font(.ui(size: 12, weight: .medium))
                                        .foregroundStyle(Palette.text2)
                                        .lineLimit(1)
                                        .truncationMode(.middle)
                                    let dir = (f.path as NSString).deletingLastPathComponent
                                    if !dir.isEmpty {
                                        Text(dir).font(.ui(size: 11)).foregroundStyle(Palette.faint)
                                            .lineLimit(1).truncationMode(.head)
                                    }
                                }
                                Spacer(minLength: 4)
                                LineCounts(added: f.added, removed: f.removed)
                            }
                            .padding(.horizontal, 8)
                            .padding(.vertical, 5)
                            .background(currentFile == key ? Palette.selected : .clear,
                                        in: RoundedRectangle(cornerRadius: Theme.r(7), style: .continuous))
                            .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                        .help(f.path)
                        .accessibilityAddTraits(currentFile == key ? .isSelected : [])
                    }
                    if r.truncated == true {
                        Text("Some files or lines were left out: the repo has more than fits here.")
                            .font(.ui(size: 11)).foregroundStyle(Palette.faint).padding(.horizontal, 10)
                    }
                }
            }
            .padding(6)
        }
    }

    static func pending(_ r: RepoDiff) -> String {
        var parts: [String] = []
        if r.uncommitted > 0 { parts.append("\(r.uncommitted) uncommitted") }
        if r.unpushed > 0 { parts.append("\(r.unpushed) unpushed \(r.unpushed == 1 ? "commit" : "commits")") }
        return parts.joined(separator: " · ")
    }

    static func mark(_ status: String) -> String {
        switch status {
        case "added": return "A"
        case "deleted": return "D"
        case "renamed": return "R"
        default: return "M"
        }
    }

    static func markColor(_ status: String) -> Color {
        switch status {
        case "added": return Palette.success
        case "deleted": return Palette.danger
        case "renamed": return Palette.node
        default: return Palette.warning
        }
    }

    /// The chosen file, or the first one.
    private func current(_ d: Diff) -> String? {
        if let s = selected, d.repos.contains(where: { r in r.files.contains { Self.key(r, $0) == s } }) {
            return s
        }
        for r in d.repos { if let f = r.files.first { return Self.key(r, f) } }
        return nil
    }

    @ViewBuilder
    private func fileView(_ d: Diff) -> some View {
        let key = current(d)
        let found = d.repos.lazy.compactMap { r in r.files.first { Self.key(r, $0) == key } }.first
        if let f = found {
            FileDiffView(file: f)
        } else {
            EmptyNote(symbol: "doc.text.magnifyingglass", title: "Choose a file")
                .frame(maxWidth: .infinity, maxHeight: .infinity)
        }
    }
}

/// One file's hunks, with old and new line numbers.
struct FileDiffView: View {
    let file: FileDiff

    struct Line: Identifiable {
        var id: Int
        var kind: Character
        var text: String
        var old: Int?
        var new: Int?
    }

    /// A hunk's lines with their numbers in the old and the new file.
    static func numbered(_ h: DiffHunk, from id: Int) -> [Line] {
        var old = h.oldStart, new = h.newStart
        var out: [Line] = []
        for (i, l) in h.lines.enumerated() {
            let kind = l.first ?? " "
            let text = String(l.dropFirst())
            switch kind {
            case "+":
                out.append(Line(id: id + i, kind: kind, text: text, new: new))
                new += 1
            case "-":
                out.append(Line(id: id + i, kind: kind, text: text, old: old))
                old += 1
            default:
                out.append(Line(id: id + i, kind: " ", text: text, old: old, new: new))
                old += 1
                new += 1
            }
        }
        return out
    }

    var body: some View {
        VStack(spacing: 0) {
            HStack(spacing: 8) {
                Text(file.from.map { "\($0) → \(file.path)" } ?? file.path)
                    .font(.ui(size: 12, weight: .medium, design: .monospaced))
                    .foregroundStyle(Palette.text)
                    .lineLimit(1)
                    .truncationMode(.middle)
                    .textSelection(.enabled)
                Spacer()
                LineCounts(added: file.added, removed: file.removed)
            }
            .padding(.horizontal, 14)
            .frame(height: 36)
            Rectangle().fill(Palette.border).frame(height: 1)
            if file.binary == true {
                EmptyNote(symbol: "doc.zipper", title: "Binary file", detail: "Its contents aren't shown.")
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else if file.hunks.isEmpty {
                EmptyNote(symbol: "doc", title: file.status == "renamed" ? "Renamed, unchanged" : "No lines changed")
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else {
                GeometryReader { geo in
                ScrollView([.vertical, .horizontal]) {
                    LazyVStack(alignment: .leading, spacing: 0) {
                        ForEach(Array(file.hunks.enumerated()), id: \.offset) { n, h in
                            Text(h.header)
                                .font(.ui(size: 11, design: .monospaced))
                                .foregroundStyle(Palette.muted)
                                .padding(.horizontal, 12)
                                .padding(.vertical, 5)
                                .frame(maxWidth: .infinity, alignment: .leading)
                                .background(Palette.raised)
                            ForEach(Self.numbered(h, from: n * 100_000)) { l in
                                row(l)
                            }
                        }
                        if file.truncated == true {
                            Text("The rest of this file's diff is left out.")
                                .font(.ui(size: 11)).foregroundStyle(Palette.faint).padding(12)
                        }
                    }
                    // Rows span the pane, however short their lines.
                    .frame(minWidth: geo.size.width, alignment: .leading)
                    .textSelection(.enabled)
                }
                }
            }
        }
    }

    private func row(_ l: Line) -> some View {
        HStack(spacing: 0) {
            Text(l.old.map(String.init) ?? "").frame(width: 44, alignment: .trailing)
            Text(l.new.map(String.init) ?? "").frame(width: 44, alignment: .trailing)
            Text(String(l.kind))
                .frame(width: 22)
                .foregroundStyle(l.kind == "+" ? Palette.success : l.kind == "-" ? Palette.danger : Palette.faint)
            Text(l.text.isEmpty ? " " : l.text)
                .foregroundStyle(Palette.text)
                .fixedSize(horizontal: true, vertical: false)
                .padding(.trailing, 16)
        }
        .font(.ui(size: 12, design: .monospaced))
        .foregroundStyle(Palette.faint)
        .frame(minHeight: 19)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(l.kind == "+" ? Palette.addBG : l.kind == "-" ? Palette.delBG : .clear)
    }
}
