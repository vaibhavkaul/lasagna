import AppKit
import SwiftUI
import WebKit

/// Only the native client receives the capability. It never goes in a link,
/// the work transcript, the user's regular browser, or a request to the node.
struct LivePreview: Decodable {
    let url: URL
    let key: String
    let live: Bool

    func allows(_ target: URL?) -> Bool {
        guard let target, let port = url.port, (1024...65535).contains(port),
              url.scheme == "http", url.host == "127.0.0.1", url.user == nil, url.password == nil,
              target.scheme == url.scheme, target.host == url.host, target.port == port,
              target.user == nil, target.password == nil else { return false }
        return true
    }

    func cookie() throws -> HTTPCookie {
        guard live, allows(url), url.query == nil, url.fragment == nil, key.utf8.count == 48,
              key.utf8.allSatisfy({ (48...57).contains($0) || (97...102).contains($0) }),
              let cookie = HTTPCookie.cookies(withResponseHeaderFields: [
                "Set-Cookie": "lasagna_live=\(key); Path=/; HttpOnly; SameSite=Strict"
              ], for: url).first, cookie.isHTTPOnly else { throw URLError(.cannotParseResponse) }
        return cookie
    }

    func monitorOrRevoke(watch: Bool) async {
        guard let cookie = try? cookie(), let root = URL(string: "/", relativeTo: url)?.absoluteURL else { return }
        var request = URLRequest(url: root, timeoutInterval: watch ? 920 : 2)
        request.httpMethod = watch ? "HEAD" : "DELETE"
        if watch { request.setValue(key, forHTTPHeaderField: "X-Lasagna-Watch") }
        request.httpShouldHandleCookies = false
        request.setValue("\(cookie.name)=\(cookie.value)", forHTTPHeaderField: "Cookie")
        let session = URLSession(configuration: .ephemeral)
        defer { session.invalidateAndCancel() }
        _ = try? await session.data(for: request)
    }
}

extension DaemonClient {
    func livePreview(_ id: String, url: URL) async throws -> LivePreview {
        struct Request: Encodable { let url: URL; let live: Bool }
        let result: LivePreview = try await call("POST", work(id) + "/preview", Request(url: url, live: true))
        _ = try result.cookie()
        return result
    }
}

/// Only a user gesture in the visible inspector starts a preview. Switching
/// away tears it down, so reopening the pane never silently runs scripts.
struct LiveAppPane: View {
    @Environment(AppStore.self) private var store
    let work: Work
    let target: URL
    let back: () -> Void
    @State private var browser: RemoteAppPreview?
    @State private var launch: UUID?
    @State private var error: String?
    @State private var phone = false

    private var available: Bool {
        !work.isOffline && ![Status.ended, Status.completed, Status.queued].contains(work.status)
    }

    var body: some View {
        VStack(spacing: 0) {
            HStack(spacing: Theme.small) {
                IconButton(symbol: "chevron.left", help: "Back to artifacts", action: back)
                VStack(alignment: .leading, spacing: 2) {
                    Label(work.node.nonEmpty ?? "Remote app", systemImage: "lock.fill").font(Theme.title)
                    Text(target.absoluteString).font(Theme.meta).foregroundStyle(Palette.muted)
                }.lineLimit(1).truncationMode(.middle)
                Spacer()
                if let web = browser?.web {
                    IconButton(symbol: "arrow.clockwise", help: "Reload preview") { web.reload() }
                    IconButton(symbol: phone ? "desktopcomputer" : "iphone", help: phone ? "Desktop width" : "Phone width") { phone.toggle() }
                    IconButton(symbol: "stop.fill", help: "Stop preview") { stop() }
                }
            }.padding(Theme.medium)
            Divider()
            ZStack {
                if let web = browser?.web {
                    LiveSurface(web: web).frame(maxWidth: phone ? 390 : .infinity)
                    if browser?.ready == false { ProgressView().controlSize(.small) }
                } else if launch != nil && browser == nil {
                    ProgressView("Connecting…").controlSize(.small)
                } else {
                    VStack(spacing: Theme.medium) {
                        Image(systemName: "globe").font(.largeTitle).foregroundStyle(Palette.muted)
                        Text("Private app preview").font(Theme.title)
                        Text(available ? (error ?? browser?.problem ?? "This app runs JavaScript. Only preview projects you trust. The remote server can receive what you enter.") : "The remote task must be online and running.")
                            .font(Theme.meta).foregroundStyle(Palette.muted).multilineTextAlignment(.center)
                        Button("Start Preview") { stop(); launch = UUID() }
                            .buttonStyle(LasagnaButton(kind: .primary)).disabled(!available)
                        Text("Closes after 15 minutes").font(Theme.meta).foregroundStyle(Palette.muted)
                    }.frame(maxWidth: 340).padding(Theme.medium)
                }
            }.frame(maxWidth: .infinity, maxHeight: .infinity)
        }
        .task(id: launch) {
            guard let token = launch, available else { return }
            var pending: RemoteAppPreview?
            do {
                let live = try await store.client.livePreview(work.id, url: target)
                let view = RemoteAppPreview(live)
                pending = view
                try Task.checkCancellation()
                try await view.show()
                guard !Task.isCancelled, token == launch, available else { view.close(); return }
                browser = view
            } catch {
                pending?.close()
                if !Task.isCancelled && token == launch {
                    self.error = "Couldn’t open this preview. " + error.localizedDescription
                    launch = nil
                }
            }
        }
        .onChange(of: available) { if !available { stop() } }
        .onDisappear { stop() }
    }

    private func stop() {
        browser?.close()
        browser = nil
        launch = nil
        error = nil
    }
}

private struct LiveSurface: NSViewRepresentable {
    let web: WKWebView
    func makeNSView(context: Context) -> WKWebView { web }
    func updateNSView(_ view: WKWebView, context: Context) {}
}

/// A separate website data store per preview. No agent controls or native
/// message handlers are installed in this browser.
@MainActor @Observable
final class RemoteAppPreview: NSObject, WKNavigationDelegate, WKUIDelegate {
    private let preview: LivePreview
    private let deadline: ContinuousClock.Instant
    private(set) var web: WKWebView?
    private(set) var ready = false
    private(set) var problem: String?
    @ObservationIgnored private var monitor: Task<Void, Never>?
    @ObservationIgnored private var expiry: Task<Void, Never>?
    @ObservationIgnored private var closed = false

    init(_ preview: LivePreview, deadline: ContinuousClock.Instant = .now + .seconds(15 * 60)) {
        self.preview = preview
        self.deadline = deadline
    }

    func show() async throws {
        guard !closed, .now < deadline else { throw URLError(.timedOut) }
        let cookie = try preview.cookie()
        guard let port = preview.url.port, let store = WKContentRuleListStore.default() else { throw URLError(.cannotLoadFromNetwork) }
        let config = PreviewWebView.isolatedConfiguration()
        let identifier = "lasagna-live-\(UUID().uuidString)"
        let json = """
        [
          {"trigger":{"url-filter":".*"},"action":{"type":"block"}},
          {"trigger":{"url-filter":"^http://127[.]0[.]0[.]1:\(port)/"},"action":{"type":"ignore-previous-rules"}},
          {"trigger":{"url-filter":"^ws://127[.]0[.]0[.]1:\(port)/"},"action":{"type":"ignore-previous-rules"}},
          {"trigger":{"url-filter":"^data:"},"action":{"type":"ignore-previous-rules"}}
        ]
        """
        guard let rules = try await store.compileContentRuleList(forIdentifier: identifier, encodedContentRuleList: json)
        else { throw URLError(.cannotLoadFromNetwork) }
        config.userContentController.add(rules)
        try? await store.removeContentRuleList(forIdentifier: identifier)
        await config.websiteDataStore.httpCookieStore.setCookie(cookie)
        guard !closed, .now < deadline else { throw URLError(.timedOut) }
        let view = PreviewWebView(frame: .zero, configuration: config)
        view.allowsLinkPreview = false
        view.uiDelegate = self
        view.navigationDelegate = self
        web = view
        // ContinuousClock counts Mac sleep even if the daemon watch is stalled.
        expiry = Task { [weak self, deadline] in
            do { try await Task.sleep(until: deadline, clock: .continuous) }
            catch { return }
            self?.ended()
        }
        monitor = Task { [weak self, preview] in
            await preview.monitorOrRevoke(watch: true)
            if !Task.isCancelled { self?.ended() }
        }
        view.load(URLRequest(url: preview.url))
    }

    func close() {
        guard !closed else { return }
        closed = true
        expiry?.cancel()
        monitor?.cancel()
        web?.stopLoading()
        web?.uiDelegate = nil
        web?.navigationDelegate = nil
        web = nil
        Task { [preview] in await preview.monitorOrRevoke(watch: false) }
    }

    private func ended() {
        problem = "Preview ended. Check that the remote server is still running."
        close()
    }

    func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) {
        if webView === web { ready = true }
    }

    func webView(_ webView: WKWebView, decidePolicyFor action: WKNavigationAction) async -> WKNavigationActionPolicy {
        guard webView === web, action.targetFrame?.isMainFrame == true, !action.shouldPerformDownload,
              action.request.httpMethod == "GET", preview.allows(action.request.url) else { return .cancel }
        return .allow
    }

    func webView(_ webView: WKWebView, decidePolicyFor response: WKNavigationResponse) async -> WKNavigationResponsePolicy {
        guard webView === web, response.isForMainFrame, preview.allows(response.response.url),
              let http = response.response as? HTTPURLResponse, http.statusCode == 200,
              ["text/html", "text/plain"].contains(http.mimeType ?? ""),
              http.value(forHTTPHeaderField: "Content-Security-Policy") != nil else {
            ended()
            return .cancel
        }
        return .allow
    }

    func webView(_ webView: WKWebView, didFailProvisionalNavigation navigation: WKNavigation!, withError error: Error) {
        if (error as NSError).code != NSURLErrorCancelled { ended() }
    }
    func webViewWebContentProcessDidTerminate(_ webView: WKWebView) { ended() }
    func webView(_ webView: WKWebView, runOpenPanelWith parameters: WKOpenPanelParameters,
                 initiatedByFrame frame: WKFrameInfo, completionHandler: @escaping ([URL]?) -> Void) { completionHandler(nil) }
    func webView(_ webView: WKWebView, decideMediaCapturePermissionsFor origin: WKSecurityOrigin,
                 initiatedBy frame: WKFrameInfo, type: WKMediaCaptureType) async -> WKPermissionDecision { .deny }
}
