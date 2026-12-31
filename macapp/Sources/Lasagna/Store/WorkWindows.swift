import CoreGraphics
import Foundation
import Observation

/// What one window shows of a work, apart from the work itself: the chat or
/// the terminal, the summary being edited, and the details panel. The main
/// window has one (its work is the one selected); each pop-out has its own.
@Observable
@MainActor
final class WorkPane {
    /// The work a pop-out shows; nil for the main window, which shows the
    /// selected one.
    let popout: String?
    var showTerminal = false
    private let modes: WorkDisplayModes
    var editingSummary = false
    var showDetails: Bool
    private(set) var artifactWorkID: String?
    private(set) var selectedArtifact: ChatArtifact?

    private(set) var liveTarget: URL?

    func openLivePreview(for id: String, target: URL) {
        guard (popout == nil || popout == id), let safe = SafeURL.preview(target.absoluteString),
              var components = URLComponents(url: safe, resolvingAgainstBaseURL: false) else { return }
        components.query = nil
        components.fragment = nil
        openArtifacts(for: id)
        liveTarget = components.url
    }

    func openArtifacts(for id: String, file: ChatArtifact? = nil) {
        guard popout == nil || popout == id else { return }
        artifactWorkID = id
        liveTarget = nil
        selectedArtifact = file
    }

    func closeArtifacts() {
        liveTarget = nil
        artifactWorkID = nil
        selectedArtifact = nil
    }

    func toggleDetails(for id: String) {
        if artifactWorkID == id {
            closeArtifacts()
            showDetails = true
        } else {
            showDetails.toggle()
        }
    }

    init(popout: String? = nil, showDetails: Bool = true, modes: WorkDisplayModes? = nil) {
        self.popout = popout
        self.showDetails = showDetails
        self.modes = modes ?? .shared
    }

    var isPopout: Bool { popout != nil }

    func showsTerminal(for work: Work) -> Bool {
        work.showsTerminal(requested: modes.terminal(for: work.id) ?? (work.hasClaudeControls && showTerminal))
    }

    func setTerminal(_ showing: Bool, for work: Work) {
        modes.set(showing, for: work.id)
    }

    func hasDisplayChoice(for work: Work) -> Bool { modes.terminal(for: work.id) != nil }

    /// The workshop's agents show their chat until you ask for the terminal.
    func showsWorkshopTerminal(for work: Work) -> Bool { modes.asked[work.id] ?? false }
}

/// Display choices follow a work between windows and across restarts. Works
/// without a choice retain their previous display behavior until created here
/// or announced by the daemon.
@Observable
@MainActor
final class WorkDisplayModes {
    static let shared = WorkDisplayModes(defaults: .standard)
    private static let key = "workTerminalChoices"
    private let defaults: UserDefaults?
    private var choices: [String: Bool]
    /// The ones picked since Lasagna opened, not the way a work began.
    private(set) var asked: [String: Bool] = [:]

    init(defaults: UserDefaults? = nil) {
        self.defaults = defaults
        choices = defaults?.dictionary(forKey: Self.key) as? [String: Bool] ?? [:]
    }

    func terminal(for id: String) -> Bool? { choices[id] }

    func set(_ terminal: Bool, for id: String) {
        asked[id] = terminal
        keep(terminal, for: id)
    }

    private func keep(_ terminal: Bool, for id: String) {
        choices[id] = terminal
        defaults?.set(choices, forKey: Self.key)
    }

    /// New works open in Terminal. A choice already made for this work wins,
    /// including when a create response arrives after its event.
    func begin(_ id: String) {
        if choices[id] == nil { keep(true, for: id) }
    }

    func remove(_ id: String) {
        asked[id] = nil
        guard choices.removeValue(forKey: id) != nil else { return }
        defaults?.set(choices, forKey: Self.key)
    }
}

/// A pop-out as kept across restarts: its work, where its window was, and
/// whether its details panel was open.
struct SavedWorkWindow: Codable, Equatable {
    var work: String
    var frame: CGRect?
    var details: Bool
}

/// The pop-outs kept in UserDefaults, in the order they were opened.
struct SavedWorkWindows {
    static let key = "workWindows"
    var defaults: UserDefaults = .standard

    func load() -> [SavedWorkWindow] {
        guard let d = defaults.data(forKey: Self.key) else { return [] }
        return (try? JSONDecoder().decode([SavedWorkWindow].self, from: d)) ?? []
    }

    func save(_ list: [SavedWorkWindow]) {
        if list.isEmpty {
            defaults.removeObject(forKey: Self.key)
        } else if let d = try? JSONEncoder().encode(list) {
            defaults.set(d, forKey: Self.key)
        }
    }
}

/// The rules for pop-out windows, kept apart from AppKit so they can be
/// tested: what to reopen, where, and what the main window shows.
enum WorkWindows {
    /// The pop-outs to reopen at launch: each work once, only works still
    /// open (not completed, not gone), each frame moved onto a screen.
    static func restore(_ saved: [SavedWorkWindow], works: [Work], screens: [CGRect]) -> [SavedWorkWindow] {
        let open = Set(works.filter { $0.status != Status.completed }.map(\.id))
        var seen: Set<String> = []
        var out: [SavedWorkWindow] = []
        for var s in saved where open.contains(s.work) && !seen.contains(s.work) {
            seen.insert(s.work)
            s.frame = s.frame.map { clamp($0, screens: screens) }
            out.append(s)
        }
        return out
    }

    /// A window frame that can be seen and dragged: kept as it is when its
    /// title bar is on a screen, else moved (and shrunk if need be) onto
    /// the screen it overlaps most, or the first screen. Frames are in
    /// AppKit's screen coordinates, with y going up.
    static func clamp(_ frame: CGRect, screens: [CGRect]) -> CGRect {
        guard !screens.isEmpty, frame.width > 0, frame.height > 0 else { return frame }
        // The strip along the top where the window is dragged from.
        let titleBar = CGRect(x: frame.minX, y: frame.maxY - 28, width: frame.width, height: 28)
        for s in screens {
            let bar = s.intersection(titleBar)
            if !bar.isNull, bar.width >= 120 || bar.width >= frame.width { return frame }
        }
        let best = screens.max { area(frame.intersection($0)) < area(frame.intersection($1)) }
        let screen = area(frame.intersection(best ?? .null)) > 0 ? best! : screens[0]
        let w = min(frame.width, screen.width)
        let h = min(frame.height, screen.height)
        let x = min(max(frame.minX, screen.minX), screen.maxX - w)
        let y = min(max(frame.minY, screen.minY), screen.maxY - h)
        return CGRect(x: x, y: y, width: w, height: h)
    }

    private static func area(_ r: CGRect) -> CGFloat { r.isNull ? 0 : r.width * r.height }

    /// View > Arrange Work Windows: n windows side by side on a screen, in
    /// one row for up to three and a near-square grid for more, left to
    /// right and top to bottom.
    static func sideBySide(_ n: Int, in screen: CGRect) -> [CGRect] {
        guard n > 0 else { return [] }
        let cols = n <= 3 ? n : Int(Double(n).squareRoot().rounded(.up))
        let rows = Int((Double(n) / Double(cols)).rounded(.up))
        let w = (screen.width / CGFloat(cols)).rounded(.down)
        let h = (screen.height / CGFloat(rows)).rounded(.down)
        return (0..<n).map { i in
            let col = i % cols, row = i / cols
            return CGRect(x: screen.minX + CGFloat(col) * w, y: screen.maxY - CGFloat(row + 1) * h, width: w, height: h)
        }
    }

    /// What the main window shows once a work pops out: the work it showed
    /// if that is still in it, else the next one down the sidebar not in a
    /// window of its own, else the one above, else nothing.
    static func mainSelection(_ selected: String?, in list: [Work], poppedOut: Set<String>) -> String? {
        guard let selected, poppedOut.contains(selected) else { return selected }
        guard let at = list.firstIndex(where: { $0.id == selected }) else {
            return list.first { !poppedOut.contains($0.id) }?.id
        }
        let after = list[(at + 1)...].first { !poppedOut.contains($0.id) }
        let before = list[..<at].last { !poppedOut.contains($0.id) }
        return (after ?? before)?.id
    }

    /// The work the main window selects when a pop-out closes (⌘W): the
    /// closed work, unless the main window shows another work with a
    /// message being typed into it. nil keeps what it shows.
    static func selectionAfterClose(_ closed: String, mainSelected: String?, mainDraft: String) -> String? {
        if let m = mainSelected, m != closed, !mainDraft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            return nil
        }
        return closed
    }

    /// A pop-out's title, for the Window menu, Mission Control and ⌘`:
    /// "<repo> · <summary>".
    static func title(_ w: Work?) -> String {
        guard let w else { return "Lasagna" }
        if let r = w.repoNames.first { return r + " · " + w.titleLine }
        return w.titleLine
    }
}
