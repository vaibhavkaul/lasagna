import Foundation

/// The machine's speech-to-text (GET /voice and the "voice" event):
/// whisper.cpp's whisper-server and a Whisper model, kept by the daemon.
struct VoiceInfo: Codable, Hashable {
    /// whisper-server's path; nil when it isn't installed.
    var engine: String?
    var brew: Bool?
    var ffmpeg: Bool?
    var models: [VoiceModel]?
    /// The chosen model's name.
    var model: String?
    /// whisper-server is running with the model loaded.
    var ready: Bool?
    /// The setup running now, if any.
    var setup: VoiceSetup?
    /// Why the last setup or transcription failed.
    var error: String?

    var list: [VoiceModel] { models ?? [] }
    func named(_ name: String?) -> VoiceModel? { list.first { $0.name == name } }
    /// Set up: the engine is here and the chosen model is on disk.
    var isSetUp: Bool { engine != nil && named(model)?.isInstalled == true }
}

struct VoiceModel: Codable, Hashable, Identifiable {
    var name: String
    var label: String
    var size: Int64
    var recommended: Bool?
    var installed: Bool?

    var id: String { name }
    var isInstalled: Bool { installed ?? false }
}

/// A setup's progress: installing the engine, then downloading the model.
struct VoiceSetup: Codable, Hashable {
    var model: String
    var phase: String
    var line: String?
    var done: Int64?
    var total: Int64?

    var fraction: Double { Double(done ?? 0) / Double(max(total ?? 0, 1)) }
}

/// POST /voice/transcribe's answer.
struct Transcript: Codable, Hashable {
    var text: String
    var tookMs: Int64

    /// The text as one line: Whisper puts a newline between sentences.
    var cleaned: String {
        text.split(whereSeparator: \.isNewline)
            .map { $0.trimmingCharacters(in: .whitespaces) }
            .filter { !$0.isEmpty }
            .joined(separator: " ")
    }
}

extension DaemonClient {
    func voice() async throws -> VoiceInfo { try await get("/voice") }
    func setUpVoice(model: String) async throws -> VoiceInfo { try await call("POST", "/voice/setup", ["model": model]) }
    func chooseVoiceModel(_ model: String) async throws -> VoiceInfo { try await call("PUT", "/voice/model", ["model": model]) }
    func removeVoiceModel(_ model: String) async throws -> VoiceInfo {
        try JSON.decoder.decode(VoiceInfo.self, from: try await send(request("DELETE", "/voice/models/" + Self.escape(model))))
    }
    /// A mic opened: the daemon loads the model while the person talks.
    func warmVoice() async throws { _ = try await send(request("POST", "/voice/warm", body: Data("{}".utf8))) }
    /// Turns 16 kHz mono WAV into text; work, when given, lends Whisper
    /// its words (its title, repos, branches and area).
    func transcribe(_ wav: Data, work: String? = nil) async throws -> Transcript {
        var req = request("POST", "/voice/transcribe", query: work.map { [URLQueryItem(name: "work", value: $0)] } ?? [],
                          body: wav, contentType: "audio/wav")
        // The first one loads the model.
        req.timeoutInterval = 180
        return try JSON.decoder.decode(Transcript.self, from: try await send(req))
    }
}
