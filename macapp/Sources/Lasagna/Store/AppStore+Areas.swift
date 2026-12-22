import AppKit

/// The area editor in the sidebar: a new area (moving a dropped work in on
/// create), or an area being changed.
struct AreaEditing: Hashable {
    /// The area being changed; nil makes a new one.
    var id: String?
    /// The work to move into a new area once made.
    var work: String?
}

/// Work areas: the sidebar's named, coloured groups.
extension AppStore {
    func applyAreas(_ a: Areas) {
        if a != areas { areas = a }
    }

    func loadAreas() async {
        if let a = try? await client.areas() { applyAreas(a) }
    }

    /// Makes an area, moving a work in when given. New work starts there
    /// next.
    func newArea(name: String, color: String, work: String?) {
        run {
            let before = Set(self.areas.list.map(\.id))
            let a = try await self.client.newArea(NewAreaRequest(name: name, color: color, work: work))
            self.applyAreas(a)
            if let made = a.list.first(where: { !before.contains($0.id) }) { self.newWorkArea = made.id }
        }
    }

    /// Opens the area editor: for a new area (moving `work` in once made)
    /// or for the area given.
    func openAreaEditor(area: String? = nil, work: String? = nil) {
        areaEditor = AreaEditing(id: area, work: work)
    }

    // MARK: dragging

    /// Starts dragging a work: the item the drag carries, which tells
    /// the store when the drag ends, dropped or not.
    func dragItem(work id: String) -> NSItemProvider {
        draggingWork = id
        draggingArea = nil
        return dragItem(work(id)?.summary ?? id)
    }

    /// Starts dragging an area by its header.
    func dragItem(area id: String) -> NSItemProvider {
        draggingArea = id
        draggingWork = nil
        return dragItem(areas.list.first { $0.id == id }?.name ?? id)
    }

    private func dragItem(_ text: String) -> NSItemProvider {
        let item = SidebarDragItem(object: text as NSString)
        item.ended = { [weak self] in self?.endDrag() }
        return item
    }

    func endDrag() {
        if draggingWork != nil { draggingWork = nil }
        if draggingArea != nil { draggingArea = nil }
        if dropSpot != nil { dropSpot = nil }
    }

    func editArea(_ id: String, _ req: EditAreaRequest) {
        run { self.applyAreas(try await self.client.editArea(id, req)) }
    }

    func setAreaCollapsed(_ id: String, _ collapsed: Bool) {
        // Shown at once; the daemon's answer agrees.
        if let i = areas.areas?.firstIndex(where: { $0.id == id }) { areas.areas?[i].collapsed = collapsed }
        editArea(id, EditAreaRequest(collapsed: collapsed))
    }

    func deleteArea(_ id: String) {
        run { self.applyAreas(try await self.client.deleteArea(id)) }
    }

    /// Moves an area to before another, or to the end.
    func moveArea(_ id: String, before: String?) {
        var ids = areas.list.map(\.id).filter { $0 != id }
        ids.insert(id, at: before.flatMap { ids.firstIndex(of: $0) } ?? ids.count)
        guard ids != areas.list.map(\.id) else { return }
        run { self.applyAreas(try await self.client.orderAreas(ids)) }
    }

    /// Puts a work in an area ("" is Unsorted), before another work there,
    /// or last.
    func placeWork(_ id: String, area: String, before: String?) {
        guard before != id else { return }
        run { self.applyAreas(try await self.client.placeWork(id, area: area, before: before)) }
    }

    /// The sidebar's groups below the pinned works: Unsorted first, then
    /// the areas, each with its works' ids in order.
    var areaGroups: [AreaGroup] {
        areas.groups(Array(sidebarIDs.dropFirst(pinnedIDs.count)))
    }
}

/// Where a dragged work or area would land, for the blue line.
struct DropSpot: Equatable {
    enum Kind { case work, area, newArea }
    var kind: Kind
    /// For a work, the area it goes in; for an area, the one it goes
    /// before ("" is last).
    var area = ""
    /// For a work, the work it goes before; nil is last.
    var before: String?
}

/// What a sidebar drag carries. SwiftUI says nothing when a drag ends
/// without a drop; the item going away does.
final class SidebarDragItem: NSItemProvider {
    var ended: (@MainActor () -> Void)?

    deinit {
        guard let ended else { return }
        DispatchQueue.main.async { MainActor.assumeIsolated { ended() } }
    }
}
