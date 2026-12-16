import AppKit
import Foundation
import ImageIO

/// Teammates: the page, profiles, who will review each work, and a
/// teammate's take on a work.
extension AppStore {
    func applyTeammates(_ l: TeammateList) {
        let before = Dictionary(uniqueKeysWithValues: teammates.map { ($0.login, $0.updated ?? 0) })
        teammates = l.teammates
        // A rebuilt profile may have a new avatar.
        for t in l.teammates where before[t.login] != nil && before[t.login] != (t.updated ?? 0) {
            avatars[t.login] = nil
            avatarLoads.remove(t.login)
        }
    }

    /// Reads the teammates. A daemon from before teammates has none.
    func loadTeammates() async {
        if let l = try? await client.teammates() { applyTeammates(l) }
        // The take menus offer the helpers the catalog lists.
        if catalog.helpers.isEmpty, let c = try? await client.workflowCatalog() { catalog = c }
    }

    func teammate(_ login: String) -> Teammate? {
        teammates.first { $0.login.caseInsensitiveCompare(login) == .orderedSame }
    }

    func openTeammates(login: String? = nil) {
        showWorkflows = false
        showTeammates = true
        openTeammate = login
        Task { await loadTeammates() }
    }

    /// The avatar for a login, loaded once from the daemon.
    func avatar(_ login: String, has: Bool) -> NSImage? {
        if let img = avatars[login] { return img }
        if has && !avatarLoads.contains(login) {
            avatarLoads.insert(login)
            Task {
                guard let data = try? await client.avatar(login) else { return }
                // Decoded off the main thread, rather than when first drawn.
                let decoded = await Task.detached(priority: .userInitiated) { AvatarDecoder.decode(data) }.value
                if let cg = decoded {
                    avatars[login] = NSImage(cgImage: cg, size: NSSize(width: cg.width, height: cg.height))
                } else if let img = NSImage(data: data) {
                    avatars[login] = img
                }
            }
        }
        return nil
    }

    func addTeammate(_ req: AddTeammate) async throws {
        _ = try await client.addTeammate(req)
        await loadTeammates()
    }

    /// Builds a profile again as it was.
    func refreshTeammate(_ login: String) {
        run {
            _ = try await self.client.refreshTeammate(login)
            await self.loadTeammates()
        }
    }

    /// Builds a profile again with new settings, which it keeps.
    func refreshTeammate(_ login: String, _ req: RefreshTeammate) async throws {
        _ = try await client.refreshTeammate(login, req)
        await loadTeammates()
    }

    func stopTeammate(_ login: String) {
        run { try await self.client.stopTeammate(login) }
    }

    func removeTeammate(_ login: String) {
        teammates.removeAll { $0.login == login }
        if openTeammate == login { openTeammate = nil }
        run {
            try await self.client.removeTeammate(login)
            await self.loadTeammates()
        }
    }

    func editTeammate(_ login: String, _ e: ProfileEdit) {
        run {
            let t = try await self.client.editTeammate(login, e)
            if let i = self.teammates.firstIndex(where: { $0.login == t.login }) { self.teammates[i] = t }
        }
    }

    // MARK: who will review a work

    func loadReviewers(_ id: String) async {
        if let r = try? await client.reviewers(id) { reviewers[id] = r }
    }

    func setReviewer(_ id: String, _ login: String, remove: Bool) {
        run { self.reviewers[id] = try await self.client.setReviewer(id, SetReviewer(login: login, remove: remove)) }
    }

    /// Teammates for a work's take menu: its likely reviewers first, then
    /// everyone else with a profile.
    /// The logins whose take on a work is still running, lower-cased.
    func runningTakes(_ id: String) -> Set<String> { slot(id).runningTakes() }

    /// Whether any teammate has a profile to take from: the take menus
    /// show only then.
    var hasTakePeople: Bool { teammates.contains(where: \.hasProfile) }

    func likely(for id: String) -> [Teammate] {
        let built = teammates.filter(\.hasProfile)
        let first = (reviewers[id]?.reviewers ?? []).compactMap { r in built.first { $0.login == r.login } }
        let rest = built.filter { t in !first.contains(where: { $0.login == t.login }) }
        return first + rest
    }

    // MARK: a teammate's take

    /// Why a work can't get a teammate's take now, or nil when it can. A
    /// joined machine's work can, while it's online and runs a Lasagna
    /// with takes.
    func takeBlocker(_ w: Work) -> String? {
        let machine = w.node ?? "That machine"
        if w.isOffline { return "\(machine) is offline" }
        if w.isRemote, let n = nodes.first(where: { $0.name == w.node }) {
            if !n.connected { return "\(machine) is offline" }
            if !n.has("takes") { return "Update \(machine) to use review profiles' takes on its works" }
        }
        return nil
    }

    /// Why a teammate's take can't start on a work now, or nil: the work's
    /// own reason, or their take on it still running.
    func takeBlocker(_ w: Work, _ t: Teammate) -> String? {
        if let why = takeBlocker(w) { return why }
        let running = runningTakes(w.id).contains(t.login.lowercased())
        return running ? "The take from \(Teammate.profile(t.firstName)) on this work is still running" : nil
    }

    /// Starts a teammate's take; its card comes in on the chat.
    func take(_ id: String, _ req: StartPreReview) {
        run {
            let p = try await self.client.startTake(id, req)
            self.mergeTake(p)
        }
    }

    func mergeTake(_ p: PreReview) {
        var item = ChatItem(id: "pre-" + p.id, kind: ChatKind.prereview)
        item.at = ISO8601DateFormatter().string(from: Date(timeIntervalSince1970: TimeInterval(p.created)))
        item.prereview = p
        if state.chats[p.work]?.loaded == true { mutate { $0.chats[p.work]?.merge([item]) } }
    }

    func fixTake(_ p: PreReview, ids: [String]) {
        busyTakes.insert(p.id)
        Task {
            defer { busyTakes.remove(p.id) }
            do { mergeTake(try await client.fixTake(p.work, p.id, ids: ids)) } catch { self.error = error.localizedDescription }
        }
    }

    func dismissTake(_ p: PreReview) {
        busyTakes.insert(p.id)
        Task {
            defer { busyTakes.remove(p.id) }
            do { mergeTake(try await client.dismissTake(p.work, p.id)) } catch { self.error = error.localizedDescription }
        }
    }

    /// Helpers a take can run on instead of a headless Claude call.
    var takeHelpers: [String] { catalog.helpers }

    func toggleSidebar() { sidebarCollapsed.toggle() }
}

/// Turns an avatar's file into a ready-to-draw bitmap, off the main
/// thread. Avatars draw at 52 points at most, so they are kept at up to
/// 256 pixels across.
enum AvatarDecoder {
    static let maxPixels = 256

    static func decode(_ data: Data) -> CGImage? {
        guard let src = CGImageSourceCreateWithData(data as CFData, nil) else { return nil }
        let opts: [CFString: Any] = [
            kCGImageSourceCreateThumbnailFromImageAlways: true,
            kCGImageSourceCreateThumbnailWithTransform: true,
            kCGImageSourceShouldCacheImmediately: true,
            kCGImageSourceThumbnailMaxPixelSize: maxPixels,
        ]
        return CGImageSourceCreateThumbnailAtIndex(src, 0, opts as CFDictionary)
    }
}
