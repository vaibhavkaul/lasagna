import XCTest
@testable import Lasagna

final class CompletedFilterTests: XCTestCase {
    func testFiltersRecognizeWorkLinksAndAllowPRAndTicketOverlap() {
        var delivery = Work(id: "delivery", summary: "Ship changes", status: Status.completed)
        delivery.tickets = [Ticket(key: "APP-41")]
        delivery.linkedPrs = [PR(number: 21, url: "https://github.com/acme/api/pull/21")]
        var documentation = Work(id: "docs", summary: "Research notes", status: Status.completed)
        documentation.links = [Link(n: 1, url: "https://example.com/notes")]
        let plain = Work(id: "plain", summary: "Clean up", status: Status.completed)
        let works = [delivery, documentation, plain]

        XCTAssertEqual(works.filter(CompletedFilter.all.includes).map(\.id), ["delivery", "docs", "plain"])
        XCTAssertEqual(works.filter(CompletedFilter.pullRequests.includes).map(\.id), ["delivery"])
        XCTAssertEqual(works.filter(CompletedFilter.tickets.includes).map(\.id), ["delivery"])
        XCTAssertEqual(works.filter(CompletedFilter.unlinked.includes).map(\.id), ["plain"])
    }

    func testSearchMatchesAcrossTitleReposTicketsAndPRs() {
        var delivery = Work(id: "delivery", summary: "Ship résumé fixes", status: Status.completed)
        delivery.repos = [WorkRepo(name: "service-api", prs: [PR(number: 21, title: "Handle expiry", url: "https://github.com/acme/service-api/pull/21")])]
        delivery.tickets = [Ticket(key: "APP-41", title: "Fix sign in")]
        delivery.linkedPrs = [PR(repo: "acme/client", number: 90, url: "https://github.com/acme/client/pull/90")]
        let plain = Work(id: "plain", summary: "Clean up", status: Status.completed)
        let works = [delivery, plain]

        for query in ["resume", "service-api", "app-41", "Fix sign in", "expiry", "#21", "acme/client", "app-41 #90"] {
            XCTAssertEqual(CompletedFilter.matching(works, query: query).map(\.id), ["delivery"], query)
        }
        XCTAssertEqual(CompletedFilter.matching(works, query: "  ").map(\.id), ["delivery", "plain"])
        XCTAssertTrue(CompletedFilter.matching(works, query: "APP-41 missing").isEmpty)
    }

    func testNewestFirstPlacesMissingDatesLast() {
        let undated = Work(id: "undated", summary: "", status: Status.completed)
        let older = Work(id: "older", summary: "", status: Status.completed, completed: 10)
        let recent = Work(id: "recent", summary: "", status: Status.completed, completed: 20)
        XCTAssertEqual(CompletedFilter.newestFirst([older, undated, recent]).map(\.id), ["recent", "older", "undated"])
    }
}
