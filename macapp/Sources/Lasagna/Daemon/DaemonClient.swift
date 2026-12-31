import Foundation

/// Where the daemon is: its state folder ($LASAGNA_HOME or ~/.lasagna), and
/// the address and token the daemon wrote there.
struct DaemonConfig {
    var home: URL
    var addr: String
    var token: String

    static func homeURL(env: [String: String] = ProcessInfo.processInfo.environment) -> URL {
        if let h = env["LASAGNA_HOME"], !h.isEmpty { return URL(fileURLWithPath: h) }
        return FileManager.default.homeDirectoryForCurrentUser.appendingPathComponent(".lasagna")
    }

    static let defaultAddr = "127.0.0.1:7433"

    /// Reads ~/.lasagna/addr and ~/.lasagna/token. The address falls back
    /// to $LASAGNA_ADDR, then the default port; one that isn't a usable
    /// host and port is skipped.
    static func load(env: [String: String] = ProcessInfo.processInfo.environment) -> DaemonConfig {
        let home = homeURL(env: env)
        func read(_ name: String) -> String? {
            guard let s = try? String(contentsOf: home.appendingPathComponent(name), encoding: .utf8) else { return nil }
            let t = s.trimmingCharacters(in: .whitespacesAndNewlines)
            return t.isEmpty ? nil : t
        }
        let addr = [read("addr"), env["LASAGNA_ADDR"]].compactMap { $0 }.first(where: usable) ?? defaultAddr
        return DaemonConfig(home: home, addr: addr, token: read("token") ?? "")
    }

    /// Whether an address is a bare host and optional port that the
    /// client's URLs can be built on.
    static func usable(_ addr: String) -> Bool {
        guard let c = URLComponents(string: "http://" + addr), let host = c.host, !host.isEmpty,
              c.path.isEmpty, c.query == nil, c.fragment == nil, c.user == nil, c.url != nil else { return false }
        return c.port.map { (1...65535).contains($0) } ?? true
    }

    var lastJiraSpace: String {
        let s = try? String(contentsOf: home.appendingPathComponent("last-jira-space"), encoding: .utf8)
        return s?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
    }
}

enum DaemonError: LocalizedError, Equatable {
    /// Nothing answers at the address: the daemon isn't running.
    case unreachable(String)
    /// The daemon answered with an error.
    case http(Int, String)

    var errorDescription: String? {
        switch self {
        case .unreachable(let why): return "Lasagna isn't running (\(why))"
        case .http(_, let msg): return msg
        }
    }

    var status: Int? {
        if case .http(let s, _) = self { return s }
        return nil
    }
}

enum NativeSendReceipt {
    case sent
    case queued(String)
    case terminal
}

struct NativeOutboxStatus: Decodable {
    enum State: String, Decodable {
        case queued, sent, failed, cancelled
    }

    var state: State
    var error: String?

    /// Older daemons can store an uncertain delivery under "failed".
    /// Offer a resend only for a failure known to precede submission.
    var failureAllowsRetry: Bool {
        guard state == .failed, let error else { return false }
        return error.hasSuffix("This message was not sent.")
    }
}

/// The daemon's HTTP API, with async/await.
final class DaemonClient: @unchecked Sendable {
    let config: DaemonConfig
    let session: URLSession

    init(config: DaemonConfig = .load(), session: URLSession = .shared) {
        self.config = config
        self.session = session
    }

    var base: URL {
        URL(string: "http://\(config.addr)") ?? URL(string: "http://\(DaemonConfig.defaultAddr)")!
    }

    static func escape(_ id: String) -> String {
        id.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed.subtracting(CharacterSet(charactersIn: "/"))) ?? id
    }

    func request(_ method: String, _ path: String, query: [URLQueryItem] = [], body: Data? = nil,
                 contentType: String = "application/json") -> URLRequest {
        var comps = URLComponents(url: base.appendingPathComponent(""), resolvingAgainstBaseURL: false)!
        comps.percentEncodedPath = path
        if !query.isEmpty { comps.queryItems = query }
        var req = URLRequest(url: comps.url!)
        req.httpMethod = method
        req.setValue("Bearer \(config.token)", forHTTPHeaderField: "Authorization")
        if body != nil { req.setValue(contentType, forHTTPHeaderField: "Content-Type") }
        req.httpBody = body
        req.timeoutInterval = 30
        return req
    }

    /// Sends a request and returns the body of a 2xx answer.
    func send(_ req: URLRequest) async throws -> Data {
        try await sendResponse(req).data
    }

    private func sendResponse(_ req: URLRequest) async throws -> (data: Data, status: Int, mimeType: String?) {
        let data: Data
        let resp: URLResponse
        do {
            (data, resp) = try await session.data(for: req)
        } catch let e as URLError where [.cannotConnectToHost, .networkConnectionLost, .cannotFindHost, .timedOut, .notConnectedToInternet].contains(e.code) {
            throw DaemonError.unreachable(e.localizedDescription)
        }
        let status = (resp as? HTTPURLResponse)?.statusCode ?? 0
        guard (200..<300).contains(status) else {
            let msg = String(data: data, encoding: .utf8)?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
            throw DaemonError.http(status, msg.isEmpty ? HTTPURLResponse.localizedString(forStatusCode: status) : msg)
        }
        return (data, status, resp.mimeType)
    }

    func get<T: Decodable>(_ path: String, query: [URLQueryItem] = []) async throws -> T {
        try JSON.decoder.decode(T.self, from: try await send(request("GET", path, query: query)))
    }

    func call<T: Decodable>(_ method: String, _ path: String, _ body: some Encodable) async throws -> T {
        let data = try await send(request(method, path, body: try JSON.encoder.encode(body)))
        return try JSON.decoder.decode(T.self, from: data)
    }

    func callNoResult(_ method: String, _ path: String, _ body: (some Encodable)?) async throws {
        _ = try await send(request(method, path, body: try body.map { try JSON.encoder.encode($0) }))
    }

    func work(_ id: String) -> String { "/works/" + Self.escape(id) }

    // MARK: works

    func health() async throws { _ = try await send(request("GET", "/health")) }
    func works() async throws -> [Work] { try await get("/works") }
    func completed() async throws -> [Work] { try await get("/works", query: [URLQueryItem(name: "status", value: "completed")]) }
    func getWork(_ id: String) async throws -> Work { try await get(work(id)) }
    func nodes() async throws -> [Node] { (try await get("/nodes") as [Node]?) ?? [] }
    func machines() async throws -> [Machine] { (try await get("/machines") as [Machine]?) ?? [] }

    func providers() async throws -> [Provider] { try await get("/providers") }
    /// Saves a provider's key after the daemon checks it. The key is sent
    /// once, over the local authenticated API, and never comes back.
    func setProviderKey(_ name: String, key: String) async throws -> Provider {
        try await call("POST", "/providers/" + name, ["key": key])
    }
    func removeProviderKey(_ name: String) async throws -> Provider {
        try await JSON.decoder.decode(Provider.self, from: send(request("DELETE", "/providers/" + name)))
    }
    func repos() async throws -> [RepoName] { try await get("/repos") }
    func scan(repos: [String]) async throws -> ScanResult {
        try await get("/machines/scan", query: [URLQueryItem(name: "repos", value: repos.joined(separator: ","))])
    }
    func newMachine(_ req: NewMachineRequest) async throws -> CloudBox { try await call("POST", "/machines/new", req) }
    /// A pasta name no machine has yet ("crispy-rigatoni").
    func machineName() async throws -> String {
        struct N: Decodable { var name: String }
        let n: N = try await get("/machines/name")
        return n.name
    }
    /// start, stop or delete a cloud machine.
    func cloudMachine(_ box: CloudBox, _ action: String) async throws {
        let path = "/machines/cloud/\(box.provider)/\(box.id)"
        if action == "delete" {
            _ = try await send(request("DELETE", path))
        } else {
            _ = try await send(request("POST", path + "/" + action))
        }
    }

    /// A new box of this size takes the old one's place, in the background.
    func resize(_ box: CloudBox, vcpu: Int, memoryGib: Int) async throws {
        try await callNoResult("POST", "/machines/cloud/\(box.provider)/\(box.id)/resize", ResizeRequest(vcpu: vcpu, memoryGib: memoryGib))
    }
    func boxCommands() async throws -> BoxCommands { try await get("/build-box/commands") }
    func setBoxCommands(off: [String], extra: [String], everyTask: Bool? = nil) async throws -> BoxCommands {
        try await call("POST", "/build-box/commands", SetBoxCommands(off: off, extra: extra, everyTask: everyTask))
    }
    func updateNode(_ idOrName: String) async throws -> Node {
        try await call("POST", "/nodes/" + Self.escape(idOrName) + "/update", [String: String]())
    }
    func updateNodes() async throws -> [Node] {
        (try await call("POST", "/nodes/update-all", [String: String]()) as [Node]?) ?? []
    }
    /// Moves a work; with replace, branches there with unpushed commits
    /// are replaced, and the backups kept of them come back with the work.
    func move(_ id: String, to machine: String, replace: Bool = false) async throws -> (Work, [BranchBackup]) {
        struct Req: Encodable { var machine: String; var replace: Bool }
        struct Backups: Decodable { var backups: [BranchBackup]? }
        let data = try await send(request("POST", work(id) + "/move", body: try JSON.encoder.encode(Req(machine: machine, replace: replace))))
        return (try JSON.decoder.decode(Work.self, from: data), (try? JSON.decoder.decode(Backups.self, from: data))?.backups ?? [])
    }
    /// What would stop the move, before anything happens.
    func moveCheck(_ id: String, to machine: String) async throws -> MoveCheck {
        try await call("POST", work(id) + "/move/check", ["machine": machine])
    }

    func create(_ req: CreateWork) async throws -> Work {
        var r = request("POST", "/works", body: try JSON.encoder.encode(req))
        // A sleeping cloud machine wakes first, which can take a minute.
        if req.node?.isEmpty == false { r.timeoutInterval = 330 }
        return try JSON.decoder.decode(Work.self, from: try await send(r))
    }
    func start(_ id: String) async throws -> Work { try await call("POST", work(id) + "/start", [String: String]()) }
    func resume(_ id: String, fresh: Bool) async throws -> Work {
        let query = fresh ? [URLQueryItem(name: "fresh", value: "1")] : []
        let body = try JSON.encoder.encode([String: String]())
        let data = try await send(request("POST", work(id) + "/resume", query: query, body: body))
        return try JSON.decoder.decode(Work.self, from: data)
    }
    func setSummary(_ id: String, _ summary: String) async throws -> Work {
        try await call("PATCH", work(id), ["summary": summary])
    }

    func setAgentName(_ id: String, _ name: String) async throws -> Work {
        try await call("PUT", work(id) + "/agent-name", ["name": name])
    }

    func addLink(_ id: String, url: String, title: String) async throws -> Work {
        try await call("POST", work(id) + "/links", ["url": url, "title": title])
    }

    func renameLink(_ id: String, n: Int, title: String) async throws -> Work {
        try await call("PATCH", work(id) + "/links/\(n)", ["title": title])
    }

    func servers(_ id: String) async throws -> [WorkServer] {
        let query = id.contains(":") ? [] : [URLQueryItem(name: "details", value: "1")]
        return (try await get(work(id) + "/servers", query: query) as [WorkServer]?) ?? []
    }

    func removeServer(_ id: String, key: String) async throws -> [WorkServer] {
        let req = request("DELETE", work(id) + "/servers", query: [URLQueryItem(name: "key", value: key)])
        let remaining = try JSON.decoder.decode([WorkServer].self, from: try await send(req))
        guard !id.contains(":") else { return remaining }
        // A detected service may remain after its registered name is removed.
        return (try? await servers(id)) ?? remaining
    }

    func deleteLink(_ id: String, n: Int) async throws -> Work {
        try JSON.decoder.decode(Work.self, from: try await send(request("DELETE", work(id) + "/links/\(n)")))
    }

    /// Takes a PR off a work, linked or found from its branch. The address
    /// goes in the query, as every daemon reads it.
    func unlinkPR(_ id: String, url: String) async throws -> Work {
        let data = try await send(request("DELETE", work(id) + "/linked-prs", query: [URLQueryItem(name: "url", value: url)]))
        return try JSON.decoder.decode(Work.self, from: data)
    }

    func commands(_ id: String) async throws -> [SlashCommand] { try await get(work(id) + "/commands") }
    /// What a work's output folder holds, for Complete to list.
    func outputFiles(_ id: String) async throws -> [OutputFile] { (try await get(work(id) + "/output/files") as [OutputFile]?) ?? [] }
    func unsaved(_ id: String) async throws -> [Unsaved] { (try await get(work(id) + "/unsaved") as [Unsaved]?) ?? [] }

    /// Completes a work. A work holding unsaved work is refused with 409
    /// unless discard.
    func complete(_ id: String, discard: Bool, trash: [String] = []) async throws -> Work {
        struct Body: Encodable { var discard: Bool; var trash: [String] }
        return try await call("POST", work(id) + "/complete", Body(discard: discard, trash: trash))
    }

    func decide(_ approvalID: String, approve: Bool) async throws {
        try await callNoResult("POST", "/approvals/" + Self.escape(approvalID), ["approve": approve])
    }

    /// Stops an approved move that waits for the work's agent to finish
    /// its turn.
    func cancelMove(_ id: String) async throws {
        try await callNoResult("POST", work(id) + "/move/cancel", [String: String]())
    }

    /// Types text into the work's agent as one paste, then Enter. A work on
    /// a sleeping Lasagna machine wakes it first, and the message waits for
    /// its agent's prompt, so this may take a few minutes.
    @discardableResult
    func sendText(_ id: String, _ text: String, agentSessionId: String? = nil) async throws -> NativeSendReceipt {
        struct Send: Encodable {
            var text: String
            var enter: Bool
            var nativeChat: Bool?
            var agentSessionId: String?
            var queueIfBusy: Bool?
        }
        let canQueue = agentSessionId.nonEmpty != nil && !SlashMenu.isSlashCommand(text)
        let body = Send(text: text, enter: true, nativeChat: agentSessionId.map { _ in true },
                        agentSessionId: agentSessionId, queueIfBusy: canQueue ? true : nil)
        var req = request("POST", work(id) + "/send", body: try JSON.encoder.encode(body))
        req.timeoutInterval = 330
        let response = try await sendResponse(req)
        if response.status == 202, agentSessionId != nil {
            struct Queued: Decodable { var queued: String }
            let receipt = try JSON.decoder.decode(Queued.self, from: response.data)
            guard !receipt.queued.isEmpty else { throw URLError(.cannotParseResponse) }
            return .queued(receipt.queued)
        }
        if response.status == 200, agentSessionId != nil {
            struct Terminal: Decodable { var terminal: Bool }
            let receipt = try JSON.decoder.decode(Terminal.self, from: response.data)
            if receipt.terminal { return .terminal }
        }
        return .sent
    }

    func nativeOutbox(_ id: String, message: String, cancel: Bool = false) async throws -> NativeOutboxStatus {
        let path = work(id) + "/outbox/" + Self.escape(message)
        var req = request(cancel ? "DELETE" : "GET", path)
        req.cachePolicy = .reloadIgnoringLocalCacheData
        return try JSON.decoder.decode(NativeOutboxStatus.self, from: await send(req))
    }

    func nativeOutbox(_ id: String) async throws -> NativeOutboxPage {
        var req = request("GET", work(id) + "/outbox")
        req.cachePolicy = .reloadIgnoringLocalCacheData
        return try JSON.decoder.decode(NativeOutboxPage.self, from: await send(req))
    }

    func keys(_ id: String, _ keys: [String]) async throws {
        try await callNoResult("POST", work(id) + "/keys", ["keys": keys])
    }

    /// Has Claude take its queued messages now, as ctrl+x ctrl+s does.
    func sendNow(_ id: String) async throws {
        try await callNoResult("POST", work(id) + "/send-now", [String: String]())
    }

    func attachmentImage(_ id: String, file: Attachment) async throws -> Data {
        guard file.n > 0 else { throw URLError(.badURL) }
        let req = request("GET", work(id) + "/attachments/" + String(file.n))
        let response = try await sendResponse(req)
        guard response.status == 200, response.data.count <= Attachments.maxBytes,
              ["image/png", "image/jpeg", "image/gif", "image/webp"].contains(response.mimeType ?? "")
        else { throw URLError(.cannotDecodeContentData) }
        return response.data
    }

    func attach(_ id: String, name: String, data: Data, draft: Bool = false) async throws -> Attachment {
        var query = [URLQueryItem(name: "name", value: name)]
        if draft { query.append(URLQueryItem(name: "draft", value: "1")) }
        let req = request("POST", work(id) + "/attachments", query: query,
                          body: data, contentType: "application/octet-stream")
        return try JSON.decoder.decode(Attachment.self, from: try await send(req))
    }

    // MARK: chat and dialogs

    func chat(_ id: String, after: String? = nil, limit: Int = 200) async throws -> ChatPage {
        var q = [URLQueryItem(name: "limit", value: String(limit))]
        if let after, !after.isEmpty { q.append(URLQueryItem(name: "after", value: after)) }
        return try await get(work(id) + "/chat", query: q)
    }

    func chatArtifact(_ artifact: ChatArtifact, workID: String, download: Bool) async throws -> Data {
        guard artifact.canFetch, download || artifact.canPreview else { throw URLError(.unsupportedURL) }
        let query = download ? [URLQueryItem(name: "download", value: "1")] : []
        let req = request("GET", artifactPath(artifact, workID: workID), query: query)
        let response = try await sendResponse(req)
        guard response.status == 200, response.data.count <= ChatArtifact.maxBytes,
              download || (response.data.count == artifact.size && response.mimeType == artifact.contentType) else { throw URLError(.cannotDecodeContentData) }
        return response.data
    }

    func artifactIndex(_ workID: String) async throws -> ArtifactIndex {
        try await get(work(workID) + "/artifacts")
    }

    private func artifactPath(_ file: ChatArtifact, workID: String) -> String {
        let path = work(workID) + "/artifacts/" + file.id
        return file.revision.map { path + "/versions/\($0)" } ?? path
    }

    func artifactVersions(_ file: ChatArtifact, workID: String) async throws -> [ChatArtifact] {
        guard file.canFetch else { throw URLError(.unsupportedURL) }
        let path = artifactPath(file.liveFile, workID: workID) + "/versions"
        let history: ArtifactHistory = try await get(path)
        var seen = Set<Int>()
        return history.versions.filter {
            guard $0.id == file.id, $0.canFetch, let revision = $0.revision else { return false }
            return seen.insert(revision).inserted
        }.sorted { ($0.revision ?? 0) > ($1.revision ?? 0) }
    }

    func saveArtifactVersion(_ file: ChatArtifact, workID: String) async throws -> ChatArtifact {
        guard file.canFetch, file.savedOnly != true else { throw URLError(.unsupportedURL) }
        let path = artifactPath(file.liveFile, workID: workID) + "/versions"
        let version = try JSON.decoder.decode(ChatArtifact.self, from: await send(request("POST", path)))
        guard version.id == file.id, version.canFetch, version.revision != nil else {
            throw URLError(.cannotDecodeContentData)
        }
        return version
    }

    func deleteArtifactVersion(_ file: ChatArtifact, workID: String) async throws {
        guard file.canFetch, file.revision != nil else { throw URLError(.unsupportedURL) }
        _ = try await send(request("DELETE", artifactPath(file, workID: workID)))
    }

    // Live files can change size. Saved originals must still match their metadata.
    // Only the dedicated static route feeds the passive HTML preview.
    func artifactPreview(_ file: ChatArtifact, workID: String, html: Bool) async throws -> Data {
        guard file.canFetch, !html || ArtifactKind(file) == .html else { throw URLError(.unsupportedURL) }
        let path = artifactPath(file, workID: workID) + (html ? "/static" : "")
        var req = request("GET", path)
        req.cachePolicy = .reloadIgnoringLocalCacheData
        let response = try await sendResponse(req)
        guard response.status == 200,
              response.mimeType == (file.canPreview ? file.contentType : "application/octet-stream"),
              response.data.count <= (html ? 12 * 1024 * 1024 : ChatArtifact.maxBytes),
              html || file.revision == nil || response.data.count == file.size
        else { throw URLError(.cannotDecodeContentData) }
        return response.data
    }

    func chatPreview(_ id: String, url: URL) async throws -> URL {
        struct Preview: Codable { var url: String }
        let result: Preview = try await call("POST", work(id) + "/preview", Preview(url: url.absoluteString))
        guard let preview = SafeURL.preview(result.url), preview.host?.lowercased() != "localhost" else {
            throw URLError(.cannotParseResponse)
        }
        return preview
    }

    func portListeners(_ id: String) async throws -> [PortListener] {
        var req = request("GET", work(id) + "/servers/listeners")
        req.cachePolicy = .reloadIgnoringLocalCacheData
        req.timeoutInterval = 10
        return try JSON.decoder.decode([PortListener].self, from: await send(req))
    }

    func openPortProxy(_ id: String, url: URL, pid: Int, preferredPort: Int?) async throws -> PortProxyLease {
        struct Body: Encodable {
            let url: String
            let pid: Int
            let preferredPort: Int?
        }
        let body = Body(url: url.absoluteString, pid: pid, preferredPort: preferredPort)
        return try await call("POST", work(id) + "/api-proxy", body)
    }

    func controlPortProxy(_ id: String, key: String, action: String) async throws -> PortProxyStatus {
        struct Body: Encodable {
            let key: String
            let action: String
        }
        var req = request("POST", work(id) + "/api-proxy",
                          body: try JSON.encoder.encode(Body(key: key, action: action)))
        req.timeoutInterval = 4
        return try JSON.decoder.decode(PortProxyStatus.self, from: await send(req))
    }

    func prompt(_ id: String) async throws -> Prompt { try await get(work(id) + "/prompt") }

    func interaction(_ id: String) async throws -> NativeInteraction {
        var req = request("GET", work(id) + "/interaction")
        req.cachePolicy = .reloadIgnoringLocalCacheData
        return try JSON.decoder.decode(NativeInteraction.self, from: await send(req))
    }

    func answerInteraction(_ id: String, _ reply: NativeInteraction.Reply) async throws -> NativeInteraction {
        try await call("POST", work(id) + "/interaction", reply)
    }

    func mode(_ id: String) async throws -> AgentState { try await get(work(id) + "/mode") }

    func nativeModels(_ id: String) async throws -> NativeModels { try await get(work(id) + "/models") }

    func setNativeModel(_ id: String, agentSessionId: String, model: String) async throws -> NativeModels {
        try await call("POST", work(id) + "/models", NativeModels.Selection(agentSessionId: agentSessionId, model: model))
    }

    func diff(_ id: String) async throws -> Diff { try await get(work(id) + "/diff") }

    // MARK: areas

    func areas() async throws -> Areas { try await get("/areas") }
    func newArea(_ req: NewAreaRequest) async throws -> Areas { try await call("POST", "/areas", req) }
    func editArea(_ id: String, _ req: EditAreaRequest) async throws -> Areas {
        try await call("PATCH", "/areas/" + Self.escape(id), req)
    }
    func deleteArea(_ id: String) async throws -> Areas {
        try JSON.decoder.decode(Areas.self, from: try await send(request("DELETE", "/areas/" + Self.escape(id))))
    }
    func orderAreas(_ ids: [String]) async throws -> Areas { try await call("PUT", "/areas/order", ["ids": ids]) }
    /// Puts a work in an area ("" is Unsorted), before another work there
    /// or last.
    func placeWork(_ id: String, area: String, before: String?) async throws -> Areas {
        try await call("PUT", work(id) + "/area", ["area": area, "before": before ?? ""])
    }

    /// The workshop board: every task's stage, and moving or stopping one.
    func stages() async throws -> TaskStages { try await get("/stages") }
    func setStage(_ id: String, _ stage: BoardStage) async throws -> TaskStages {
        try await call("PUT", work(id) + "/stage", SetStageRequest(stage: stage.rawValue))
    }
    func setNeeds(_ id: String, _ kind: NeedsKind?, reason: String, note: String = "") async throws -> TaskStages {
        try await call("PUT", work(id) + "/needs", SetNeedsRequest(kind: kind?.rawValue ?? "", reason: reason, note: note))
    }

    /// The Setup tab: what agents can check on their own, per repo.
    func setups() async throws -> Setups { try await get("/setups") }
    func setSetup(_ s: SetRepoSetupRequest) async throws -> Setups { try await call("PUT", "/setups", s) }
    func costs() async throws -> Costs { try await get("/costs") }

    /// Intake: sending a task to the workshop, and taking it back.
    func intakes() async throws -> Intakes { try await get("/intakes") }
    func projects() async throws -> Projects { try await get("/projects") }
    /// Approves a project's plan as it was at `rev`.
    func startProposed(_ id: String, rev: Int64) async throws -> Project {
        try await call("POST", work(id) + "/proposed/start", ["rev": rev])
    }
    /// Puts safety or speed first in a project's plan.
    func setPriority(_ id: String, _ priority: String) async throws -> Project {
        struct Body: Encodable { var priority: String; var byUser = true }
        return try await call("PATCH", work(id) + "/plan", Body(priority: priority))
    }
    /// Picks the machine a project's PRs are built on, by name.
    func setProjectMachine(_ id: String, _ machine: String) async throws -> Project {
        try await call("PUT", work(id) + "/machine", ["machine": machine])
    }
    /// Takes PRs off a project's plan, or puts them back.
    func retire(_ id: String, _ keys: [String], undo: Bool) async throws -> Project {
        struct Body: Encodable { var keys: [String]; var undo: Bool }
        return try await call("POST", work(id) + "/subtasks/retire", Body(keys: keys, undo: undo))
    }
    /// How a check in the running app went.
    func checkTrial(_ id: String, _ key: String, result: String, note: String) async throws -> Project {
        try await call("PUT", work(id) + "/trial/checks/" + (key.addingPercentEncoding(withAllowedCharacters: .alphanumerics) ?? key), ["result": result, "note": note])
    }
    func boxBudget() async throws -> BoxBudget { try await get("/box-budget") }
    func setBoxBudget(_ perDay: Double) async throws -> BoxBudget {
        try await call("PUT", "/box-budget", ["per_day": perDay])
    }
    func boxLog(_ id: String) async throws -> BoxLog { try await get(work(id) + "/box/log") }
    func sendToIntake(_ id: String, note: String, reviewPlan: Bool) async throws -> Intakes {
        try await call("POST", work(id) + "/intake", SendToIntakeRequest(note: note.isEmpty ? nil : note, reviewPlan: reviewPlan ? true : nil))
    }
    func takeBack(_ id: String) async throws -> Intakes {
        try await JSON.decoder.decode(Intakes.self, from: send(request("DELETE", work(id) + "/intake")))
    }

    /// Sets a work's priority; nil clears it.
    func prioritizeWork(_ id: String, _ priority: Priority?) async throws -> Areas {
        try await call("PUT", work(id) + "/priority", ["priority": priority?.rawValue ?? ""])
    }

    func setPinned(_ id: String, _ pinned: Bool) async throws -> Work {
        try await call("PATCH", work(id), ["pinned": pinned])
    }

    /// Moves the work's heavy commands to a build box, or back to this Mac
    /// with BuildBox.thisMac.
    func setBuildBox(_ id: String, _ box: BuildBox) async throws -> Work {
        try await call("PATCH", work(id), ["build_box": box])
    }

    /// Asks to open a PR. The daemon holds it until the user says yes on
    /// the work's approval card, so this waits as long as that can take.
    func openPR(_ id: String, _ pr: NewPR) async throws -> OpenedPR {
        var req = request("POST", work(id) + "/prs", body: try JSON.encoder.encode(pr))
        req.timeoutInterval = 15 * 60
        return try JSON.decoder.decode(OpenedPR.self, from: try await send(req))
    }

    /// Answers the dialog on screen. A 409 means it is no longer the one
    /// answered; its body is the dialog shown now.
    func answer(_ id: String, _ a: Answer) async throws {
        try await callNoResult("POST", work(id) + "/prompt", a)
    }

    /// The plan card's buttons: approve, approve and address the checked
    /// concerns, or send them back. Answers the round's run.
    func planAct(_ id: String, _ a: PlanAction) async throws -> WorkflowRun {
        try await call("POST", work(id) + "/plan", a)
    }

    /// "Get another take" on the plan the agent shows.
    func planTake(_ id: String, login: String) async throws -> WorkflowRun {
        try await call("POST", work(id) + "/plan/takes", ["login": login])
    }

    // MARK: settings

    func agents(node: String? = nil) async throws -> AgentList {
        try await get("/agents", query: node.map { [URLQueryItem(name: "node", value: $0)] } ?? [])
    }
    func setDefaultAgent(_ id: String) async throws -> AgentList {
        try await call("PUT", "/agents", ["default": id])
    }

    func web() async throws -> WebStatus { try await get("/web") }
    /// This machine's helpers, or with node a joined machine's.
    func helpers(node: String? = nil) async throws -> Helpers {
        try await get("/helpers", query: node.map { [URLQueryItem(name: "node", value: $0)] } ?? [])
    }
    /// Looks up brigade's newest release now, then the helpers.
    func checkBrigade() async throws -> Helpers {
        try JSON.decoder.decode(Helpers.self, from: try await send(request("POST", "/helpers/brigade/check")))
    }
    func installBrigade() async throws -> HelperUpdate {
        var req = request("POST", "/helpers/brigade/install")
        req.timeoutInterval = 16 * 60
        return try JSON.decoder.decode(HelperUpdate.self, from: try await send(req))
    }
    /// Updates brigade to its newest release; cargo builds it from source,
    /// so this can take minutes.
    func updateBrigade() async throws -> HelperUpdate {
        var req = request("POST", "/helpers/brigade/update")
        req.timeoutInterval = 16 * 60
        return try JSON.decoder.decode(HelperUpdate.self, from: try await send(req))
    }
    func setHelpers(enabled: Bool, allowed: [String]) async throws -> Helpers {
        struct Set: Encodable { var enabled: Bool; var allowed: [String] }
        return try await call("POST", "/helpers", Set(enabled: enabled, allowed: allowed))
    }
    /// The machine's look: its appearance mode and theme, and every theme.
    func appearance() async throws -> AppearanceInfo {
        try AppearanceInfo.decode(try await send(request("GET", "/appearance")))
    }
    /// Changes the machine's appearance mode, theme or both.
    func setAppearance(mode: String? = nil, theme: String? = nil) async throws -> AppearanceInfo {
        var body: [String: String] = [:]
        body["mode"] = mode
        body["theme"] = theme
        return try AppearanceInfo.decode(try await send(request("PUT", "/appearance", body: try JSONEncoder().encode(body))))
    }
    /// Settings > Your Lasagna.
    func use() async throws -> UseInfo {
        try JSON.decoder.decode(UseInfo.self, from: try await send(request("GET", "/use")))
    }
    /// Picks a mode (resetting its switches), sets the switches, the
    /// folder ("" for the default) or the code folder; nil leaves each as
    /// it is.
    func setUse(mode: String? = nil, show: UseShow? = nil, folder: String? = nil, codeFolder: String? = nil) async throws -> UseInfo {
        struct Set: Encodable { var mode: String?; var show: UseShow?; var folder: String?; var codeFolder: String? }
        return try await call("PUT", "/use", Set(mode: mode, show: show, folder: folder, codeFolder: codeFolder))
    }
    func setWeb(_ on: Bool) async throws -> WebStatus { try await call("POST", "/web", ["enabled": on]) }
    func invite() async throws -> NodeInvite { try await call("POST", "/nodes/invite", [String: String]()) }
    func removeNode(_ idOrName: String) async throws {
        _ = try await send(request("DELETE", "/nodes/" + Self.escape(idOrName)))
    }

    // MARK: streams

    // MARK: workflows

    func workflows() async throws -> WorkflowList { try await get("/workflows") }
    func workflowCatalog() async throws -> WorkflowCatalog { try await get("/workflows/catalog") }
    func parseWorkflow(_ sentence: String) async throws -> WorkflowDraft {
        var req = request("POST", "/workflows/parse", body: try JSON.encoder.encode(["sentence": sentence]))
        // Claude Code reads the sentence; it can take a while.
        req.timeoutInterval = 120
        return try JSON.decoder.decode(WorkflowDraft.self, from: try await send(req))
    }
    /// What keeps a rule from being saved, and notes on one that can be.
    func checkWorkflow(_ w: Workflow) async throws -> WorkflowProblems {
        try await call("POST", "/workflows/check", w.forSaving)
    }
    /// Saves a new rule (no id) or changes one. A rule the daemon won't
    /// save throws its problems.
    func saveWorkflow(_ w: Workflow) async throws -> Workflow {
        do {
            if w.id.isEmpty { return try await call("POST", "/workflows", w.forSaving) }
            return try await call("PUT", "/workflows/" + Self.escape(w.id), w.forSaving)
        } catch DaemonError.http(400, let msg) {
            if let p = try? JSON.decoder.decode(WorkflowProblems.self, from: Data(msg.utf8)) {
                throw DaemonError.http(400, p.problems.joined(separator: " "))
            }
            throw DaemonError.http(400, msg)
        }
    }
    func setWorkflowOn(_ id: String, _ on: Bool) async throws -> Workflow {
        try await call("PATCH", "/workflows/" + Self.escape(id), ["on": on])
    }
    func deleteWorkflow(_ id: String) async throws {
        _ = try await send(request("DELETE", "/workflows/" + Self.escape(id)))
    }
    /// Runs an ask-first firing now, or skips it.
    func decideRun(_ workID: String, _ runID: String, run: Bool) async throws -> WorkflowRun {
        try await call("POST", work(workID) + "/workflow-runs/" + Self.escape(runID) + (run ? "/run" : "/skip"), [String: String]())
    }

    func webSocket(_ path: String) -> URLSessionWebSocketTask {
        var comps = URLComponents()
        comps.scheme = "ws"
        let parts = config.addr.split(separator: ":", maxSplits: 1)
        comps.host = String(parts.first ?? "127.0.0.1")
        if parts.count > 1 { comps.port = Int(parts[1]) }
        let pathAndQuery = path.split(separator: "?", maxSplits: 1)
        comps.percentEncodedPath = String(pathAndQuery[0])
        if pathAndQuery.count > 1 { comps.percentEncodedQuery = String(pathAndQuery[1]) }
        var req = URLRequest(url: comps.url!)
        req.setValue("Bearer \(config.token)", forHTTPHeaderField: "Authorization")
        return session.webSocketTask(with: req)
    }
}
