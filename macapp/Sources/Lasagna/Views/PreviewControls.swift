import AppKit
import SwiftUI

/// The app owns the approval surface, outside the untrusted document.
/// Stop invalidates in-flight decisions before the target accepts user input.
struct PreviewControls: View {
    @Environment(AppStore.self) private var store
    let work: Work
    let kind: String
    let name: String
    let target: String
    let control: PreviewControl
    let perform: @MainActor (PreviewStep) async throws -> PreviewResult
    @State private var confirming = false
    @State private var expanded = false

    private var agent: String {
        switch work.agentID {
        case "codex": "Codex"
        case "muse": "Muse"
        default: "Claude Code"
        }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            if control.active {
                HStack {
                    Label("\(agent) · This Mac", systemImage: "hand.raised")
                        .font(Theme.meta).foregroundStyle(Palette.warning)
                    Spacer(minLength: 0)
                    Button("Take over") { control.stop("You have control.") }
                        .buttonStyle(LasagnaButton())
                    Button("Stop") { control.stop() }
                        .keyboardShortcut(".", modifiers: [.command, .shift])
                        .buttonStyle(LasagnaButton(kind: .danger))
                        .help("Stop agent control (⇧⌘.)")
                }
                if let step = control.pending {
                    Text(step.description).font(.ui(size: 13, weight: .semibold))
                    if let text = step.text {
                        ScrollView { Text(verbatim: text).textSelection(.enabled).frame(maxWidth: .infinity, alignment: .leading) }
                            .frame(maxHeight: 72).font(Theme.mono)
                    }
                    HStack {
                        Button("Deny") { answer(step, allow: false) }.buttonStyle(LasagnaButton())
                        Button(step.action == "observe" ? "Share once" : "Allow once") { answer(step, allow: true) }
                            .buttonStyle(LasagnaButton(kind: .primary))
                    }
                    .id(step.id)
                } else {
                    Text(control.busy ? "Checking request…" : "Waiting for a request · Each step needs your approval")
                        .font(Theme.meta).foregroundStyle(Palette.muted)
                }
            } else if confirming {
                Text("Allow \(agent) to request control of \(name) on this Mac for up to 5 minutes?")
                    .font(.ui(size: 13, weight: .semibold))
                Text("Review each action before it runs. Sharing a view sends its visible content to the agent and its provider. Avoid sensitive data. Take over or press ⇧⌘. to stop.")
                    .foregroundStyle(Palette.muted).font(Theme.meta)
                HStack {
                    Button("Cancel") { confirming = false }.buttonStyle(LasagnaButton())
                    Button("Allow requests") {
                        confirming = false
                        control.start(store.client, work: work, target: target, kind: kind)
                    }.buttonStyle(LasagnaButton(kind: .primary)).disabled(!work.canControlPreview)
                }
            } else {
                if work.canControlPreview {
                    Button(kind == "browser" ? "Allow browser control…" : "Allow window control…") {
                        confirming = true
                    }.buttonStyle(LasagnaButton())
                }
                if let notice = control.notice { Text(notice).font(Theme.meta).foregroundStyle(Palette.muted) }
            }
            if !control.log.isEmpty {
                DisclosureGroup("Recent actions", isExpanded: $expanded) {
                    ScrollView {
                        VStack(alignment: .leading, spacing: 4) {
                            ForEach(Array(control.log.enumerated()), id: \.offset) { Text($0.element) }
                        }.frame(maxWidth: .infinity, alignment: .leading)
                    }.frame(maxHeight: 90)
                }.font(Theme.meta).foregroundStyle(Palette.muted)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .fixedSize(horizontal: false, vertical: true)
        .onChange(of: work.agentSessionId) { revoke() }
        .onChange(of: work.canControlPreview) { if !work.canControlPreview { revoke() } }
        .onChange(of: target) { revoke() }
        .onDisappear { revoke() }
        .onReceive(NSWorkspace.shared.notificationCenter.publisher(for: NSWorkspace.willSleepNotification)) { _ in revoke() }
        .onReceive(NSWorkspace.shared.notificationCenter.publisher(for: NSWorkspace.sessionDidResignActiveNotification)) { _ in revoke() }
        .onReceive(DistributedNotificationCenter.default().publisher(for: .init("com.apple.screenIsLocked"))) { _ in revoke() }
        .task(id: control.active) {
            while control.active && !Task.isCancelled {
                control.checkLifetime()
                try? await Task.sleep(for: .milliseconds(500))
            }
        }
    }

    private func revoke() {
        confirming = false
        control.stop()
    }

    private func answer(_ step: PreviewStep, allow: Bool) {
        Task { await control.decide(step, allow: allow, perform: perform) }
    }
}
