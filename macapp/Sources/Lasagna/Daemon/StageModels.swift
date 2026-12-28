import SwiftUI

/// A task's place on the workshop board (GET /stages, the "stages" event).
struct TaskStage: Codable, Hashable {
    var stage: String
    var since: Int64?
    /// The kind of Needs you it waits in, or nil.
    var needs: String?
    var reason: String?
    var needsSince: Int64?
    /// The choices its agent made instead of asking, from its hand-off.
    var decisions: [TaskDecision]?
    /// How to try it, from its hand-off.
    var test: String?
}

/// One choice a task's agent made, and why.
struct TaskDecision: Codable, Hashable {
    var decision: String
    var why: String?
}

/// Every task that has a stage, by work id.
struct TaskStages: Codable, Hashable {
    var stages: [String: TaskStage]?

    func of(_ id: String) -> TaskStage? { stages?[id] }
}

/// The board's columns, in order. Needs you is not one of them.
enum BoardStage: String, CaseIterable, Identifiable, Codable {
    case planning, queued, building, verified, testing, done

    var id: String { rawValue }
    var title: String {
        switch self {
        case .planning: "Planning"
        case .queued: "Queued"
        case .building: "Building"
        case .verified: "Verified"
        case .testing: "Ready for testing"
        case .done: "Done"
        }
    }
    var color: Color {
        switch self {
        case .planning: AreaColor.color("#b083f0")
        case .queued: AreaColor.color("#8b8b90")
        case .building: AreaColor.color("#4c8dff")
        case .verified: AreaColor.color("#3fb950")
        case .testing: AreaColor.color("#39c5cf")
        case .done: AreaColor.color("#6e6e74")
        }
    }
    /// What the column says under its name, when anything.
    var note: String? {
        switch self {
        case .queued: "Planned, waiting for room"
        case .testing: "Your step"
        default: nil
        }
    }
}

/// Why a task stopped for you, in the order the Needs you panel groups
/// them.
enum NeedsKind: String, CaseIterable, Identifiable {
    case setup, plan, blocked

    var id: String { rawValue }
    var title: String {
        switch self {
        case .setup: "Set up once"
        case .plan: "Plans you chose to review"
        case .blocked: "Blocked"
        }
    }
    var menuTitle: String {
        switch self {
        case .setup: "Needs a setup…"
        case .plan: "Plan to review…"
        case .blocked: "Blocked…"
        }
    }
    var prompt: String {
        switch self {
        case .setup: "What setup would let it be checked? (a phone, test data, a login)"
        case .plan: "What should the plan review look at?"
        case .blocked: "What is it blocked on?"
        }
    }

    static let amber = AreaColor.color("#e3b341")
}

struct SetStageRequest: Encodable { var stage: String }
struct SetNeedsRequest: Encodable {
    var kind: String
    var reason: String
}
