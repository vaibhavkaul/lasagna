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

    /// Starts dragging a work: the item the drag carries. Whatever an
    /// earlier drag left behind is cleared.
    func dragItem(work id: String) -> NSItemProvider {
        startDrag(work: id, area: nil, text: work(id)?.summary ?? id)
    }

    /// Starts dragging an area by its header.
    func dragItem(area id: String) -> NSItemProvider {
        startDrag(work: nil, area: id, text: areas.list.first { $0.id == id }?.name ?? id)
    }

    private func startDrag(work: String?, area: String?, text: String) -> NSItemProvider {
        endDrag()
        draggingWork = work
        draggingArea = area
        dragText = text
        return NSItemProvider(object: text as NSString)
    }

    /// Ends a drag: on a drop, or when the next one starts. A drag
    /// let go elsewhere leaves only draggingWork set, which shows nothing
    /// once it has left the list.
    func endDrag() {
        if draggingWork != nil { draggingWork = nil }
        if draggingArea != nil { draggingArea = nil }
        if dropSpot != nil { dropSpot = nil }
        if dragOverList { dragOverList = false }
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

    /// Sets a work's priority (nil clears it). Shown at once; the daemon's
    /// answer agrees.
    func setPriority(_ id: String, _ p: Priority?) {
        guard areas.priority(of: id) != p else { return }
        var place = areas.place(id)
        place.priority = p?.rawValue
        if areas.places == nil { areas.places = [:] }
        areas.places?[id] = place
        run { self.applyAreas(try await self.client.prioritizeWork(id, p)) }
    }

    /// The sidebar's groups below the pinned works: Unsorted first, then
    /// the areas, each with its works' ids in order.
    /// The workshop's tasks are in their project's area, or in the
    /// Workshop section when they have none.
    var areaGroups: [AreaGroup] {
        let shop = Set(sidebarWorkshop(byPriority: false).flatMap { [$0.id] + $0.ids })
        return workshopProjects.follow(areas).groups(belowPinned.filter { !shop.contains($0) })
    }

    /// The same works grouped by priority: Now, Next, Later, Backlog.
    var priorityGroups: [AreaGroup] {
        let shop = Set(sidebarWorkshop(byPriority: true).flatMap { [$0.id] + $0.ids })
        return areas.priorityGroups(belowPinned.filter { !shop.contains($0) })
    }

    private var belowPinned: [String] { Array(sidebarIDs.dropFirst(pinnedIDs.count)) }

    /// The sidebar's Workshop section: each project or task the workshop
    /// has, with its subtasks. By area, one in an area is shown there
    /// instead.
    func sidebarWorkshop(byPriority: Bool) -> [AreaGroup] {
        let known = Set(areas.list.map(\.id))
        let placed = workshopProjects.follow(areas)
        let ids = belowPinned.filter {
            stages.of($0) != nil && (byPriority || !known.contains(placed.area(of: $0)))
        }
        let here = Set(ids)
        return ids.compactMap { id in
            if let p = workshopProjects.parent(of: id)?.project, here.contains(p.id) { return nil }
            let subs = (workshopProjects.of(id)?.subtasks ?? []).compactMap { $0.isLinked ? nil : $0.workId }
            return AreaGroup(id: id, ids: subs.filter(here.contains))
        }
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
