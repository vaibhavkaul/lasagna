import Foundation

/// The kinds of notification, each with its own switch in Settings.
enum NoteKind: String, CaseIterable, Identifiable {
    case prompt, approval, done, error, node, workflow

    var id: String { rawValue }

    var title: String {
        switch self {
        case .prompt: return "Permission and question prompts"
        case .approval: return "Lasagna approvals (tickets and PRs)"
        case .done: return "A work is done"
        case .error: return "A work's agent ended or failed"
        case .node: return "A machine went offline or logged out"
        case .workflow: return "A workflow tells you something"
        }
    }
}

/// Notification categories, which decide the actions a notification has.
enum NoteCategory {
    static let permission = "PERMISSION"
    static let approval = "APPROVAL"
    static let open = "OPEN"
}

/// One notification to post. Its id is stable per thing it is about, so a
/// newer one about the same thing replaces it.
struct Note: Equatable {
    var id: String
    var kind: NoteKind
    var category: String
    var title: String
    var body: String
    var workID: String?
    var subtitle = ""
    /// For a permission: the dialog's seen and the keys Allow and Decline
    /// press. For an approval: its id.
    var info: [String: String] = [:]
}

/// What changed between two states, as notifications to post and ids to
/// take away. front is the work in front of the user (shown in Lasagna's
/// frontmost window while the app is active), which gets no notification.
struct NoteDiff: Equatable {
    var post: [Note] = []
    var remove: [String] = []

    static func promptID(_ work: String) -> String { "prompt-" + work }
    static func approvalID(_ id: String) -> String { "approval-" + id }

    static func between(_ old: StoreState, _ new: StoreState, oldNodes: [Node], newNodes: [Node], front: String?) -> NoteDiff {
        var d = NoteDiff()
        let oldWorks = Dictionary(old.works.map { ($0.id, $0) }) { a, _ in a }

        // Dialogs: one per work per dialog, replaced when it changes and
        // taken away when it is answered.
        for (id, p) in new.prompts where old.prompts[id]?.seen != p.seen {
            guard id != front, let w = new.works.first(where: { $0.id == id }) else { continue }
            var n = Note(id: promptID(id), kind: .prompt, category: NoteCategory.open,
                         title: w.summary, body: "", workID: id)
            if p.kind == PromptKind.permission {
                n.category = NoteCategory.permission
                n.body = "Asks permission: \(p.tool?.isEmpty == false ? p.tool! : "a tool")" +
                    (p.input.map { $0.isEmpty ? "" : "\n" + $0 } ?? "")
                n.info["seen"] = p.seen ?? ""
                n.info["allow"] = p.options?.first?.key ?? ""
                n.info["decline"] = p.options?.last(where: { $0.label.hasPrefix("No") })?.key ?? ""
                if n.info["decline"] == "" { n.category = NoteCategory.open }
            } else {
                n.body = "Asks: " + (p.prompt ?? "a question")
            }
            d.post.append(n)
        }
        for id in old.prompts.keys where new.prompts[id] == nil {
            d.remove.append(promptID(id))
        }

        // Lasagna's own approvals: every new one, with what it opens or
        // makes, unless its work is the one in front.
        let oldApprovals = Set(old.works.flatMap { $0.approvals ?? [] }.map(\.id))
        let newApprovals = new.works.flatMap { w in (w.approvals ?? []).map { (w, $0) } }
        for (w, a) in newApprovals where !oldApprovals.contains(a.id) && w.id != front {
            d.post.append(Note(id: approvalID(a.id), kind: .approval, category: NoteCategory.approval,
                               title: ApprovalText.headline(a), body: ApprovalText.title(a), workID: w.id,
                               subtitle: w.summary, info: ["approval": a.id]))
        }
        let still = Set(newApprovals.map(\.1.id))
        for id in oldApprovals where !still.contains(id) {
            d.remove.append(approvalID(id))
        }

        // Done, ended and failed works.
        for w in new.works {
            guard let o = oldWorks[w.id] else { continue }
            let wasBusy = o.status == Status.working || o.status == Status.starting || o.status == Status.needsInput
            if wasBusy && w.status == Status.idle && w.id != front {
                d.post.append(Note(id: "done-" + w.id, kind: .done, category: NoteCategory.open,
                                   title: w.summary, body: "Done", workID: w.id))
            }
            if o.status != Status.ended && w.status == Status.ended && !w.isOffline {
                d.post.append(Note(id: "error-" + w.id, kind: .error, category: NoteCategory.open,
                                   title: w.summary, body: "The agent ended", workID: w.id))
            } else if (o.error ?? "").isEmpty, let e = w.error, !e.isEmpty {
                d.post.append(Note(id: "error-" + w.id, kind: .error, category: NoteCategory.open,
                                   title: w.summary, body: e, workID: w.id))
            }
        }

        // Machines.
        let was = Dictionary(oldNodes.map { ($0.id, $0) }) { a, _ in a }
        for n in newNodes {
            guard let o = was[n.id] else { continue }
            if o.connected && !n.connected {
                d.post.append(Note(id: "node-" + n.id, kind: .node, category: NoteCategory.open,
                                   title: n.name, body: "\(n.name) is offline"))
            } else if (o.logins ?? []).isEmpty, let l = n.logins, !l.isEmpty {
                d.post.append(Note(id: "node-" + n.id, kind: .node, category: NoteCategory.open,
                                   title: n.name, body: "\(n.name): " + l.joined(separator: ", ")))
            }
        }
        return d
    }
}
