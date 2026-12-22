import SwiftUI
import UniformTypeIdentifiers

/// The sidebar's works below the pinned ones: Unsorted (when it has
/// works), then each area, then the new area editor or, while a work is
/// dragged, a place to drop it for a new area.
struct AreaList: View {
    @Environment(AppStore.self) private var store
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    let pageOpen: Bool

    var body: some View {
        let spot = store.dropSpot
        VStack(spacing: 10) {
            ForEach(store.areaGroups) { g in
                VStack(spacing: 4) {
                    if spot == DropSpot(kind: .area, area: g.id), !g.id.isEmpty { DropLine() }
                    if let e = store.areaEditor, e.id == g.id, !g.id.isEmpty {
                        AreaEditor(editing: e).id(e)
                    } else if !g.id.isEmpty || !g.ids.isEmpty || store.draggingWork != nil {
                        AreaBox(areaID: g.id, ids: g.ids, pageOpen: pageOpen)
                    }
                }
            }
            if spot == DropSpot(kind: .area) { DropLine() }
            if let e = store.areaEditor, e.id == nil {
                AreaEditor(editing: e).id(e)
            } else if store.draggingWork != nil || store.draggingArea != nil {
                NewAreaTarget()
            }
        }
        .animation(reduceMotion ? nil : .easeOut(duration: 0.12), value: spot)
    }
}

/// An area's rounded box, tinted with its colour: its name, count and
/// chevron on top, then its works. Unsorted is the same in grey, without
/// the ••• menu.
struct AreaBox: View {
    @Environment(AppStore.self) private var store
    @AppStorage("unsortedCollapsed") private var unsortedCollapsed = false
    let areaID: String
    let ids: [String]
    let pageOpen: Bool

    var body: some View {
        let area = store.areas.list.first { $0.id == areaID }
        let color = AreaColor.color(area?.color ?? "#8b8b90")
        let collapsed = area?.isCollapsed ?? unsortedCollapsed
        let spot = store.dropSpot
        let over = spot?.kind == .work && spot?.area == areaID
        VStack(alignment: .leading, spacing: 2) {
            if let area {
                // Drag an area by its header to move it.
                header(area, color: color, collapsed: collapsed).onDrag { store.dragItem(area: area.id) }
            } else {
                header(nil, color: color, collapsed: collapsed)
            }
            if !collapsed {
                ForEach(Array(ids.enumerated()), id: \.element) { i, id in
                    tile(id, next: i + 1 < ids.count ? ids[i + 1] : nil)
                }
                if ids.isEmpty && area != nil {
                    Text("Drag work here, or start new work while this area is open")
                        .font(.ui(size: 12))
                        .foregroundStyle(Palette.muted)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(12)
                        .overlay(RoundedRectangle(cornerRadius: 8).strokeBorder(color.opacity(0.25), style: StrokeStyle(lineWidth: 1, dash: [4, 3])))
                        .contentShape(Rectangle())
                        .onTapGesture { store.newWorkArea = areaID }
                        .padding(.horizontal, 6)
                        .padding(.bottom, 4)
                }
                if spot == DropSpot(kind: .work, area: areaID) { DropLine().padding(.horizontal, 10) }
            }
        }
        .padding(EdgeInsets(top: 4, leading: 4, bottom: 6, trailing: 4))
        .background(color.opacity(0.08), in: RoundedRectangle(cornerRadius: 14))
        .overlay(RoundedRectangle(cornerRadius: 14).strokeBorder(color.opacity(0.25)))
        .overlay(RoundedRectangle(cornerRadius: 16).strokeBorder(over ? color.opacity(0.2) : .clear, lineWidth: 2).padding(-2))
        // Dropped on the box but not on a work: last in the area.
        .onDrop(of: [.text], delegate: SidebarDrop(store: store, area: areaID))
        .accessibilityElement(children: .contain)
        .accessibilityLabel(area?.name ?? "Unsorted")
    }

    private func header(_ area: Area?, color: Color, collapsed: Bool) -> some View {
        let needs = collapsed ? ids.filter(store.waitingIDs.contains).count : 0
        return HStack(spacing: 4) {
            Button {
                if let area { store.setAreaCollapsed(area.id, !collapsed) } else { unsortedCollapsed.toggle() }
            } label: {
                HStack(spacing: 8) {
                    Text(area?.name ?? "Unsorted")
                        .font(.ui(size: 13, weight: .semibold))
                        .foregroundStyle(area == nil ? Palette.muted : color)
                        .lineLimit(1)
                    Text("\(ids.count)")
                        .font(.ui(size: 12))
                        .foregroundStyle(Palette.faint)
                    Spacer(minLength: 4)
                    if needs > 0 {
                        Text("\(needs) need\(needs == 1 ? "s" : "") you")
                            .font(.ui(size: 11, weight: .semibold))
                            .foregroundStyle(Palette.warning)
                            .padding(.horizontal, 7)
                            .padding(.vertical, 2)
                            .background(Palette.warning.opacity(0.15), in: Capsule())
                    }
                    Image(systemName: "chevron.down")
                        .font(.ui(size: 10, weight: .semibold))
                        .foregroundStyle(Palette.faint)
                        .rotationEffect(.degrees(collapsed ? -90 : 0))
                }
                .padding(.horizontal, 8)
                .frame(minHeight: 32)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityLabel("\(area?.name ?? "Unsorted"), \(ids.count) works")
            .accessibilityHint(collapsed ? "Shows its works" : "Hides its works")
            if let area {
                IconButton(symbol: "ellipsis", help: "Edit area") { store.openAreaEditor(area: area.id) }
                    .accessibilityLabel("Edit area")
            }
        }
        .contentShape(Rectangle())
    }

    private func tile(_ id: String, next: String?) -> some View {
        let inWindow = store.isPoppedOut(id)
        return SidebarRow(id: id, selected: !inWindow && id == store.selectedID && !pageOpen, inWindow: inWindow)
            .overlay(alignment: .top) {
                if store.dropSpot == DropSpot(kind: .work, area: areaID, before: id) {
                    DropLine().padding(.horizontal, 6).offset(y: -2)
                }
            }
            .opacity(store.draggingWork == id ? 0.35 : 1)
            .onDrag { store.dragItem(work: id) }
            .onDrop(of: [.text], delegate: SidebarDrop(store: store, area: areaID, tile: id, next: next))
    }
}

/// The blue line where a dragged work or area would land.
struct DropLine: View {
    var body: some View {
        Capsule().fill(AreaColor.color("#4c8dff")).frame(height: 2).accessibilityHidden(true)
    }
}

/// Shown at the list's end while a work is dragged: drop it here to make
/// an area for it.
struct NewAreaTarget: View {
    @Environment(AppStore.self) private var store

    var body: some View {
        let blue = AreaColor.color("#4c8dff")
        let over = store.dropSpot?.kind == .newArea
        HStack(spacing: 8) {
            Image(systemName: "plus").font(.ui(size: 12, weight: .semibold))
            Text(store.draggingWork != nil ? "Drop here for a new area" : "Drop here to move it last")
        }
        .font(.ui(size: 13))
        .foregroundStyle(Palette.text2)
        .frame(maxWidth: .infinity, minHeight: 44)
        .background(over ? blue.opacity(0.15) : .clear, in: RoundedRectangle(cornerRadius: 12))
        .overlay(RoundedRectangle(cornerRadius: 12).strokeBorder(blue, style: StrokeStyle(lineWidth: 1, dash: [4, 3])))
        .onDrop(of: [.text], delegate: SidebarDrop(store: store, area: nil))
    }
}

/// Drops in the sidebar. On a work tile: before it, or after it in its
/// lower half. On an area's box: last in it. On the new area target: opens
/// the editor with the work. An area dragged onto another goes before it.
struct SidebarDrop: DropDelegate {
    let store: AppStore
    /// The area dropped on; nil is the new area target.
    let area: String?
    var tile: String?
    var next: String?

    /// Where a drop here would land.
    private func spot(_ info: DropInfo) -> DropSpot? {
        if store.draggingArea != nil {
            // Unsorted is always first: an area dropped there goes first.
            let first = store.areas.list.first?.id ?? ""
            guard let area else { return DropSpot(kind: .area) }
            return DropSpot(kind: .area, area: area.isEmpty ? first : area)
        }
        guard store.draggingWork != nil else { return nil }
        guard let area else { return DropSpot(kind: .newArea) }
        guard let tile else { return DropSpot(kind: .work, area: area) }
        // A tile is about 64 points high: its lower half means after it.
        return DropSpot(kind: .work, area: area, before: info.location.y > 32 ? next : tile)
    }

    func validateDrop(info: DropInfo) -> Bool { store.draggingWork != nil || store.draggingArea != nil }

    func dropEntered(info: DropInfo) { show(info) }

    func dropUpdated(info: DropInfo) -> DropProposal? {
        show(info)
        return DropProposal(operation: .move)
    }

    func dropExited(info: DropInfo) {
        if store.dropSpot == spot(info) { store.dropSpot = nil }
    }

    private func show(_ info: DropInfo) {
        let s = spot(info)
        if store.dropSpot != s { store.dropSpot = s }
    }

    func performDrop(info: DropInfo) -> Bool {
        defer { store.endDrag() }
        guard let s = spot(info) else { return false }
        switch s.kind {
        case .area:
            if let a = store.draggingArea, a != s.area { store.moveArea(a, before: s.area.isEmpty ? nil : s.area) }
        case .newArea:
            if let w = store.draggingWork { store.openAreaEditor(work: w) }
        case .work:
            if let w = store.draggingWork { store.placeWork(w, area: s.area, before: s.before) }
        }
        return true
    }
}

/// Makes or changes an area in place: its name, one of eight colours and
/// a preview. Return saves, Escape cancels.
struct AreaEditor: View {
    @Environment(AppStore.self) private var store
    let editing: AreaEditing
    @State private var name = ""
    @State private var color = ""
    @FocusState private var focused: Bool

    var body: some View {
        let shown = color.isEmpty ? AreaColor.next(after: store.areas.list) : color
        let tint = AreaColor.color(shown)
        let preview = name.trimmingCharacters(in: .whitespacesAndNewlines)
        VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 8) {
                Text(editing.id == nil ? "New area" : "Edit area")
                    .font(.ui(size: 12, weight: .semibold))
                    .foregroundStyle(Palette.text2)
                Spacer(minLength: 8)
                Text(preview.isEmpty ? "New area" : preview)
                    .font(.ui(size: 13, weight: .semibold))
                    .foregroundStyle(tint)
                    .lineLimit(1)
            }
            VStack(alignment: .leading, spacing: 4) {
                Text("Name").font(.ui(size: 11)).foregroundStyle(Palette.muted)
                TextField("", text: $name, prompt: Text("Billing release, Infra, Personal...").foregroundStyle(Palette.faint))
                    .textFieldStyle(.plain)
                    .font(.ui(size: 14))
                    .focused($focused)
                    .onSubmit(save)
                    .onExitCommand { store.areaEditor = nil }
                    .padding(.horizontal, 10)
                    .frame(height: 34)
                    .background(Palette.input, in: RoundedRectangle(cornerRadius: 8))
                    .overlay(RoundedRectangle(cornerRadius: 8).strokeBorder(focused ? tint : Palette.border))
                    .accessibilityLabel("Name")
            }
            VStack(alignment: .leading, spacing: 6) {
                Text("Colour").font(.ui(size: 11)).foregroundStyle(Palette.muted)
                // Spread across the editor's width, however narrow the
                // sidebar is.
                HStack(spacing: 0) {
                    ForEach(Array(AreaColor.all.enumerated()), id: \.element.hex) { i, c in
                        if i > 0 { Spacer(minLength: 2) }
                        Button { color = c.hex } label: {
                            Circle()
                                .fill(AreaColor.color(c.hex))
                                .frame(width: 20, height: 20)
                                .padding(3)
                                .overlay(Circle().strokeBorder(c.hex == shown ? AreaColor.color(c.hex) : .clear, lineWidth: 2))
                        }
                        .buttonStyle(.plain)
                        .help(c.name)
                        .accessibilityLabel(c.name)
                        .accessibilityAddTraits(c.hex == shown ? .isSelected : [])
                    }
                }
            }
            if let w = editing.work {
                Text("Moves \u{201C}\(store.work(w)?.summary ?? w)\u{201D} into it")
                    .font(.ui(size: 12))
                    .foregroundStyle(Palette.text2)
                    .lineLimit(2)
            }
            HStack(spacing: 8) {
                if let id = editing.id {
                    Button("Delete area") {
                        store.areaEditor = nil
                        store.deleteArea(id)
                    }
                    .buttonStyle(LasagnaButton(kind: .quiet))
                    .foregroundStyle(Palette.danger)
                    .help("Its works go to Unsorted")
                }
                Spacer(minLength: 0)
                Button("Cancel") { store.areaEditor = nil }
                    .buttonStyle(LasagnaButton(kind: .quiet))
                Button(editing.id == nil ? "Create area" : "Save", action: save)
                    .buttonStyle(LasagnaButton(kind: .primary))
            }
        }
        .padding(12)
        .background(tint.opacity(0.08), in: RoundedRectangle(cornerRadius: 14))
        .overlay(RoundedRectangle(cornerRadius: 14).strokeBorder(tint.opacity(0.35)))
        .onAppear {
            if let id = editing.id, let a = store.areas.list.first(where: { $0.id == id }) {
                name = a.name
                color = a.color
            } else {
                color = AreaColor.next(after: store.areas.list)
            }
            focused = true
        }
    }

    private func save() {
        let n = name.trimmingCharacters(in: .whitespacesAndNewlines)
        let c = color.isEmpty ? AreaColor.next(after: store.areas.list) : color
        if let id = editing.id {
            store.editArea(id, EditAreaRequest(name: n.isEmpty ? nil : n, color: c))
        } else {
            store.newArea(name: n.isEmpty ? "New area" : n, color: c, work: editing.work)
        }
        store.areaEditor = nil
    }
}

/// "Move to Area" in a work's right-click menu: Unsorted, each area, and a
/// new one.
struct AreaMenuItems: View {
    @Environment(AppStore.self) private var store
    let work: Work

    var body: some View {
        let current = store.areas.area(of: work.id)
        Menu("Move to Area") {
            Button("Unsorted") { store.placeWork(work.id, area: "", before: nil) }
                .disabled(current.isEmpty)
            ForEach(store.areas.list) { a in
                Button(a.name) { store.placeWork(work.id, area: a.id, before: nil) }
                    .disabled(current == a.id)
            }
            Divider()
            Button("New Area…") { store.openAreaEditor(work: work.id) }
        }
    }
}
