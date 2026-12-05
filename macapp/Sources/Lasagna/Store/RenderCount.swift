import Foundation

/// How many times each instrumented view's body ran, in debug builds only:
/// the performance tests read it to catch views that redraw on changes
/// they don't show. A release build counts nothing.
enum RenderCount {
    #if DEBUG
    nonisolated(unsafe) static var counts: [String: Int] = [:]

    static func hit(_ name: String) { counts[name, default: 0] += 1 }

    static func reset() { counts = [:] }
    #else
    @inline(__always) static func hit(_ name: String) {}
    #endif
}
