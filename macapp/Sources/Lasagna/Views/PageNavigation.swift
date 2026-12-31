import SwiftUI

/// Shared by the main window pages so switching pages keeps the header,
/// navigation column and search field in the same place.
struct PageNavigation<Sidebar: View, Detail: View>: View {
    let title: String
    let prompt: String
    @Binding var query: String
    var backTitle: String? = nil
    let back: () -> Void
    let submit: () -> Void
    @ViewBuilder let sidebar: () -> Sidebar
    @ViewBuilder let detail: () -> Detail

    var body: some View {
        VStack(spacing: 0) {
            PageHeader(title: title, prompt: prompt, query: $query, backTitle: backTitle,
                       back: back, submit: submit)
            Palette.border.frame(height: 1)
            GeometryReader { proxy in
                HStack(spacing: 0) {
                    ScrollView {
                        sidebar()
                            .padding(.horizontal, 12)
                            .padding(.vertical, 22)
                    }
                    .frame(width: proxy.size.width < 760 ? 178 : 196)
                    Palette.border.frame(width: 1)
                    detail()
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                        .tint(Palette.accent)
                }
            }
        }
        .font(.ui(size: 13))
        .foregroundStyle(Palette.text)
        .background(Palette.canvas)
    }
}

private struct PageHeader: View {
    @Environment(AppStore.self) private var store
    @FocusState private var searching: Bool
    let title: String
    let prompt: String
    @Binding var query: String
    let backTitle: String?
    let back: () -> Void
    let submit: () -> Void

    var body: some View {
        HStack(spacing: 12) {
            if store.sidebarCollapsed {
                Spacer().frame(width: 60)
                IconButton(symbol: "sidebar.left", help: "Show Sidebar (⌃⌘S)") { store.toggleSidebar() }
            }
            Button(action: back) {
                Label(backTitle ?? (store.previousPage == .work ? "Back to tasks" : "Back to \(store.previousPage.title)"),
                      systemImage: "chevron.left")
                    .frame(height: 30)
                    .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .keyboardShortcut(!store.showSwitcher && (query.isEmpty || backTitle != nil) ? .cancelAction : nil)
            .help("Return to the previous page (Esc)")
            Palette.border.frame(width: 1, height: 18)
            Text(title)
                .accessibilityAddTraits(.isHeader)
                .font(.ui(size: 16, weight: .semibold))
                .foregroundStyle(Palette.text)
            Spacer()
            HStack(spacing: 7) {
                Image(systemName: "magnifyingglass")
                TextField(prompt, text: $query)
                    .textFieldStyle(.plain)
                    .focused($searching)
                    .foregroundStyle(Palette.text)
                    .onSubmit {
                        submit()
                        searching = false
                    }
                if !query.isEmpty {
                    Button { query = ""; searching = true } label: {
                        Image(systemName: "xmark.circle.fill")
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel("Clear search")
                }
            }
            .padding(.horizontal, 10)
            .frame(width: 205, height: 30)
            .background(Palette.card, in: RoundedRectangle(cornerRadius: Theme.r(8)))
            .overlay(RoundedRectangle(cornerRadius: Theme.r(8)).stroke(searching ? Palette.accent : .clear))
        }
        .foregroundStyle(Palette.muted)
        .frame(height: 58)
        .padding(.horizontal, 24)
        .onReceive(NotificationCenter.default.publisher(for: .focusPageSearch)) { _ in searching = true }
        .background {
            if !store.showSwitcher && !query.isEmpty && backTitle == nil {
                Button("Clear search") { query = "" }
                .keyboardShortcut(.cancelAction)
                .opacity(0)
                .accessibilityHidden(true)
            }
        }
    }
}

struct PageNavigationRow<Content: View>: View {
    let active: Bool
    let action: () -> Void
    @ViewBuilder let content: () -> Content
    @State private var hovered = false

    var body: some View {
        Button(action: action) {
            HStack(spacing: 10) {
                content()
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .fontWeight(active ? .semibold : .medium)
            .foregroundStyle(active ? Palette.accent : Palette.muted)
            .padding(.horizontal, 12)
            .frame(minHeight: 37)
            .background(active ? Palette.accent.opacity(0.14) : (hovered ? Palette.hover : .clear),
                        in: RoundedRectangle(cornerRadius: Theme.r(8)))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityAddTraits(active ? .isSelected : [])
        .onHover { hovered = $0 }
    }
}
