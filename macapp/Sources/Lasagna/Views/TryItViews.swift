import AppKit
import SwiftUI

/// The agent's steps, to tick off or send back from.
struct TrySteps: View {
    @Environment(AppStore.self) private var store
    let work: Work
    let test: String
    /// Its machine can't be reached for the app right now.
    @State private var unreachable = false
    @State private var done: Set<Int> = []
    @State private var wrong: Int?

    var body: some View {
        let steps = TryIt.steps(test)
        VStack(alignment: .leading, spacing: 8) {
            SectionLabel(text: steps.isEmpty ? "How to try it" : "Try it: \(done.count) of \(steps.count)")
            if unreachable {
                Text("The app isn't reachable on \(work.node.nonEmpty ?? "its machine") right now. Ask its agent to start it.")
                    .font(.ui(size: 12.5)).foregroundStyle(Palette.warning).fixedSize(horizontal: false, vertical: true)
            }
            ForEach(Array((steps.isEmpty ? [test] : steps).enumerated()), id: \.offset) { i, step in
                VStack(alignment: .leading, spacing: 8) {
                    HStack(alignment: .top, spacing: 9) {
                        if !steps.isEmpty {
                            Button { if done.remove(i) == nil { done.insert(i) } } label: {
                                Image(systemName: done.contains(i) ? "checkmark.circle.fill" : "circle").font(.ui(size: 16))
                                    .foregroundStyle(done.contains(i) ? Palette.success : Palette.faint)
                            }
                            .buttonStyle(.plain)
                            .accessibilityLabel(done.contains(i) ? "Step \(i + 1) works" : "Mark step \(i + 1) as working")
                        }
                        Text(SafeURL.linkPreviews(in: step)).font(.ui(size: 13))
                            .foregroundStyle(done.contains(i) ? Palette.muted : Palette.text)
                            .fixedSize(horizontal: false, vertical: true).textSelection(.enabled)
                            .frame(maxWidth: .infinity, alignment: .leading)
                    }
                    if wrong == i {
                        SendBackField(work: work, opening: "I tried it. Step \(i + 1) isn't right (\(step.prefix(160))): ") { wrong = nil }
                    } else if !steps.isEmpty, !done.contains(i) {
                        Button("Something's off") { wrong = i }
                            .buttonStyle(.plain).font(.ui(size: 12, weight: .medium)).foregroundStyle(Palette.muted)
                            .padding(.leading, 25)
                    }
                }
                .padding(11)
                .surface(Palette.card, radius: 10)
            }
        }
        .environment(\.openURL, OpenURLAction { url in open(url); return .handled })
    }

    /// Opens a step's address in your browser, through the tunnel when the
    /// app runs on another machine.
    private func open(_ url: URL) {
        let at = work.isRemote ? store.tunnel(work, url) : url
        unreachable = at == nil
        if let at { NSWorkspace.shared.open(at) }
    }
}
