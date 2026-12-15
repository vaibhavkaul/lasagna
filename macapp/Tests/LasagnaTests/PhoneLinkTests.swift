import XCTest
@testable import Lasagna

/// Open on Phone's link: Wi-Fi first, the token kept, the work deep link
/// added; and the web-off state.
final class PhoneLinkTests: XCTestCase {
    func testLinkPicksWiFiAndOpensTheWork() {
        let token = "http://192.0.2.%@:7433/?token=t0k%%2Ben"
        let st = WebStatus(enabled: true, listening: "0.0.0.0:7433", addresses: [
            WebAddress(interface: "utun4", host: "192.0.2.40", url: String(format: token, "40")),
            WebAddress(interface: "en7", host: "192.0.2.77", url: String(format: token, "77")),
            WebAddress(interface: "en0", host: "192.0.2.10", url: String(format: token, "10")),
        ])
        guard case .ready(let list) = PhoneLink.state(st) else { return XCTFail("not ready") }
        XCTAssertEqual(list.map(\.interface), ["en0", "utun4", "en7"])
        XCTAssertEqual(PhoneLink.url(list[0], work: "mini:w-92fa"), "http://192.0.2.10:7433/?token=t0k%2Ben&work=mini%3Aw-92fa")
        XCTAssertEqual(PhoneLink.url(list[0], work: nil), "http://192.0.2.10:7433/?token=t0k%2Ben")
        XCTAssertNotNil(QRCodeView.image(PhoneLink.url(list[0], work: "w-324c")))

        // A VPN address (100.64.0.0/10) reaches the Mac from any network, so
        // it comes before Wi-Fi.
        let vpn = WebStatus(enabled: true, listening: "0.0.0.0:7433", addresses: [
            WebAddress(interface: "en0", host: "192.0.2.10", url: String(format: token, "10")),
            WebAddress(interface: "utun4", host: "100.105.20.7", url: "http://100.105.20.7:7433/?token=t"),
        ])
        guard case .ready(let vlist) = PhoneLink.state(vpn) else { return XCTFail("not ready") }
        XCTAssertEqual(vlist.map(\.interface), ["utun4", "en0"])
        XCTAssertEqual(PhoneLink.label(vlist[0]), "VPN (utun4) · 100.105.20.7")

        XCTAssertEqual(PhoneLink.state(WebStatus(enabled: false)), .off)
        if case .broken = PhoneLink.state(WebStatus(enabled: true, error: "no port free")) {} else { XCTFail("on without an address") }
    }
}
