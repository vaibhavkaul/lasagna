extension Optional where Wrapped == String {
    /// The string, or nil when it's missing or empty.
    var nonEmpty: String? {
        guard let s = self, !s.isEmpty else { return nil }
        return s
    }
}
