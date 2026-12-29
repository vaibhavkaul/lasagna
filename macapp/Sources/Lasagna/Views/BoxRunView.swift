import SwiftUI

/// GET /works/{id}/box/log: a task's latest build-box command and the end
/// of what it printed.
struct BoxLog: Codable, Hashable {
    var command: String?
    var started: Int64?
    var ended: Int64?
    var exit: Int?
    var running: Bool?
    var text: String
}

/// What a task is doing on its build box, read every few seconds while it
/// shows: the command on a card, the command and its output in the detail.
struct BoxRunView: View {
    @Environment(AppStore.self) private var store
    let work: String
    /// The detail's view: the output too.
    var full = false
    @State private var log: BoxLog?

    var body: some View {
        // Always a view, even before the first read, so the task runs.
        VStack(alignment: .leading, spacing: 0) {
            if let log, let command = log.command {
                if full { detail(log, command) } else { line(log, command) }
            } else if full {
                Text(log == nil ? "Reading…" : "Nothing has run on it yet")
                    .font(.ui(size: 12)).foregroundStyle(Palette.faint)
            }
        }
        .task(id: work) {
            while !Task.isCancelled {
                log = try? await store.client.boxLog(work)
                try? await Task.sleep(for: .seconds(full ? 2 : 5))
            }
        }
    }

    private func status(_ log: BoxLog) -> String {
        let now = Int64(Date().timeIntervalSince1970)
        if log.running == true, let s = log.started { return "running " + Self.span(now - s) }
        if let e = log.exit, let end = log.ended {
            return (e != 0 ? "failed (\(e))" : Self.hidesExit(log.command ?? "") ? "finished" : "passed") + " " + Self.span(now - end) + " ago"
        }
        return "stopped"
    }

    private func color(_ log: BoxLog) -> Color {
        log.running == true ? Palette.accent : log.exit == 0 ? (Self.hidesExit(log.command ?? "") ? Palette.faint : Palette.success) : log.exit != nil ? Palette.danger : Palette.faint
    }

    private func line(_ log: BoxLog, _ command: String) -> some View {
        HStack(spacing: 6) {
            Image(systemName: log.running == true ? "play.fill" : "terminal").font(.ui(size: 9)).foregroundStyle(color(log))
            Text(command).font(.ui(size: 10.5, design: .monospaced)).foregroundStyle(Palette.text2).lineLimit(1).truncationMode(.middle)
            Spacer(minLength: 0)
            Text(status(log)).font(.ui(size: 10.5)).foregroundStyle(Palette.faint).lineLimit(1).fixedSize()
        }
        .help(log.text.split(separator: "\n").suffix(3).joined(separator: "\n"))
    }

    private func detail(_ log: BoxLog, _ command: String) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            line(log, command)
            ScrollViewReader { proxy in
                ScrollView {
                    Text(log.text.isEmpty ? "No output yet" : log.text)
                        .font(.ui(size: 11, design: .monospaced))
                        .foregroundStyle(log.text.isEmpty ? Palette.faint : Palette.text2)
                        .textSelection(.enabled)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(8)
                    Color.clear.frame(height: 1).id("end")
                }
                .frame(height: 220)
                .background(Palette.canvas, in: RoundedRectangle(cornerRadius: 8))
                .overlay(RoundedRectangle(cornerRadius: 8).strokeBorder(Palette.border, lineWidth: 1))
                .onChange(of: log.text) { proxy.scrollTo("end", anchor: .bottom) }
                .onAppear { proxy.scrollTo("end", anchor: .bottom) }
            }
        }
    }

    /// Whether a command's exit code is its last step's, not the build's:
    /// "gradlew check | head" exits 0 when the check failed.
    static func hidesExit(_ command: String) -> Bool {
        command.contains("$?") || command.contains("|") || command.contains(";")
    }

    static func span(_ s: Int64) -> String {
        s < 60 ? "\(max(s, 0))s" : s < 3600 ? "\(s / 60)m" : "\(s / 3600)h \(s % 3600 / 60)m"
    }
}
