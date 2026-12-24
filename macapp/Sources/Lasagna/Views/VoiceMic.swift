import SwiftUI

/// A recording for Whisper, shared by Try it and the composer's mic: hold
/// to talk, or click to start and click again to stop. The mic going down
/// asks the daemon to load the model while the person talks; the text
/// comes back through done.
@Observable
@MainActor
final class VoiceCapture {
    private(set) var recording = false
    private(set) var working = false
    /// When the recording started, for the composer's timer.
    private(set) var started = Date()
    var error: String?
    @ObservationIgnored private var recorder: VoiceRecorder?
    @ObservationIgnored private var pressedAt: Date?
    @ObservationIgnored private var stopOnRelease = false
    @ObservationIgnored private var opening = false
    /// What to do once the mic opens, when the recording was stopped or
    /// called off while it was still opening.
    @ObservationIgnored private var afterOpen: (() -> Void)?

    /// The mic went down: start recording, or, during a recording started
    /// with a click, stop when it comes up.
    func press(_ client: DaemonClient) {
        if working || pressedAt != nil { return }
        pressedAt = Date()
        if recording { stopOnRelease = true; return }
        open(client)
    }

    /// Starts recording, for the hold-to-talk key.
    func begin(_ client: DaemonClient) {
        if working || recording { return }
        open(client)
    }

    /// Stops and transcribes, for the hold-to-talk key.
    func end(_ client: DaemonClient, work: String?, done: @escaping (Transcript) -> Void) {
        if opening { afterOpen = { [weak self] in self?.stop(client, work: work, done: done) }; return }
        stop(client, work: work, done: done)
    }

    /// Drops the recording without transcribing it.
    func cancel() {
        if opening { afterOpen = { [weak self] in self?.cancel() }; return }
        _ = recorder?.stop()
        recorder = nil
        recording = false
        stopOnRelease = false
    }

    private func open(_ client: DaemonClient) {
        if opening { return }
        opening = true
        afterOpen = nil
        Task { try? await client.warmVoice() }
        Task {
            defer {
                opening = false
                let then = afterOpen
                afterOpen = nil
                then?()
            }
            guard await VoiceRecorder.allowed() else {
                error = "Lasagna can't use the microphone. Allow it in System Settings > Privacy & Security > Microphone."
                return
            }
            do {
                let r = VoiceRecorder()
                try r.start()
                recorder = r
                recording = true
                started = Date()
                error = nil
            } catch {
                self.error = error.localizedDescription
            }
        }
    }

    /// The mic came up: a hold stops; a short click keeps recording until
    /// the next one.
    func release(_ client: DaemonClient, work: String? = nil, done: @escaping (Transcript) -> Void) {
        let held = pressedAt.map { Date().timeIntervalSince($0) } ?? 0
        pressedAt = nil
        if stopOnRelease || held > 0.4 { stop(client, work: work, done: done) }
    }

    /// The keyboard shortcut: start, or stop.
    func toggle(_ client: DaemonClient, work: String? = nil, done: @escaping (Transcript) -> Void) {
        if recording {
            stop(client, work: work, done: done)
        } else {
            press(client)
            pressedAt = nil
        }
    }

    private func stop(_ client: DaemonClient, work: String?, done: @escaping (Transcript) -> Void) {
        stopOnRelease = false
        guard let r = recorder else { return }
        recorder = nil
        recording = false
        let wav = r.stop()
        working = true
        Task {
            defer { working = false }
            do {
                done(try await client.transcribe(wav, work: work))
                error = nil
            } catch {
                self.error = error.localizedDescription
            }
        }
    }
}

/// The composer's mic, once voice is set up: hold to talk, or click (or
/// ⌥⌘V) to start and again to stop. The text goes in at the cursor and is
/// never sent on its own.
struct ComposerMic: View {
    @Environment(AppStore.self) private var store
    let capture: VoiceCapture
    let work: String
    let disabled: Bool
    let insert: (String) -> Void

    var body: some View {
        HStack(spacing: 5) {
            Image(systemName: capture.recording ? "mic.fill" : "mic")
                .font(.ui(size: 13, weight: .medium))
                .foregroundStyle(capture.recording ? Color.white : Palette.muted)
                .frame(width: 28, height: 28)
                .background(capture.recording ? Color.red : Color.clear, in: Circle())
                .contentShape(Circle())
                .gesture(DragGesture(minimumDistance: 0)
                    .onChanged { _ in if !disabled { capture.press(store.client) } }
                    .onEnded { _ in capture.release(store.client, work: work, done: put) })
                .accessibilityLabel(capture.recording ? "Stop recording" : "Record")
                .accessibilityAddTraits(.isButton)
            if capture.recording {
                TimelineView(.periodic(from: capture.started, by: 1)) { ctx in
                    Text(Self.clock(ctx.date.timeIntervalSince(capture.started))).monospacedDigit()
                }
                .font(Theme.meta)
                .foregroundStyle(Color.red)
            } else if capture.working {
                ProgressView().controlSize(.small)
            }
        }
        .help("Hold to talk, or click to start and again to stop (⌥⌘V)")
        .opacity(disabled ? 0.5 : 1)
        .background {
            Button("Record") { if !disabled { capture.toggle(store.client, work: work, done: put) } }
                .keyboardShortcut("v", modifiers: [.command, .option])
                .opacity(0)
                .frame(width: 0, height: 0)
                .allowsHitTesting(false)
                .accessibilityHidden(true)
        }
    }

    private func put(_ t: Transcript) {
        let s = t.cleaned
        if !s.isEmpty { insert(s) }
    }

    static func clock(_ s: TimeInterval) -> String { String(format: "%d:%02d", Int(s) / 60, Int(s) % 60) }
}
