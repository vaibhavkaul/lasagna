# Lasagna for Mac: development

The SwiftUI app in `Sources/Lasagna`, built with Swift Package Manager.

```sh
cd macapp
swift build --build-system native
swift test
```

## Snapshots

`SnapshotTests` draws the main views offscreen with `SampleData`, light and dark, in several themes. Without a folder it only checks they render; with one it keeps the PNGs so you can look at them:

```sh
LASAGNA_SNAPSHOTS=/tmp/lasagna-snaps swift test --filter SnapshotTests
```

## Performance benchmarks

`PerformanceTests` draws the real views offscreen against `StressFixture`: 200 works across this Mac and two joined machines, one work with a 5,000-item chat (Markdown, code blocks, tables, tool groups with box pills, takes and workflow cards), 10 teammates with avatars and 20 workflow rules. It times:

- the first render of the main window;
- switching works;
- one chat event and one status event, store update and redraw;
- a burst of 200 events delivered the way the event stream delivers them (longest main-thread block);
- a keystroke in the composer, which must redraw only the composer;
- scrolling the long chat, which must build only the rows coming into view;
- a live theme switch;
- opening three pop-out windows, and a chat event with them open;
- building one chat row of each kind.

```sh
swift test --filter PerformanceTests
# The numbers as a Markdown table too:
LASAGNA_PERF_OUT=/tmp/perf.md swift test --filter PerformanceTests
```

Each benchmark prints its time next to its budget. It fails only past three times the larger of its budget and its ceiling (what it took when it was written, for the few that can't get under budget offscreen), so a slow CI runner doesn't flake but a large regression fails the build. Debug builds run them; the times are higher than in a release build.

### Counting redraws

In debug builds the main views call `RenderCount.hit("Name")` at the top of `body`, and `RenderCount.counts` holds how often each ran. The benchmarks use it to check, for example, that a keystroke redraws only the composer and that a chat event for one work doesn't redraw another work's chat. Add a line to a view's `body` to count it. Release builds count nothing.

### Keeping it fast

What the benchmarks taught, for new views:

- Read the narrowest thing you show. `store.work(id)`, `store.thread(id)`, `store.prompt(id)`, `store.box(id)` and `store.lastActive(id)` read one work's slot, so a view redraws only when that work changes. `store.state` and `store.works` redraw on any change at all.
- Lists in a lazy stack need one view per row (wrap a row's parts in a `VStack` or a view of its own), or SwiftUI builds every row to count them.
- Don't hold a whole chat in a view or a closure SwiftUI keeps (a `ScrollViewReader` body, an `onAppear`): it compares them item by item on every update. Pass the few values the view needs.
- Don't build menus nobody can see yet: the per-message take menu is made on hover.
- Work out derived lists once per change, not in `body` (`ChatRows`, `MarkdownCache`, the store's sidebar ids).
