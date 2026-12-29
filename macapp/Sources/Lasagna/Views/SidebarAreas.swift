import SwiftUI
import UniformTypeIdentifiers

/// The sidebar's works below the pinned ones: Unsorted (when it has
/// works), then each area, then the new area editor or, while a work is
/// dragged, a place to drop it for a new area.
///
/// The whole list is one drop target. Its boxes, headers and tiles
/// report their frames, and where a drop lands is worked out from those
/// (DropFrame.spot): drop targets nested in each tile were unreliable.
struct AreaList: View {
    @Environment(AppStore.self) private var store
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    /// The list's frames, kept out of observation: a layout pass
    /// doesn't redraw the list.
    @State private var frames = DropFrames()
    /// Group the works by priority (Now, Next, Later) instead of by area.
    @AppStorage("sidebarByPriority") private var byPriority = false
    let pageOpen: Bool

    var body: some View {
        let spot = store.dropSpot
        let dragging = store.dragOverList
        VStack(spacing: 10) {
            GroupingSwitch(byPriority: $byPriority)
            let shop = store.sidebarWorkshop(byPriority: byPriority)
            if !shop.isEmpty { WorkshopSection(groups: shop, pageOpen: pageOpen) }
            if byPriority {
                ForEach(store.priorityGroups) { g in
                    // Backlog shows only when it has works, or for a drop.
                    if g.id != "p:" || !g.ids.isEmpty || (dragging && store.draggingWork != nil) {
                        PriorityBox(groupID: g.id, ids: g.ids, pageOpen: pageOpen)
                    }
                }
            } else {
                ForEach(store.areaGroups) { g in
                    VStack(spacing: 4) {
                        if spot == DropSpot(kind: .area, area: g.id), !g.id.isEmpty { DropLine() }
                        if let e = store.areaEditor, e.id == g.id, !g.id.isEmpty {
                            AreaEditor(editing: e).id(e)
                        } else if !g.id.isEmpty || !g.ids.isEmpty || (dragging && store.draggingWork != nil) {
                            AreaBox(areaID: g.id, ids: g.ids, pageOpen: pageOpen)
                        }
                    }
                }
            }
            if spot == DropSpot(kind: .area) { DropLine() }
            if let e = store.areaEditor, e.id == nil {
                AreaEditor(editing: e).id(e)
            } else if dragging {
                NewAreaTarget().dropFrame(.newArea, area: "")
            }
        }
        .coordinateSpace(name: DropFrame.space)
        .onPreferenceChange(DropFrame.Key.self) { frames.list = $0 }
        .onDrop(of: [.text], delegate: SidebarDrop(store: store, frames: frames))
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
            Group {
                if let area {
                    // Drag an area by its header to move it.
                    header(area, color: color, collapsed: collapsed).onDrag { store.dragItem(area: area.id) }
                } else {
                    header(nil, color: color, collapsed: collapsed)
                }
            }
            .dropFrame(.header, area: areaID)
            if !collapsed {
                ForEach(store.workshopProjects.nested(ids), id: \.self) { id in tile(id) }
                if ids.isEmpty && area != nil {
                    Text("Drag tasks here, or start a new task while this area is open")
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
        .dropFrame(.box, area: areaID)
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
            .accessibilityLabel("\(area?.name ?? "Unsorted"), \(ids.count) tasks")
            .accessibilityHint(collapsed ? "Shows its tasks" : "Hides its tasks")
            if let area {
                IconButton(symbol: "ellipsis", help: "Edit area") { store.openAreaEditor(area: area.id) }
                    .accessibilityLabel("Edit area")
            }
        }
        .contentShape(Rectangle())
    }

    @ViewBuilder private func tile(_ id: String) -> some View {
        if let p = store.workshopProjects.parent(of: id)?.project, ids.contains(p.id) {
            SubtaskRow(id: id, projectID: p.id, pageOpen: pageOpen)
        } else {
            workTile(id)
        }
    }

    private func workTile(_ id: String) -> some View {
        let inWindow = store.isPoppedOut(id)
        return SidebarRow(id: id, selected: !inWindow && id == store.selectedID && !pageOpen, inWindow: inWindow)
            .overlay(alignment: .top) {
                if store.dropSpot == DropSpot(kind: .work, area: areaID, before: id) {
                    DropLine().padding(.horizontal, 6).offset(y: -2)
                }
            }
            .opacity(store.dragOverList && store.draggingWork == id ? 0.35 : 1)
            .onDrag { store.dragItem(work: id) }
            .dropFrame(.tile(id), area: areaID)
    }
}

/// The tasks the workshop has picked up, apart from the ones you run
/// yourself: a row per project or task, a project's subtasks in one line
/// each under it.
struct WorkshopSection: View {
    @Environment(AppStore.self) private var store
    @AppStorage("workshopSectionCollapsed") private var collapsed = false
    let groups: [AreaGroup]
    let pageOpen: Bool

    var body: some View {
        let all = groups.flatMap { [$0.id] + $0.ids }
        let working = all.filter { store.work($0)?.isWorking == true }.count
        VStack(alignment: .leading, spacing: 2) {
            Button { collapsed.toggle() } label: {
                HStack(spacing: 8) {
                    Image(systemName: "hammer.fill").font(.ui(size: 11)).foregroundStyle(Shop.wood)
                    Text("Workshop").font(.ui(size: 13, weight: .semibold)).foregroundStyle(Palette.text)
                    Text(working > 0 ? "\(working) working" : "\(all.count)")
                        .font(.ui(size: 12)).foregroundStyle(Palette.muted)
                    Spacer(minLength: 4)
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
            .accessibilityLabel("Workshop, \(all.count) tasks")
            .accessibilityHint(collapsed ? "Shows its tasks" : "Hides its tasks")
            if !collapsed {
                ForEach(groups) { g in
                    let inWindow = store.isPoppedOut(g.id)
                    SidebarRow(id: g.id, selected: !inWindow && g.id == store.selectedID && !pageOpen, inWindow: inWindow)
                        .opacity(store.dragOverList && store.draggingWork == g.id ? 0.35 : 1)
                        .onDrag { store.dragItem(work: g.id) }
                    ForEach(g.ids, id: \.self) { SubtaskRow(id: $0, projectID: g.id, pageOpen: pageOpen) }
                }
            }
        }
        .padding(EdgeInsets(top: 4, leading: 4, bottom: 6, trailing: 4))
        .background(Shop.wood.opacity(0.1), in: RoundedRectangle(cornerRadius: 14))
        .overlay(RoundedRectangle(cornerRadius: 14).strokeBorder(Shop.wood.opacity(0.4)))
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Workshop")
    }
}

/// A project's subtask in one line: its stage's dot, key and title. It
/// moves with its project, so it isn't dragged by itself.
struct SubtaskRow: View {
    @Environment(AppStore.self) private var store
    @State private var hovering = false
    let id: String
    let projectID: String
    let pageOpen: Bool

    var body: some View {
        if let w = store.work(id) {
            let name = TaskName(w.summary, key: store.workshopProjects.parent(of: id)?.subtask.key ?? "")
            let stage = store.boardStage(w)
            let waits = store.needs(id) != nil
            let selected = id == store.selectedID && !pageOpen && !store.isPoppedOut(id)
            HStack(spacing: 7) {
                Circle().fill(waits ? Palette.warning : stage.color).frame(width: 6, height: 6)
                    .opacity(stage == .queued && !waits ? 0.5 : 1)
                if !name.key.isEmpty { Text(name.key).font(.ui(size: 11, design: .monospaced)).foregroundStyle(Palette.muted).fixedSize() }
                Text(name.text).font(.ui(size: 12, weight: w.isWorking ? .semibold : .regular))
                    .foregroundStyle(stage == .queued ? Palette.muted : Palette.text2)
                    .lineLimit(1)
                Spacer(minLength: 0)
            }
            .padding(.leading, 20).padding(.trailing, 8)
            .frame(height: 26)
            .background(selected ? Palette.selected : hovering ? Palette.hover : .clear, in: RoundedRectangle(cornerRadius: 7))
            .contentShape(Rectangle())
            .overlay(alignment: .leading) {
                Rectangle().fill(AreaColor.color(Projects.color(of: projectID))).frame(width: 2).padding(.leading, 8)
            }
            .onHover { hovering = $0 }
            .onTapGesture {
                if NSEvent.modifierFlags.contains(.command) { store.popOut(id) } else { store.select(id) }
            }
            .contextMenu { WorkMenu(work: w) }
            .help("\(w.summary)\n\(waits ? "Needs you" : stage.title)")
            .accessibilityElement(children: .combine)
            .accessibilityAddTraits(selected ? [.isButton, .isSelected] : .isButton)
            .accessibilityValue(waits ? "Needs you" : stage.title)
        }
    }
}

/// Switches the sidebar between grouping works by area and by priority.
struct GroupingSwitch: View {
    @Binding var byPriority: Bool

    var body: some View {
        HStack(spacing: 2) {
            option("By area", on: !byPriority) { byPriority = false }
            option("By priority", on: byPriority) { byPriority = true }
        }
        .padding(2)
        .background(Palette.hover, in: Capsule())
        .frame(maxWidth: .infinity, alignment: .leading)
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Group tasks")
    }

    private func option(_ title: String, on: Bool, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            Text(title)
                .font(.ui(size: 12, weight: on ? .semibold : .regular))
                .foregroundStyle(on ? Palette.text : Palette.muted)
                .padding(.horizontal, 10)
                .frame(height: 24)
                .background(on ? Palette.sidebar : .clear, in: Capsule())
                .contentShape(Capsule())
        }
        .buttonStyle(.plain)
        .accessibilityAddTraits(on ? .isSelected : [])
    }
}

/// One priority's box when the sidebar groups by priority: Now, Next,
/// Later, or Backlog (no priority). Its works keep the areas' order and show their
/// area. Drop a work on it to give the work that priority.
struct PriorityBox: View {
    @Environment(AppStore.self) private var store
    /// The groups that are folded, comma separated. Later starts folded.
    @AppStorage("priorityCollapsed") private var folded = "p:later"
    let groupID: String
    let ids: [String]
    let pageOpen: Bool

    var body: some View {
        let priority = Priority.of(group: groupID) ?? nil
        let color = priority?.color ?? AreaColor.color("#8b8b90")
        let title = priority?.title ?? "Backlog"
        let collapsed = folded.split(separator: ",").contains(Substring(groupID))
        let over = store.dropSpot?.kind == .work && store.dropSpot?.area == groupID
        VStack(alignment: .leading, spacing: 2) {
            Button { toggle(collapsed) } label: {
                HStack(spacing: 8) {
                    Text(title)
                        .font(.ui(size: 13, weight: .semibold))
                        .foregroundStyle(priority == nil ? Palette.muted : color)
                    Text("\(ids.count)")
                        .font(.ui(size: 12))
                        .foregroundStyle(Palette.faint)
                    Spacer(minLength: 4)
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
            .accessibilityLabel("\(title), \(ids.count) tasks")
            .dropFrame(.header, area: groupID)
            if !collapsed {
                ForEach(store.workshopProjects.nested(ids), id: \.self) { id in tile(id) }
                if ids.isEmpty {
                    Text(priority == .now ? "Drag here what you're doing now" : "Drag tasks here")
                        .font(.ui(size: 12))
                        .foregroundStyle(Palette.muted)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(12)
                        .overlay(RoundedRectangle(cornerRadius: 8).strokeBorder(color.opacity(0.25), style: StrokeStyle(lineWidth: 1, dash: [4, 3])))
                        .padding(.horizontal, 6)
                        .padding(.bottom, 4)
                }
            }
        }
        .padding(EdgeInsets(top: 4, leading: 4, bottom: 6, trailing: 4))
        .background(color.opacity(over ? 0.16 : 0.08), in: RoundedRectangle(cornerRadius: 14))
        .overlay(RoundedRectangle(cornerRadius: 14).strokeBorder(color.opacity(over ? 0.6 : 0.25)))
        .dropFrame(.box, area: groupID)
        .accessibilityElement(children: .contain)
        .accessibilityLabel(title)
    }

    private func toggle(_ collapsed: Bool) {
        var list = folded.split(separator: ",").map(String.init).filter { $0 != groupID }
        if !collapsed { list.append(groupID) }
        folded = list.joined(separator: ",")
    }

    private func tile(_ id: String) -> some View {
        let inWindow = store.isPoppedOut(id)
        return SidebarRow(id: id, selected: !inWindow && id == store.selectedID && !pageOpen, inWindow: inWindow, byPriority: true)
            .opacity(store.dragOverList && store.draggingWork == id ? 0.35 : 1)
            .onDrag { store.dragItem(work: id) }
            .dropFrame(.tile(id), area: groupID)
    }
}

/// "Priority" in a work's right-click menu: Now, Next, Later, or Backlog.
struct PriorityMenuItems: View {
    @Environment(AppStore.self) private var store
    let work: Work

    var body: some View {
        let current = store.areas.priority(of: work.id)
        Menu("Priority") {
            ForEach(Priority.allCases) { p in
                Toggle(p.title, isOn: Binding(get: { current == p }, set: { _ in store.setPriority(work.id, p) }))
            }
            Divider()
            Button("Backlog") { store.setPriority(work.id, nil) }
                .disabled(current == nil)
        }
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
    }
}

/// A part of the area list a drop can land on, and where it is in the
/// list.
struct DropFrame: Equatable {
    enum Kind: Equatable {
        case box, header, newArea
        case tile(String)
    }
    var kind: Kind
    /// The area it belongs to; "" is Unsorted.
    var area: String
    var rect: CGRect

    static let space = "areaList"

    struct Key: PreferenceKey {
        static let defaultValue: [DropFrame] = []
        static func reduce(value: inout [DropFrame], nextValue: () -> [DropFrame]) { value += nextValue() }
    }

    /// Where a dragged work lands at a point: before the first tile whose
    /// middle is below it, last in the area when on its header or below
    /// its tiles, or a new area on the new area target. Nil between boxes.
    static func spot(forWork point: CGPoint, in frames: [DropFrame]) -> DropSpot? {
        if frames.contains(where: { $0.kind == .newArea && $0.rect.contains(point) }) { return DropSpot(kind: .newArea) }
        guard let box = frames.first(where: { $0.kind == .box && $0.rect.contains(point) }) else { return nil }
        if frames.contains(where: { $0.kind == .header && $0.area == box.area && $0.rect.contains(point) }) {
            return DropSpot(kind: .work, area: box.area)
        }
        let tiles = frames.compactMap { f -> (String, CGRect)? in
            if case .tile(let id) = f.kind, f.area == box.area { return (id, f.rect) }
            return nil
        }.sorted { $0.1.minY < $1.1.minY }
        let before = tiles.first { point.y < $0.1.midY }?.0
        return DropSpot(kind: .work, area: box.area, before: before)
    }

    /// Where a dragged area lands: before the box it's over (first when
    /// over Unsorted), or last on the new area target.
    static func spot(forArea point: CGPoint, in frames: [DropFrame], firstArea: String?) -> DropSpot? {
        if frames.contains(where: { $0.kind == .newArea && $0.rect.contains(point) }) { return DropSpot(kind: .area) }
        guard let box = frames.first(where: { $0.kind == .box && $0.rect.contains(point) }) else { return nil }
        return DropSpot(kind: .area, area: box.area.isEmpty ? firstArea ?? "" : box.area)
    }
}

/// The area list's frames, as last laid out.
final class DropFrames {
    var list: [DropFrame] = []
}

extension View {
    /// Reports this view's frame in the area list, for drops.
    func dropFrame(_ kind: DropFrame.Kind, area: String) -> some View {
        background(GeometryReader { g in
            Color.clear.preference(key: DropFrame.Key.self,
                                   value: [DropFrame(kind: kind, area: area, rect: g.frame(in: .named(DropFrame.space)))])
        })
    }
}

/// Drops anywhere on the area list. A work dropped on a tile goes before
/// it, or after it in its lower half; on an area's header or below its
/// works, last in it; on the new area target, into a new area. An area
/// dropped on another goes before it.
struct SidebarDrop: DropDelegate {
    let store: AppStore
    let box: DropFrames
    private var frames: [DropFrame] { box.list }

    init(store: AppStore, frames: DropFrames) {
        self.store = store
        box = frames
    }

    private func spot(_ info: DropInfo) -> DropSpot? {
        if store.draggingArea != nil {
            return DropFrame.spot(forArea: info.location, in: frames, firstArea: store.areas.list.first?.id)
        }
        guard store.draggingWork != nil else { return nil }
        return DropFrame.spot(forWork: info.location, in: frames)
    }

    func validateDrop(info: DropInfo) -> Bool { store.draggingWork != nil || store.draggingArea != nil }

    func dropEntered(info: DropInfo) {
        store.dragOverList = true
        show(info)
    }

    func dropUpdated(info: DropInfo) -> DropProposal? {
        show(info)
        return DropProposal(operation: .move)
    }

    func dropExited(info: DropInfo) {
        store.dragOverList = false
        store.dropSpot = nil
    }

    private func show(_ info: DropInfo) {
        let s = spot(info)
        if store.dropSpot != s { store.dropSpot = s }
    }

    func performDrop(info: DropInfo) -> Bool {
        let s = spot(info)
        let (work, area) = (store.draggingWork, store.draggingArea)
        let text = store.dragText
        store.endDrag()
        guard let s, let provider = info.itemProviders(for: [.text]).first else { return false }
        // Only the drag this list started: text dragged in from elsewhere
        // isn't a work.
        _ = provider.loadObject(ofClass: NSString.self) { obj, _ in
            guard (obj as? String) == text else { return }
            DispatchQueue.main.async {
                switch s.kind {
                case .area:
                    if let area, area != s.area { store.moveArea(area, before: s.area.isEmpty ? nil : s.area) }
                case .newArea:
                    if let work { store.openAreaEditor(work: work) }
                case .work:
                    guard let work else { return }
                    if let p = Priority.of(group: s.area) {
                        // Grouped by priority: the box it's dropped on.
                        store.setPriority(work, p)
                        return
                    }
                    store.placeWork(work, area: s.area, before: s.before)
                    // Dropped among works of another priority: it takes
                    // theirs, so it stays where it was dropped.
                    if let b = s.before, b != work, store.areas.priority(of: b) != store.areas.priority(of: work) {
                        store.setPriority(work, store.areas.priority(of: b))
                    }
                }
            }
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
                TextField("Name", text: $name, prompt: Text("Billing release, Infra, Personal...").foregroundStyle(Palette.faint))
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
                // Wrap the colours when the sidebar is narrow.
                LazyVGrid(columns: [GridItem(.adaptive(minimum: 28, maximum: 34), spacing: 2, alignment: .leading)],
                          alignment: .leading, spacing: 4) {
                    ForEach(Array(AreaColor.all.enumerated()), id: \.element.hex) { entry in
                        let c = entry.element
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
                    .help("Its tasks go to Unsorted")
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
        }
        // Set in onAppear, focus doesn't take on macOS: the field isn't in
        // the window yet. Ask again once it is.
        .task {
            try? await Task.sleep(for: .milliseconds(50))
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
