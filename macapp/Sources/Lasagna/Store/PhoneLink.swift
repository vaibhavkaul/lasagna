import Foundation

/// Open on Phone: the link a phone opens, apart from the sheet so it can be
/// tested. The daemon gives each address its sign-in link (with the token);
/// a work adds ?work=<id>, which the web UI opens.
enum PhoneLink {
    /// Where the sheet stands with the web UI.
    enum State: Equatable {
        /// Not served to other devices: the sheet offers Turn on.
        case off
        /// On, but not served (no port, no address): why.
        case broken(String)
        /// Served on these addresses, the preferred first.
        case ready([WebAddress])
    }

    static func state(_ st: WebStatus) -> State {
        guard st.enabled else { return .off }
        let list = addresses(st)
        if list.isEmpty {
            let why = (st.error ?? "").isEmpty ? "Lasagna isn't serving the web UI to other devices yet." : st.error!
            return .broken(why)
        }
        return .ready(list)
    }

    /// The addresses: the configured host first, then a VPN address (the
    /// 100.64.0.0/10 range overlay VPNs hand out, which reach this Mac from
    /// any network), then Wi-Fi (en0), then the rest as the daemon listed
    /// them.
    static func addresses(_ st: WebStatus) -> [WebAddress] {
        let all = st.addresses ?? []
        func rank(_ a: WebAddress) -> Int {
            if a.interface == "web.host" { return 0 }
            if isVPN(a.host) { return 1 }
            if a.interface == "en0" { return 2 }
            return 3
        }
        return all.enumerated().sorted { (rank($0.element), $0.offset) < (rank($1.element), $1.offset) }.map(\.element)
    }

    /// Whether host is in 100.64.0.0/10, the shared range overlay VPNs use.
    static func isVPN(_ host: String) -> Bool {
        let p = host.split(separator: ".").compactMap { Int($0) }
        return p.count == 4 && p[0] == 100 && (64...127).contains(p[1])
    }

    /// The link for an address, opening the work when one is given.
    static func url(_ a: WebAddress, work: String?) -> String {
        guard let work, !work.isEmpty else { return a.url }
        var allowed = CharacterSet.urlQueryAllowed
        allowed.remove(charactersIn: "&=+#:")
        let id = work.addingPercentEncoding(withAllowedCharacters: allowed) ?? work
        return a.url + (a.url.contains("?") ? "&" : "?") + "work=" + id
    }

    /// "Wi-Fi (en0) · 192.0.2.10" for the picker.
    static func label(_ a: WebAddress) -> String {
        switch a.interface {
        case "web.host": return "web.host · \(a.host)"
        case "en0": return "Wi-Fi (en0) · \(a.host)"
        case _ where isVPN(a.host): return "VPN (\(a.interface)) · \(a.host)"
        default: return "\(a.interface) · \(a.host)"
        }
    }
}
