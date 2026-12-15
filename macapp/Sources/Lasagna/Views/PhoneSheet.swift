import AppKit
import CoreImage
import CoreImage.CIFilterBuiltins
import SwiftUI

/// Open on Phone: a QR code of the web UI's link on this Mac's address,
/// with the token, opening the work when there is one. When the web UI
/// isn't served to other devices, it says so and offers Turn on.
struct PhoneSheet: View {
    @Environment(AppStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    let workID: String?
    /// A status to show instead of asking the daemon: the snapshot tests.
    var preview: WebStatus?
    @State private var status: WebStatus?
    @State private var error: String?
    @State private var busy = false
    /// The address last picked, kept for next time ("" for none).
    @AppStorage("phoneAddress") private var picked = ""
    @State private var copied = false

    var body: some View {
        let st = preview ?? status
        VStack(alignment: .leading, spacing: 14) {
            Text(title).font(.ui(size: 17, weight: .semibold)).foregroundStyle(Palette.text)
            if let st {
                switch PhoneLink.state(st) {
                case .off: off
                case .broken(let why): broken(why)
                case .ready(let list): ready(list)
                }
            } else if error == nil {
                ProgressView().frame(maxWidth: .infinity, minHeight: 120)
            }
            if let error {
                Text(error).font(.ui(size: 12)).foregroundStyle(Palette.danger).fixedSize(horizontal: false, vertical: true)
            }
            HStack {
                Spacer()
                Button("Done") { dismiss() }
                    .buttonStyle(LasagnaButton())
                    .keyboardShortcut(.defaultAction)
            }
        }
        .padding(22)
        .frame(width: 420)
        .background(Palette.card)
        .task { if preview == nil { await load() } }
    }

    private var title: String {
        if let id = workID, let w = store.work(id) { return "Open “\(w.summary)” on your phone" }
        return "Open Lasagna on your phone"
    }

    private var off: some View {
        VStack(alignment: .leading, spacing: 12) {
            Label("Web access for other devices is off", systemImage: "iphone.slash")
                .font(.ui(size: 13, weight: .semibold)).foregroundStyle(Palette.text)
            Text("Turn it on to serve Lasagna's web UI on this Mac's network address, so your phone can open it. Only devices with the link's token can sign in.")
                .font(.ui(size: 12)).foregroundStyle(Palette.muted).fixedSize(horizontal: false, vertical: true)
            Button("Turn on") { turnOn() }
                .buttonStyle(LasagnaButton(kind: .primary))
                .disabled(busy)
        }
    }

    private func broken(_ why: String) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            Label("Web access is on, but your phone can't reach it yet", systemImage: "exclamationmark.triangle.fill")
                .font(.ui(size: 13, weight: .semibold)).foregroundStyle(Palette.warning)
            Text(why).font(.ui(size: 12)).foregroundStyle(Palette.muted).fixedSize(horizontal: false, vertical: true)
            Button("Try again") { Task { await load() } }.buttonStyle(LasagnaButton(kind: .secondary))
        }
    }

    private func ready(_ list: [WebAddress]) -> some View {
        let address = list.first { $0.id == picked } ?? list[0]
        let link = PhoneLink.url(address, work: workID)
        return VStack(alignment: .leading, spacing: 12) {
            QRCodeView(text: link)
                .frame(width: 240, height: 240)
                .frame(maxWidth: .infinity)
                .accessibilityLabel("QR code of the link")
            Text(link)
                .font(Theme.mono).foregroundStyle(Palette.muted)
                .lineLimit(2).truncationMode(.middle)
                .textSelection(.enabled)
                .frame(maxWidth: .infinity)
            if list.count > 1 {
                Picker("Address", selection: Binding(get: { address.id }, set: { picked = $0 })) {
                    ForEach(list) { a in Text(PhoneLink.label(a)).tag(a.id) }
                }
                .font(.ui(size: 12))
            }
            HStack(spacing: 8) {
                Button(copied ? "Copied" : "Copy link") {
                    NSPasteboard.general.clearContents()
                    NSPasteboard.general.setString(link, forType: .string)
                    copied = true
                }
                .buttonStyle(LasagnaButton(kind: .secondary))
                SharePickerButton(url: link)
                    .frame(width: 80, height: 28)
            }
            Text("Your phone must be on the same network as this Mac. The link holds Lasagna's token, so keep it to your own devices.")
                .font(.ui(size: 11)).foregroundStyle(Palette.faint).fixedSize(horizontal: false, vertical: true)
        }
    }

    private func load() async {
        do {
            status = try await store.client.web()
            error = nil
        } catch {
            self.error = error.localizedDescription
        }
    }

    private func turnOn() {
        busy = true
        Task {
            do {
                let st = try await store.client.setWeb(true)
                status = st
                error = (st.error ?? "").isEmpty ? nil : st.error
            } catch {
                self.error = error.localizedDescription
            }
            busy = false
        }
    }
}

/// A QR code drawn with CoreImage, scaled by whole pixels so it stays
/// crisp, always dark on white (with its quiet zone) so phones read it in
/// dark mode too.
struct QRCodeView: View {
    let text: String

    var body: some View {
        Group {
            if let img = Self.image(text) {
                Image(nsImage: img).interpolation(.none).resizable().scaledToFit()
            } else {
                Color.clear
            }
        }
        .padding(12)
        .background(Color.white, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
    }

    static func image(_ text: String, scale: CGFloat = 10) -> NSImage? {
        let f = CIFilter.qrCodeGenerator()
        f.message = Data(text.utf8)
        f.correctionLevel = "M"
        guard let out = f.outputImage?.transformed(by: CGAffineTransform(scaleX: scale, y: scale)),
              let cg = CIContext().createCGImage(out, from: out.extent) else { return nil }
        return NSImage(cgImage: cg, size: NSSize(width: out.extent.width, height: out.extent.height))
    }
}

/// Share…: the system's sharing picker (AirDrop, Messages…) for the link,
/// shown from the button.
struct SharePickerButton: NSViewRepresentable {
    let url: String

    func makeNSView(context: Context) -> NSButton {
        let b = NSButton(title: "Share…", target: context.coordinator, action: #selector(Coordinator.share(_:)))
        b.bezelStyle = .rounded
        return b
    }

    func updateNSView(_ b: NSButton, context: Context) { context.coordinator.url = url }

    func makeCoordinator() -> Coordinator { Coordinator(url: url) }

    final class Coordinator: NSObject {
        var url: String
        init(url: String) { self.url = url }

        @MainActor @objc func share(_ sender: NSButton) {
            let item: Any = URL(string: url) ?? url
            NSSharingServicePicker(items: [item]).show(relativeTo: sender.bounds, of: sender, preferredEdge: .minY)
        }
    }
}
