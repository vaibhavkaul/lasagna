import Foundation

/// Intake: you send a task from your side to the workshop; the intake
/// agent accepts it into a new work with a fresh agent, or sends it back
/// with what's missing.
extension AppStore {
    func intake(of id: String) -> Intake? { intakes.of(id) }

    /// Works at intake, or sent back from it, oldest first.
    func atIntake() -> [(work: Work, intake: Intake)] {
        works.compactMap { w in
            guard let i = intakes.of(w.id), i.phase != .accepted else { return nil }
            return (w, i)
        }
        .sorted { ($0.intake.submitted ?? 0) < ($1.intake.submitted ?? 0) }
    }

    func sendToIntake(_ id: String, note: String, reviewPlan: Bool) async throws {
        let out = try await client.sendToIntake(id, note: note, reviewPlan: reviewPlan)
        if out != intakes { intakes = out }
    }

    /// Sends a task to intake without a note and without opening anything:
    /// it shows in the board's At intake queue, and red there and in the
    /// sidebar if intake sends it back.
    func sendToIntakeNow(_ id: String) {
        Task {
            do {
                try await sendToIntake(id, note: "", reviewPlan: false)
                notice = "Sent to the workshop's intake. It waits in At intake on the board while intake reads it."
            } catch {
                self.error = error.localizedDescription
            }
        }
    }

    func takeBack(_ id: String) async throws {
        let out = try await client.takeBack(id)
        if out != intakes { intakes = out }
    }

    /// Asks the work's own agent to help fill in what intake found
    /// missing.
    func askToFillIn(_ id: String, _ missing: [IntakeGap]) {
        let list = missing.map { g in
            "- " + g.what + ((g.suggestion ?? "").isEmpty ? "" : ". Suggestion: " + (g.suggestion ?? ""))
        }.joined(separator: "\n")
        send("The workshop's intake sent this task back. Help me fill in what's missing so I can send it again:\n\n" + list, to: id)
    }

    /// Opens the work the workshop builds an accepted task in.
    func openInWorkshop(_ workshopID: String) {
        workshopTab = .board
        boardDetail = workshopID
        openBoard()
    }
}
