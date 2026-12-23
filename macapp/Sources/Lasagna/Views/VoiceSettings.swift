import AVFoundation
import SwiftUI

/// Settings > Voice: sets up Whisper speech-to-text on this Mac (the
/// daemon gets whisper.cpp and the model) and lets you try it.
struct VoiceSettings: View {
    @Environment(AppStore.self) private var store
    @State private var picked: String?
    @State private var error: String?

    var body: some View {
        let v = store.voice
        Form {
            Section {
                Text("Talk instead of typing. Whisper runs on this Mac, so nothing you say leaves it.")
                    .font(Theme.meta).foregroundStyle(.secondary)
                if let v {
                    LabeledContent("Status", value: v.ready ? "Ready" : "Not set up")
                    LabeledContent("Engine") {
                        if let e = v.engine {
                            Text(e).font(.system(.body, design: .monospaced)).textSelection(.enabled)
                        } else {
                            Text(v.brew == true ? "Not installed yet. Set up installs whisper.cpp with Homebrew."
                                 : "Not installed. Install whisper.cpp, then click Set up.")
                                .foregroundStyle(.secondary)
                        }
                    }
                }
            }
            if let v { model(v) }
            if let v, v.ready { Section("Try it") { VoiceTry() } }
            if let error { ErrorText(error) }
        }
        .formStyle(.grouped)
        .task {
            do { store.voice = try await store.client.voice() } catch { self.error = error.localizedDescription }
        }
    }

    @ViewBuilder private func model(_ v: VoiceInfo) -> some View {
        let chosen = picked ?? v.model ?? v.list.first?.name ?? ""
        let m = v.named(chosen)
        Section("Model") {
            Picker("Model", selection: Binding(get: { chosen }, set: { choose($0, v) })) {
                ForEach(v.list) { m in
                    Text(m.label + (m.recommended == true ? " (recommended)" : "")).tag(m.name)
                }
            }
            .disabled(v.setup != nil)
            if let m {
                LabeledContent("Size", value: byteSize(m.size) + (m.isInstalled ? " on disk" : " to download"))
            }
            if let s = v.setup {
                if s.phase == "engine" {
                    ProgressView { Text(s.line ?? "Installing whisper.cpp…").lineLimit(1) }
                } else {
                    ProgressView(value: s.fraction) {
                        Text("Downloading \(byteSize(s.done ?? 0)) of \(byteSize(s.total ?? 0))")
                    }
                }
            } else {
                HStack {
                    if v.engine == nil || m?.isInstalled != true {
                        Button("Set up") { run { try await store.client.setUpVoice(model: chosen) } }
                            .buttonStyle(.borderedProminent)
                    }
                    if let m, m.isInstalled {
                        Button("Remove") { run { try await store.client.removeVoiceModel(m.name) } }
                    }
                }
            }
            if let e = v.error { ErrorText(e) }
        }
    }

    private func choose(_ name: String, _ v: VoiceInfo) {
        picked = name
        if v.named(name)?.isInstalled == true { run { try await store.client.chooseVoiceModel(name) } }
    }

    private func run(_ f: @escaping () async throws -> VoiceInfo) {
        Task {
            do {
                store.voice = try await f()
                error = nil
            } catch {
                self.error = error.localizedDescription
            }
        }
    }
}

/// Try it: hold the button and talk, or click it to start and again to
/// stop. The recording goes to the daemon and the text comes back.
struct VoiceTry: View {
    @Environment(AppStore.self) private var store
    @State private var recorder: VoiceRecorder?
    @State private var pressedAt: Date?
    @State private var stopOnRelease = false
    @State private var working = false
    @State private var result: Transcript?
    @State private var error: String?

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 10) {
                Label(recorder != nil ? "Listening…" : working ? "Transcribing…" : "Hold to talk",
                      systemImage: recorder != nil ? "mic.fill" : "mic")
                    .padding(.horizontal, 14).padding(.vertical, 7)
                    .background(recorder != nil ? Color.red.opacity(0.85) : Color.accentColor, in: Capsule())
                    .foregroundStyle(.white)
                    .gesture(DragGesture(minimumDistance: 0)
                        .onChanged { _ in if pressedAt == nil { press() } }
                        .onEnded { _ in release() })
                    .disabled(working)
                    .accessibilityAddTraits(.isButton)
                if working { ProgressView().controlSize(.small) }
            }
            Text("Hold and talk, then let go. Or click once to start and again to stop.")
                .font(Theme.meta).foregroundStyle(.secondary)
            if let r = result {
                Text(r.text.isEmpty ? "(nothing heard)" : r.text).textSelection(.enabled)
                Text("Took \(String(format: "%.1f", Double(r.tookMs) / 1000)) s")
                    .font(Theme.meta).foregroundStyle(.secondary)
            }
            if let error { ErrorText(error) }
        }
    }

    private func press() {
        if working { return }
        pressedAt = Date()
        if recorder != nil { stopOnRelease = true; return }
        Task {
            guard await VoiceRecorder.allowed() else {
                error = "Lasagna can't use the microphone. Allow it in System Settings > Privacy & Security > Microphone."
                return
            }
            do {
                let r = VoiceRecorder()
                try r.start()
                recorder = r
                error = nil
            } catch {
                self.error = error.localizedDescription
            }
        }
    }

    private func release() {
        let held = pressedAt.map { Date().timeIntervalSince($0) } ?? 0
        pressedAt = nil
        // A short click starts a recording that the next click stops.
        if stopOnRelease || held > 0.4 { stop() }
    }

    private func stop() {
        stopOnRelease = false
        guard let r = recorder else { return }
        recorder = nil
        let wav = r.stop()
        working = true
        Task {
            defer { working = false }
            do {
                result = try await store.client.transcribe(wav)
                error = nil
            } catch {
                self.error = error.localizedDescription
            }
        }
    }
}

struct VoiceError: LocalizedError { var errorDescription: String? }

/// A byte count as Finder shows it.
private func byteSize(_ n: Int64) -> String { ByteCountFormatter.string(fromByteCount: n, countStyle: .file) }

/// Records the microphone as 16 kHz mono 16-bit WAV, what Whisper takes.
final class VoiceRecorder {
    static let format = AVAudioFormat(commonFormat: .pcmFormatInt16, sampleRate: 16000, channels: 1, interleaved: true)!

    private let engine = AVAudioEngine()
    private let lock = NSLock()
    private var pcm = Data()

    /// Asks for the microphone the first time.
    static func allowed() async -> Bool {
        switch AVCaptureDevice.authorizationStatus(for: .audio) {
        case .authorized: return true
        case .notDetermined: return await AVCaptureDevice.requestAccess(for: .audio)
        default: return false
        }
    }

    func start() throws {
        let input = engine.inputNode
        let from = input.outputFormat(forBus: 0)
        guard from.sampleRate > 0, let converter = AVAudioConverter(from: from, to: Self.format) else {
            throw VoiceError(errorDescription: "No microphone found.")
        }
        input.installTap(onBus: 0, bufferSize: 4096, format: from) { [weak self] buf, _ in
            self?.take(buf, converter)
        }
        engine.prepare()
        try engine.start()
    }

    private func take(_ buf: AVAudioPCMBuffer, _ converter: AVAudioConverter) {
        let room = AVAudioFrameCount(Double(buf.frameLength) * Self.format.sampleRate / buf.format.sampleRate) + 32
        guard let out = AVAudioPCMBuffer(pcmFormat: Self.format, frameCapacity: room) else { return }
        var given = false
        var err: NSError?
        converter.convert(to: out, error: &err) { _, status in
            if given { status.pointee = .noDataNow; return nil }
            given = true
            status.pointee = .haveData
            return buf
        }
        guard err == nil, let p = out.int16ChannelData else { return }
        lock.lock()
        pcm.append(Data(bytes: p[0], count: Int(out.frameLength) * 2))
        lock.unlock()
    }

    /// Stops and returns the recording.
    func stop() -> Data {
        engine.inputNode.removeTap(onBus: 0)
        engine.stop()
        lock.lock()
        defer { lock.unlock() }
        return Self.wav(pcm)
    }

    /// 16 kHz mono 16-bit samples as a WAV file.
    static func wav(_ pcm: Data) -> Data {
        var d = Data()
        func put(_ s: String) { d.append(contentsOf: Array(s.utf8)) }
        func u32(_ v: UInt32) { withUnsafeBytes(of: v.littleEndian) { d.append(contentsOf: $0) } }
        func u16(_ v: UInt16) { withUnsafeBytes(of: v.littleEndian) { d.append(contentsOf: $0) } }
        put("RIFF"); u32(UInt32(36 + pcm.count)); put("WAVE")
        put("fmt "); u32(16); u16(1); u16(1); u32(16000); u32(32000); u16(2); u16(16)
        put("data"); u32(UInt32(pcm.count))
        d.append(pcm)
        return d
    }
}
