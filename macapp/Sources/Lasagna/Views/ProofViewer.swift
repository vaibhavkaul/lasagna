import SwiftUI

extension VerifyRuns.Word {
    var text: String {
        switch self {
        case .works: "Works"
        case .fixed: "Fixed"
        case .wrong: "Doesn't work"
        case .again: "Broke again"
        case .notTested: "Not tested yet"
        case .unknown: "Not known"
        case .from(let n, _): "From run \(n)"
        }
    }
    var symbol: String {
        switch self {
        case .works, .fixed, .from(_, works: true): "checkmark.circle"
        case .wrong, .again, .from(_, works: false): "xmark.circle"
        case .notTested: "circle.dashed"
        case .unknown: "questionmark.circle"
        }
    }
    var color: Color {
        switch self {
        case .works, .fixed: Palette.success
        case .wrong, .again, .from(_, works: false): Palette.danger
        case .notTested, .unknown, .from(_, works: true): Palette.muted
        }
    }
}

/// A picture the verifier took, read from its file, or a word that it's
/// gone.
struct ProofImage: View {
    let path: String
    var small = false
    @State private var image: NSImage?
    @State private var gone = false

    var body: some View {
        Group {
            if let image {
                Image(nsImage: image).resizable().aspectRatio(contentMode: .fit)
            } else if gone {
                VStack(spacing: 6) {
                    Image(systemName: "photo.badge.exclamationmark").font(.ui(size: small ? 15 : 28))
                    if !small { Text("This screenshot can't be opened. Its file is gone or isn't a picture.").font(.ui(size: 13)).multilineTextAlignment(.center) }
                }
                .foregroundStyle(Palette.muted)
            } else {
                ProgressView().controlSize(.small)
            }
        }
        .task(id: path) {
            image = nil; gone = false
            let data = await Task.detached { [path] in try? Data(contentsOf: URL(fileURLWithPath: path)) }.value
            guard !Task.isCancelled else { return }
            image = data.flatMap(NSImage.init(data:)); gone = image == nil
        }
    }
}

/// One check's screenshots from one run, over the whole window: the arrows
/// go round them, Esc closes.
struct ProofViewer: View {
    @Environment(AppStore.self) private var store
    let show: ProofShow
    @State private var monitor: Any?

    var body: some View {
        let many = show.paths.count > 1
        VStack(spacing: 0) {
            HStack(spacing: 12) {
                Text(show.title).font(.ui(size: 15, weight: .semibold)).foregroundStyle(Palette.text).lineLimit(1)
                Text("Run \(show.run): \(show.word.text)").font(.ui(size: 15, weight: .semibold)).foregroundStyle(show.word.color).fixedSize()
                Spacer(minLength: 8)
                if many { Text("\(show.at + 1) of \(show.paths.count)").font(.ui(size: 14)).monospacedDigit().foregroundStyle(Palette.text2).fixedSize() }
                Button("Close", action: close).buttonStyle(LasagnaButton()).help("Close (Esc)")
            }
            // Clear of the window's own buttons.
            .padding(.leading, 88).padding(.trailing, 20).frame(height: 60)
            HStack(spacing: 24) {
                if many { arrow("chevron.left", "Previous screenshot", -1) }
                ProofImage(path: show.paths[show.at])
                    .clipShape(RoundedRectangle(cornerRadius: Theme.r(8)))
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                    .accessibilityLabel(ProofShow.caption(show.paths[show.at], show.at))
                if many { arrow("chevron.right", "Next screenshot", 1) }
            }
            .padding(.horizontal, 24)
            VStack(spacing: 10) {
                Text(ProofShow.caption(show.paths[show.at], show.at)).font(.ui(size: 14.5)).foregroundStyle(Palette.text).lineLimit(1)
                if many {
                    ScrollViewReader { scroll in
                        ScrollView(.horizontal) {
                            HStack(spacing: 8) {
                                ForEach(Array(show.paths.enumerated()), id: \.offset) { i, path in
                                    Button { store.proofShow?.at = i } label: {
                                        ProofImage(path: path, small: true).frame(minWidth: 26, maxHeight: 58).frame(height: 58)
                                            .clipShape(RoundedRectangle(cornerRadius: Theme.r(4)))
                                            .padding(4)
                                            .overlay(RoundedRectangle(cornerRadius: Theme.r(7)).strokeBorder(Palette.text, lineWidth: i == show.at ? 2 : 0))
                                            .opacity(i == show.at ? 1 : 0.55)
                                            .contentShape(Rectangle())
                                    }
                                    .buttonStyle(.plain).accessibilityLabel(ProofShow.caption(path, i)).id(i)
                                }
                            }
                            .frame(maxHeight: .infinity)
                        }
                        .defaultScrollAnchor(.center).scrollIndicators(.hidden)
                        .fixedSize(horizontal: show.paths.count < 7, vertical: false)
                        .frame(height: 68)
                        .onChange(of: show.at) { _, i in withAnimation(.easeOut(duration: 0.15)) { scroll.scrollTo(i) } }
                    }
                }
            }
            .padding(.horizontal, 24).padding(.vertical, 16)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(Color(hex: 0x08080a))
        // Dark whatever the theme, as a picture reads best.
        .environment(\.colorScheme, .dark)
        .contentShape(Rectangle())
        .accessibilityAddTraits(.isModal)
        .onAppear(perform: listen)
        .onDisappear { if let monitor { NSEvent.removeMonitor(monitor) }; monitor = nil }
    }

    private func arrow(_ symbol: String, _ label: String, _ by: Int) -> some View {
        Button { store.proofShow?.step(by) } label: {
            Image(systemName: symbol).font(.ui(size: 20, weight: .semibold)).foregroundStyle(Palette.text)
                .frame(width: 54, height: 54).background(Color(hex: 0x2c2c2f), in: Circle()).contentShape(Circle())
        }
        .buttonStyle(.plain).help(label).accessibilityLabel(label)
    }

    private func close() { store.proofShow = nil }

    /// The keys are its own while it's open: a chat box under it would
    /// otherwise keep the arrows. Shortcuts with ⌘ still work.
    private func listen() {
        let window = NSApp.keyWindow
        window?.makeFirstResponder(nil)
        guard monitor == nil else { return }
        monitor = NSEvent.addLocalMonitorForEvents(matching: .keyDown) { e in
            guard e.window === window, window?.attachedSheet == nil, e.modifierFlags.isDisjoint(with: [.command, .control, .option]) else { return e }
            switch e.keyCode {
            case 53: store.proofShow = nil
            case 123: store.proofShow?.step(-1)
            case 124: store.proofShow?.step(1)
            case 36, 48, 49: return e // Return, Tab and Space work its buttons
            default: break
            }
            return nil
        }
    }
}
