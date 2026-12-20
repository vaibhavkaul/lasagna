import Foundation
import Observation

/// What New work sends: the work to make and the images to attach before
/// its agent starts. Built by NewWorkDraft for both the ⌘N sheet and the
/// Quick new work panel, so the two make the same work.
struct NewWorkRequest {
    var summary: String
    var jiraSpace: String
    var node: String?
    var images: [(name: String, data: Data)]
    var helpers: Bool?
    var buildBox: BuildBox?
    var planMode: Bool
    var pair: String?
    var folder: String?

    /// The body of POST /works. With images the work is held until they
    /// are attached.
    var createWork: CreateWork {
        CreateWork(summary: summary, jiraSpace: jiraSpace.isEmpty ? nil : jiraSpace,
                   hold: images.isEmpty ? nil : true, node: node, helpers: helpers, buildBox: buildBox,
                   planMode: planMode ? true : nil, pair: pair, folder: folder)
    }
}

/// A new work being written: its summary, where it runs, Plan mode, a
/// pair and pasted images. The ⌘N sheet and the Quick new work panel both
/// edit one of these; the panel keeps its draft between openings.
@MainActor
@Observable
final class NewWorkDraft {
    var summary = ""
    var space = ""
    /// The joined machine to run on, by name; "" is this Mac.
    var node = ""
    /// The build box chosen for its builds, by id; "" is this Mac.
    var buildBox = ""
    var images: [(name: String, data: Data)] = []
    /// The chosen machine's helpers, and whether this work uses them.
    var helpers: Helpers?
    var useHelpers = true
    /// Plan mode: the agent starts with a plan. It follows what was last
    /// chosen for the work's repo, until switched by hand.
    private(set) var planMode = false
    private(set) var planTouched = false
    /// The teammate to pair with, by login; "" is no one.
    var pair = ""
    /// The repo picked by hand; nil takes the one the summary names.
    var pickedRepo: String?
    /// Everyday work (Your Lasagna): an empty summary starts a blank work,
    /// and there is no Plan mode, pair, helpers switch, build box or Jira.
    var everyday = false
    /// Everyday's Save in: where the work's folder is made; nil is Your
    /// Lasagna's folder.
    var saveIn: String?
    var busy = false
    var error: String?

    @ObservationIgnored var planMemory: PlanModeMemory

    init(planMemory: PlanModeMemory = PlanModeMemory()) {
        self.planMemory = planMemory
    }

    static let keyPattern = try! NSRegularExpression(pattern: #"\b[A-Z][A-Z0-9]+-[0-9]+\b"#)

    /// The ticket keys in a summary, as the daemon finds them.
    static func keys(_ s: String) -> [String] {
        let r = NSRange(s.startIndex..., in: s)
        var seen: [String] = []
        for m in keyPattern.matches(in: s, range: r) {
            if let range = Range(m.range, in: s), !seen.contains(String(s[range])) { seen.append(String(s[range])) }
        }
        return seen
    }

    var keys: [String] { Self.keys(summary) }
    var trimmedSummary: String { summary.trimmingCharacters(in: .whitespacesAndNewlines) }
    var canCreate: Bool { !busy && (everyday || !trimmedSummary.isEmpty) }

    /// The work's repo: the one picked, else the first the summary names.
    /// Plan mode and the pair hints follow it.
    func repo(in repos: [String]) -> String? {
        pickedRepo ?? PlanModeMemory.repo(in: summary, repos: repos)
    }

    /// Plan mode switched by hand: it stops following the repo's choice.
    func setPlanMode(_ on: Bool) {
        planMode = on
        planTouched = true
    }

    /// Plan mode as last chosen for the work's repo, unless switched here.
    func followPlanMemory(repos: [String]) {
        if !planTouched { planMode = planMemory.on(for: repo(in: repos)) }
    }

    /// Starts the switch at a value without counting as a choice (previews).
    func presetPlanMode(_ on: Bool) {
        planMode = on
    }

    /// Asks the chosen machine for its helpers; the switch starts at its
    /// default.
    func loadHelpers(_ client: DaemonClient) async {
        helpers = try? await client.helpers(node: node.isEmpty ? nil : node)
        useHelpers = helpers?.ready ?? false
    }

    /// What to send. forcePlan starts in Plan mode whatever the switch says.
    func request(buildBoxes: [Machine], forcePlan: Bool = false) -> NewWorkRequest {
        if everyday {
            return NewWorkRequest(summary: trimmedSummary, jiraSpace: "", node: node.isEmpty ? nil : node, images: images,
                                  helpers: nil, buildBox: nil, planMode: false, pair: nil, folder: node.isEmpty ? saveIn : nil)
        }
        let box = node.isEmpty ? buildBoxes.first { $0.cloud?.id == buildBox } : nil
        return NewWorkRequest(
            summary: trimmedSummary,
            jiraSpace: keys.isEmpty ? space.trimmingCharacters(in: .whitespaces) : "",
            node: node.isEmpty ? nil : node,
            images: images,
            helpers: helpers?.tool("brigade")?.installed == true ? useHelpers : nil,
            buildBox: box?.cloud.map { BuildBox(provider: $0.provider, id: $0.id, name: box?.name) },
            planMode: planMode || forcePlan,
            pair: node.isEmpty && !pair.isEmpty ? pair : nil,
            folder: nil)
    }

    /// Makes the work. It remembers the Plan mode choice for the repo, and
    /// on failure keeps the draft with the reason in error.
    @discardableResult
    func create(in store: AppStore, forcePlan: Bool = false) async -> Work? {
        guard canCreate else { return nil }
        if !everyday { planMemory.set(planMode, for: repo(in: store.catalog.repos)) }
        busy = true
        error = nil
        defer { busy = false }
        do {
            return try await store.create(request(buildBoxes: store.buildBoxes, forcePlan: forcePlan))
        } catch {
            self.error = error.localizedDescription
            return nil
        }
    }

    /// Empties the draft for the next work; the Jira space stays.
    func clear() {
        summary = ""
        images = []
        pair = ""
        pickedRepo = nil
        planTouched = false
        error = nil
    }
}
