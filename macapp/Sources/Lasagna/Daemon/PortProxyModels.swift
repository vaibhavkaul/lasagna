import Foundation

/// The key authorizes control through the daemon only.
struct PortProxyLease: Decodable {
    let url: String
    let key: String

    var validKey: Bool {
        key.utf8.count == 48 && key.utf8.allSatisfy {
            (48...57).contains($0) || (97...102).contains($0)
        }
    }

    /// Accept only the daemon's canonical IPv4 loopback address.
    var localURL: URL? {
        guard let parsed = URL(string: url), parsed.scheme == "http",
              parsed.host == "127.0.0.1", let port = parsed.port, (1...65535).contains(port),
              url == "http://127.0.0.1:\(port)/" else { return nil }
        return parsed
    }
}

struct PortProxyStatus: Decodable {
    let active: Bool?
}

/// Only the node's observed listeners can start a forward. A named link or
/// user-supplied server URL alone cannot nominate a target.
struct PortListener: Decodable, Equatable {
    let name: String
    let url: String
    let pid: Int
    var command: String?
    var folder: String?

    /// An inferred process name from /servers must not hide a project name.
    func label(named server: WorkServer?) -> (title: String, detail: String) {
        serviceLabel(server: server, process: command ?? name, folder: folder)
    }

    var target: URL? {
        guard pid > 0, let target = SafeURL.preview(url), let port = target.port,
              url == "http://127.0.0.1:\(port)" || url == "http://[::1]:\(port)" else { return nil }
        return target
    }
}

extension WorkServer {
    var label: (title: String, detail: String) {
        serviceLabel(server: self, process: command ?? name, folder: folder)
    }
}

private func serviceLabel(server: WorkServer?, process: String, folder: String?) -> (title: String, detail: String) {
    let explicit = server?.detected == true ? nil : server?.name
    let title = explicit ?? folder ?? process
    var details: [String] = []
    if !process.isEmpty && process != title { details.append(process) }
    if let folder, folder != title, folder != process { details.append(folder) }
    return (title, details.joined(separator: " · "))
}
