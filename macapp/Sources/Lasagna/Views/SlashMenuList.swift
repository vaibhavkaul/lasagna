import SwiftUI

/// The "/" menu above the composer: each command's name, what it does and
/// where it comes from, with the highlighted row kept in view.
struct SlashMenuList: View {
    let items: [SlashCommand]
    let selected: Int
    let choose: (SlashCommand) -> Void

    static let rowHeight: CGFloat = 44

    var body: some View {
        ScrollViewReader { proxy in
            ScrollView {
                LazyVStack(spacing: 2) {
                    ForEach(Array(items.enumerated()), id: \.element.id) { i, c in
                        Button { choose(c) } label: { SlashMenuRow(command: c, on: i == selected) }
                            .buttonStyle(.plain)
                            .accessibilityElement(children: .combine)
                            .accessibilityAddTraits(i == selected ? .isSelected : [])
                            .id(c.id)
                    }
                }
                .padding(6)
            }
            .scrollIndicators(.never)
            .frame(height: min(CGFloat(items.count), 8) * (Self.rowHeight + 2) + 12)
            .onChange(of: selected) { _, i in
                if items.indices.contains(i) { proxy.scrollTo(items[i].id) }
            }
        }
        .surface(Palette.card, radius: 14)
        .shadow(color: .black.opacity(0.1), radius: 10, y: 4)
    }
}

struct SlashMenuRow: View {
    let command: SlashCommand
    let on: Bool
    @State private var hovering = false

    var body: some View {
        HStack(spacing: 10) {
            Text(command.token)
                .font(.ui(size: 13, weight: .semibold, design: .monospaced))
                .foregroundStyle(Palette.text)
                .lineLimit(1)
                .layoutPriority(1)
            Text(command.description ?? "")
                .font(.ui(size: 12))
                .foregroundStyle(Palette.muted)
                .lineLimit(1)
                .truncationMode(.tail)
            Spacer(minLength: 8)
            if command.opensTerminal {
                Label("terminal", systemImage: "terminal")
                    .font(.ui(size: 11))
                    .foregroundStyle(Palette.faint)
                    .help("Opens its own screen: the app shows the terminal after sending it")
            }
            Text(command.source ?? "")
                .font(.ui(size: 11, weight: .medium))
                .foregroundStyle(Palette.muted)
                .padding(.horizontal, 7)
                .frame(height: 18)
                .background(Palette.raised, in: Pill())
                .lineLimit(1)
        }
        .padding(.horizontal, 10)
        .frame(height: SlashMenuList.rowHeight)
        .background(on ? Palette.selected : hovering ? Palette.hover : .clear,
                    in: RoundedRectangle(cornerRadius: Theme.r(9), style: .continuous))
        .overlay {
            if on {
                RoundedRectangle(cornerRadius: Theme.r(9), style: .continuous).strokeBorder(Palette.border)
            }
        }
        .contentShape(Rectangle())
        .onHover { hovering = $0 }
    }
}
