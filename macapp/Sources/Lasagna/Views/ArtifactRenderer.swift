import AppKit
import ImageIO
import MarkdownUI
import PDFKit
import SwiftUI
import UniformTypeIdentifiers
import WebKit

enum ArtifactKind: Equatable {
    case image, markdown, text, pdf, html, unsupported

    private static let sourceExtensions: Set<String> = [
        "c", "cpp", "cs", "css", "dart", "go", "java", "js", "json", "jsx", "kt", "log",
        "mjs", "php", "py", "rb", "rs", "sh", "sql", "svelte", "swift", "toml", "ts",
        "tsx", "vue", "xml", "yaml", "yml",
    ]

    init(_ file: ChatArtifact) {
        let mime = file.contentType.split(separator: ";", maxSplits: 1).first?
            .trimmingCharacters(in: .whitespaces).lowercased()
        let ext = (file.name as NSString).pathExtension.lowercased()
        switch mime {
        case "image/png", "image/jpeg", "image/gif", "image/webp": self = .image
        case "application/pdf": self = .pdf
        case "text/html": self = .html
        case "text/markdown": self = .markdown
        case nil, "", "application/octet-stream", "text/plain":
            switch ext {
            case "pdf": self = .pdf
            case "html", "htm": self = .html
            case "md", "markdown": self = .markdown
            case _ where Self.sourceExtensions.contains(ext)
                || (file.name as NSString).lastPathComponent.lowercased() == "dockerfile": self = .text
            default:
                let type = UTType(filenameExtension: ext)
                let plainText = type?.conforms(to: .text) == true && type?.conforms(to: .image) == false
                self = plainText || mime == "text/plain" ? .text : .unsupported
            }
        default:
            self = mime?.hasPrefix("text/") == true || mime == "application/json" || mime == "application/xml"
                ? .text : .unsupported
        }
    }

    var symbol: String {
        switch self {
        case .image: "photo"
        case .markdown: "text.alignleft"
        case .text: "doc.text"
        case .pdf: "doc.richtext"
        case .html: "globe"
        case .unsupported: "doc"
        }
    }

    var supportsSource: Bool { self == .markdown || self == .html }
}

struct ArtifactRenderer: View {
    let kind: ArtifactKind
    let bytes: Data
    let source: Bool
    let phone: Bool

    @State private var image: CGImage?
    @State private var imageFailed = false

    var body: some View {
        GeometryReader { geometry in
            let width = phone && !source ? 390 : geometry.size.width
            ScrollView(.horizontal) {
                content
                    .frame(width: width, height: geometry.size.height)
                    .frame(minWidth: geometry.size.width)
            }
            .scrollBounceBehavior(.basedOnSize)
        }
        .task(id: bytes) {
            guard kind == .image else { return }
            image = nil
            imageFailed = false
            let thumbnail = await Task.detached(priority: .userInitiated) {
                ArtifactPreviewData.image(bytes)
            }.value
            guard !Task.isCancelled else { return }
            image = thumbnail
            imageFailed = thumbnail == nil
        }
    }

    @ViewBuilder private var content: some View {
        switch kind {
        case .image:
            if let image {
                Image(image, scale: 1, label: Text("Artifact image"))
                    .resizable()
                    .scaledToFit()
                    .padding(Theme.large)
            } else if imageFailed {
                ArtifactPreviewProblem(detail: "The image may be incomplete or damaged. Download the original to inspect it.")
            } else {
                ProgressView().controlSize(.small).accessibilityLabel("Loading image preview")
            }
        case .pdf:
            ArtifactPDF(bytes: bytes)
        case .html, .text, .markdown:
            if bytes.isEmpty {
                ArtifactPreviewProblem(detail: "The file is empty.")
            } else if kind == .markdown && !source && bytes.count > 512 * 1024 {
                ArtifactPreviewProblem(detail: "This Markdown file is too large to render. Switch to Source or download the original.")
            } else if let text = ArtifactPreviewData.text(bytes) {
                if kind == .html && !source {
                    ArtifactHTMLPreview(html: text)
                } else if kind == .markdown && !source {
                    ScrollView {
                        Markdown(text)
                            .markdownTheme(.lasagna)
                            .markdownImageProvider(ArtifactMarkdownImages())
                            .markdownInlineImageProvider(ArtifactMarkdownImages())
                            .environment(\.openURL, OpenURLAction { _ in .discarded })
                            .textSelection(.enabled)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .padding(Theme.large)
                    }
                } else {
                    ArtifactSourceText(text: text, color: NSColor(Palette.text))
                }
            } else {
                ArtifactPreviewProblem(detail: "The file could not be read as UTF-8 or UTF-16 text. Download the original to inspect it.")
            }
        case .unsupported:
            ArtifactPreviewProblem(detail: "Download the file to open it in a compatible app.")
        }
    }
}

enum ArtifactPreviewData {
    static func text(_ bytes: Data) -> String? {
        let encoding: String.Encoding = bytes.starts(with: [0xff, 0xfe]) || bytes.starts(with: [0xfe, 0xff])
            ? .utf16 : .utf8
        guard let text = String(data: bytes, encoding: encoding),
              !text.utf8.contains(0) else { return nil }
        return text
    }

    static func image(_ bytes: Data) -> CGImage? {
        guard let source = CGImageSourceCreateWithData(bytes as CFData, nil),
              let identifier = CGImageSourceGetType(source) as String?,
              [UTType.png, .jpeg, .gif, .webP].contains(where: { $0.identifier == identifier }),
              CGImageSourceGetStatus(source) == .statusComplete,
              CGImageSourceGetStatusAtIndex(source, 0) == .statusComplete else { return nil }
        return Attachments.thumbnail(bytes)
    }

    static func hasPDFMarkers(_ bytes: Data) -> Bool {
        bytes.prefix(1024).range(of: Data("%PDF-".utf8)) != nil
            && bytes.suffix(1024).range(of: Data("%%EOF".utf8)) != nil
    }
}

struct ArtifactPreviewProblem: View {
    let detail: String

    var body: some View {
        VStack(spacing: Theme.small) {
            Text("Preview unavailable").font(Theme.title).foregroundStyle(Palette.text)
            Text(detail).font(Theme.body).foregroundStyle(Palette.muted)
        }
        .multilineTextAlignment(.center)
        .padding(Theme.large)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }
}

private struct ArtifactMarkdownImages: ImageProvider, InlineImageProvider {
    func makeImage(url: URL?) -> some View { EmptyView() }

    func image(with url: URL, label: String) async throws -> Image {
        if let symbol = NSImage(systemSymbolName: "photo", accessibilityDescription: label) {
            return Image(nsImage: symbol)
        }
        return Image(systemName: "photo")
    }
}

private struct ArtifactSourceText: NSViewRepresentable {
    let text: String
    let color: NSColor

    func makeNSView(context: Context) -> NSScrollView {
        let scroll = NSTextView.scrollableTextView()
        scroll.drawsBackground = false
        guard let view = scroll.documentView as? NSTextView else { return scroll }
        view.isEditable = false
        view.isSelectable = true
        view.isRichText = false
        view.isAutomaticLinkDetectionEnabled = false
        view.drawsBackground = false
        view.font = .monospacedSystemFont(ofSize: 12, weight: .regular)
        view.textContainerInset = NSSize(width: Theme.large, height: Theme.large)
        view.setAccessibilityLabel("Artifact text")
        return scroll
    }

    func updateNSView(_ scroll: NSScrollView, context: Context) {
        guard let view = scroll.documentView as? NSTextView else { return }
        if context.coordinator.text != text {
            view.string = text
            context.coordinator.text = text
        }
        if view.textColor != color { view.textColor = color }
    }

    func makeCoordinator() -> Coordinator { Coordinator() }

    final class Coordinator {
        var text: String?
    }
}

private struct ArtifactPDF: View {
    let bytes: Data
    @State private var document: PDFDocument?
    @State private var problem: String?

    var body: some View {
        Group {
            if let document {
                ScrollView {
                    LazyVStack(spacing: Theme.large) {
                        ForEach(0..<document.pageCount, id: \.self) { index in
                            if let page = document.page(at: index) {
                                ArtifactPDFPage(page: page, number: index + 1)
                            } else {
                                Text("Page \(index + 1) could not be read.").foregroundStyle(Palette.muted)
                            }
                        }
                    }
                    .frame(maxWidth: 760)
                    .padding(Theme.large)
                    .frame(maxWidth: .infinity)
                }
            } else if let problem {
                ArtifactPreviewProblem(detail: problem)
            } else {
                ProgressView().controlSize(.small).accessibilityLabel("Loading PDF preview")
            }
        }
        .task {
            if !ArtifactPreviewData.hasPDFMarkers(bytes) {
                problem = "The PDF may be incomplete or damaged. Download the original to inspect it."
            } else if let pdf = PDFDocument(data: bytes), !pdf.isLocked, pdf.pageCount > 0 {
                document = pdf
            } else {
                problem = "The PDF could not be opened. Download the original to inspect it or enter its password."
            }
        }
    }
}

private struct ArtifactPDFPage: View {
    let page: PDFPage
    let number: Int
    @State private var image: NSImage?

    var body: some View {
        let bounds = page.bounds(for: .cropBox)
        let ratio = bounds.width > 0 && bounds.height > 0 && bounds.width.isFinite && bounds.height.isFinite
            ? min(10, max(0.1, bounds.width / bounds.height)) : 1
        Color.white
            .aspectRatio(ratio, contentMode: .fit)
            .overlay {
                if let image {
                    Image(nsImage: image).resizable().scaledToFit()
                }
            }
            .overlay(Rectangle().strokeBorder(Palette.border))
            .accessibilityLabel("Page \(number)")
            .task {
                // Raster pages keep all links, forms and document actions inert.
                let size = ratio > 1 ? CGSize(width: 1_400, height: 1_400 / ratio)
                    : CGSize(width: 1_400 * ratio, height: 1_400)
                image = page.thumbnail(of: size, for: .cropBox)
            }
            .onDisappear { image = nil }
    }
}

enum ArtifactHTML {
    static func document(_ html: String) -> String {
        // Put the policy before any document resource, even if the input has no head.
        let body = html.prefix(15).lowercased() == "<!doctype html>" ? html.dropFirst(15) : html[...]
        return """
        <!doctype html>
        <meta charset="utf-8">
        <meta http-equiv="Content-Security-Policy" content="default-src 'none'; img-src data:; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'">
        <meta name="viewport" content="width=device-width, initial-scale=1">
        """ + "\n" + body
    }

    static let resourceRules = """
    [
        {"trigger":{"url-filter":".*"},"action":{"type":"block"}},
        {"trigger":{"url-filter":"^data:"},"action":{"type":"ignore-previous-rules"}},
        {"trigger":{"url-filter":"^about:blank$"},"action":{"type":"ignore-previous-rules"}}
    ]
    """
}

private struct ArtifactHTMLPreview: View {
    let html: String
    @State private var failed = false

    var body: some View {
        ArtifactHTMLWebView(html: html, failed: $failed)
            .overlay {
                if failed {
                    ArtifactPreviewProblem(detail: "The HTML preview could not be loaded. Switch to Source or download the original.")
                        .background(Palette.canvas)
                }
            }
    }
}

private struct ArtifactHTMLWebView: NSViewRepresentable {
    let html: String
    @Binding var failed: Bool

    func makeNSView(context: Context) -> WKWebView {
        let configuration = WKWebViewConfiguration()
        configuration.websiteDataStore = .nonPersistent()
        configuration.defaultWebpagePreferences.allowsContentJavaScript = false
        let view = PassiveWebView(frame: .zero, configuration: configuration)
        view.allowsLinkPreview = false
        view.navigationDelegate = context.coordinator
        let coordinator = context.coordinator
        Task { @MainActor [weak view, weak coordinator] in
            do {
                let rules = try await WKContentRuleListStore.default().compileContentRuleList(
                    forIdentifier: "lasagna-artifact-offline-v1", encodedContentRuleList: ArtifactHTML.resourceRules)
                guard let view, let coordinator else { return }
                guard let rules else { coordinator.fail(); return }
                view.configuration.userContentController.add(rules)
                coordinator.allowInitialNavigation = true
                view.loadHTMLString(ArtifactHTML.document(html), baseURL: nil)
            } catch {
                coordinator?.fail()
            }
        }
        return view
    }

    func updateNSView(_ view: WKWebView, context: Context) {}

    func makeCoordinator() -> Coordinator { Coordinator(failed: $failed) }

    final class Coordinator: NSObject, WKNavigationDelegate {
        private let failed: Binding<Bool>
        var allowInitialNavigation = false

        init(failed: Binding<Bool>) { self.failed = failed }

        func webView(_ webView: WKWebView, decidePolicyFor action: WKNavigationAction) async -> WKNavigationActionPolicy {
            guard allowInitialNavigation, action.navigationType == .other, action.targetFrame?.isMainFrame == true,
                  action.request.url?.absoluteString == "about:blank" else { return .cancel }
            allowInitialNavigation = false
            return .allow
        }

        func webView(_ webView: WKWebView, didFailProvisionalNavigation navigation: WKNavigation!, withError error: any Error) {
            if (error as NSError).code != NSURLErrorCancelled { fail() }
        }

        func webView(_ webView: WKWebView, didFail navigation: WKNavigation!, withError error: any Error) { fail() }
        func webViewWebContentProcessDidTerminate(_ webView: WKWebView) { fail() }
        func fail() { failed.wrappedValue = true }
    }

    private final class PassiveWebView: WKWebView {
        override func willOpenMenu(_ menu: NSMenu, with event: NSEvent) {
            menu.removeAllItems()
        }
    }
}
