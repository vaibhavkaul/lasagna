import XCTest
@testable import Lasagna

final class VoiceTests: XCTestCase {
    /// The recording goes out as the 16 kHz mono WAV the daemon passes
    /// straight to Whisper, the daemon's status reads back, and the text
    /// goes in as one line.
    func testWAVAndStatus() throws {
        let wav = VoiceRecorder.wav(Data(repeating: 1, count: 320))
        XCTAssertEqual(wav.count, 44 + 320)
        XCTAssertEqual(String(decoding: wav[0..<4], as: UTF8.self), "RIFF")
        XCTAssertEqual(String(decoding: wav[8..<16], as: UTF8.self), "WAVEfmt ")
        let rate = wav[24..<28].enumerated().reduce(0) { $0 | Int($1.element) << (8 * $1.offset) }
        XCTAssertEqual(rate, 16000)

        let json = """
        {"engine":"/opt/homebrew/bin/whisper-server","brew":true,"ffmpeg":true,"model":"large-v3-turbo-q5_0",
         "models":[{"name":"large-v3-turbo-q5_0","label":"Large v3 Turbo, compact","size":574041195,"recommended":true,"installed":true}],
         "ready":true,"setup":{"model":"large-v3-turbo","phase":"model","done":50,"total":200}}
        """
        let v = try JSON.decoder.decode(VoiceInfo.self, from: Data(json.utf8))
        XCTAssertTrue(v.isSetUp)
        XCTAssertEqual(v.ready, true)
        XCTAssertEqual(v.setup?.fraction, 0.25)
        XCTAssertEqual(Transcript(text: " Run the tests.\n Then ship it.\n", tookMs: 0).cleaned, "Run the tests. Then ship it.")
    }

    /// The hold-to-talk key: a hold records until it's let go, a quick tap
    /// does nothing, and another key while it's held calls it off.
    func testHoldTalk() {
        var h = HoldTalk()
        XCTAssertEqual(h.key(down: true), .arm(1))
        XCTAssertEqual(h.held(1), .start)
        XCTAssertEqual(h.key(down: false), .stop)

        XCTAssertEqual(h.key(down: true), .arm(2))
        XCTAssertEqual(h.key(down: false), .none) // a tap
        XCTAssertEqual(h.held(2), .none)

        XCTAssertEqual(h.key(down: true), .arm(3))
        XCTAssertEqual(h.other(), .none) // used as a modifier before the delay
        XCTAssertEqual(h.held(3), .none)
        XCTAssertEqual(h.key(down: false), .none)

        XCTAssertEqual(h.key(down: true), .arm(4))
        XCTAssertEqual(h.held(4), .start)
        XCTAssertEqual(h.other(), .cancel) // a key while recording
        XCTAssertEqual(h.key(down: false), .none)
    }
}
