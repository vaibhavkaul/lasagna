package daemon

import (
	"bytes"
	"encoding/base64"
	"errors"
	"io"
	"net/url"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/tdewolff/parse/v2"
	"github.com/tdewolff/parse/v2/css"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/vaibhavkaul/lasagna/internal/attach"
)

const (
	maxArtifactHTMLInput  = 2 << 20
	maxArtifactHTMLOutput = 12 << 20
	maxArtifactHTMLFiles  = 48
	maxArtifactHTMLAssets = 6 << 20
	maxArtifactHTMLImage  = 3 << 20
	maxArtifactHTMLSheet  = 256 << 10

	artifactHTMLHead = `<meta http-equiv="Content-Security-Policy" content="default-src 'none'; img-src data:; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'"><meta charset="utf-8">`
)

var (
	errArtifactHTMLInput  = errors.New("HTML preview source exceeds 2 MiB")
	errArtifactHTMLOutput = errors.New("HTML preview exceeds 12 MiB")
)

type artifactHTMLBuffer struct {
	strings.Builder
	tooLarge bool
}

func (b *artifactHTMLBuffer) write(s string) {
	if len(s) > maxArtifactHTMLOutput-b.Len() {
		b.tooLarge = true
	}
	if !b.tooLarge {
		b.WriteString(s)
	}
}

type artifactHTMLRenderer struct {
	scope     artifactScope
	dir       string
	remaining int64
	assets    map[string]string
	out       artifactHTMLBuffer
}

func renderArtifactHTML(scope artifactScope, file artifactFile, data []byte) ([]byte, error) {
	if len(data) > maxArtifactHTMLInput {
		return nil, errArtifactHTMLInput
	}
	if !utf8.Valid(data) {
		return nil, errors.New("HTML preview source must be UTF-8")
	}
	doc, err := html.Parse(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}

	r := artifactHTMLRenderer{
		scope: scope, dir: filepath.Dir(file.path),
		remaining: maxArtifactHTMLAssets, assets: make(map[string]string),
	}
	r.out.write("<!doctype html>")
	r.renderChildren(doc)
	if r.out.tooLarge {
		return nil, errArtifactHTMLOutput
	}
	return []byte(r.out.String()), nil
}

func (r *artifactHTMLRenderer) render(n *html.Node) {
	if r.out.tooLarge {
		return
	}
	if n.Type == html.TextNode {
		r.out.write(html.EscapeString(n.Data))
		return
	}
	if n.Type != html.ElementNode || n.Namespace != "" {
		return
	}

	switch n.DataAtom {
	case atom.Script, atom.Base, atom.Meta, atom.Form, atom.Input, atom.Select,
		atom.Textarea, atom.Keygen, atom.Object, atom.Embed, atom.Applet, atom.Iframe, atom.Frame,
		atom.Audio, atom.Video, atom.Canvas, atom.Template, atom.Noscript, atom.Noembed, atom.Noframes,
		atom.Plaintext, atom.Xmp:
		return
	case atom.Frameset:
		// The HTML parser gives old frameset documents a frameset in place of a body.
		r.out.write("<body></body>")
		return
	case atom.Style:
		if n.FirstChild != nil && n.FirstChild.Type == html.TextNode {
			r.writeStyle(r.css(n.FirstChild.Data, r.dir), artifactHTMLAttr(n, "media"))
		}
		return
	case atom.Link:
		if !strings.EqualFold(strings.TrimSpace(artifactHTMLAttr(n, "rel")), "stylesheet") {
			return
		}
		path := r.assetPath(r.dir, artifactHTMLAttr(n, "href"), true)
		r.writeStyle(r.readAsset(path, true), artifactHTMLAttr(n, "media"))
		return
	case atom.Html, atom.Head, atom.Body, atom.Title, atom.Button,
		atom.A, atom.Abbr, atom.Address, atom.Article, atom.Aside, atom.B, atom.Bdi, atom.Bdo,
		atom.Blockquote, atom.Br, atom.Caption, atom.Center, atom.Cite, atom.Code, atom.Col, atom.Colgroup,
		atom.Data, atom.Dd, atom.Del, atom.Details, atom.Dfn, atom.Div, atom.Dl, atom.Dt, atom.Em,
		atom.Figcaption, atom.Figure, atom.Footer, atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6,
		atom.Header, atom.Hgroup, atom.Hr, atom.I, atom.Img, atom.Ins, atom.Kbd, atom.Li, atom.Main,
		atom.Mark, atom.Menu, atom.Nav, atom.Ol, atom.P, atom.Pre, atom.Q, atom.Rp, atom.Rt, atom.Ruby,
		atom.S, atom.Samp, atom.Section, atom.Small, atom.Span, atom.Strong, atom.Sub, atom.Summary, atom.Sup,
		atom.Table, atom.Tbody, atom.Td, atom.Tfoot, atom.Th, atom.Thead, atom.Time, atom.Tr, atom.U,
		atom.Ul, atom.Var, atom.Wbr:
		r.renderElement(n)
	default:
		r.renderChildren(n)
	}
}

func (r *artifactHTMLRenderer) renderChildren(n *html.Node) {
	for child := n.FirstChild; child != nil && !r.out.tooLarge; child = child.NextSibling {
		r.render(child)
	}
}

func (r *artifactHTMLRenderer) renderElement(n *html.Node) {
	r.out.write("<" + n.Data)
	if n.DataAtom == atom.Button {
		// Keep the visible label and layout without allowing submission.
		r.out.write(` type="button" disabled`)
	}
	switch n.DataAtom {
	case atom.Html:
		// Keep the policy and encoding declarations near the start of the document.
		for _, key := range []string{"class", "id", "lang", "dir"} {
			if value := artifactHTMLAttr(n, key); value != "" && len(html.EscapeString(value)) <= 128 {
				r.writeAttr(key, value)
			}
		}
	case atom.Head:
	default:
		r.renderAttrs(n)
	}
	r.out.write(">")

	switch n.DataAtom {
	case atom.Br, atom.Col, atom.Hr, atom.Img, atom.Wbr:
		return
	case atom.Head:
		r.out.write(artifactHTMLHead)
	}
	r.renderChildren(n)
	r.out.write("</" + n.Data + ">")
}

func (r *artifactHTMLRenderer) renderAttrs(n *html.Node) {
	for _, attr := range n.Attr {
		if attr.Namespace != "" || r.out.tooLarge {
			continue
		}
		switch attr.Key {
		case "hidden", "class", "id", "lang", "dir", "title", "role", "aria-label", "aria-hidden", "aria-labelledby",
			"aria-describedby", "align", "valign", "width", "height", "border", "cellpadding", "cellspacing",
			"colspan", "rowspan", "scope", "start", "reversed", "value", "open", "datetime":
			r.writeAttr(attr.Key, attr.Val)
		case "style":
			if style := r.css(attr.Val, r.dir); style != "" {
				r.writeAttr("style", style)
			}
		case "alt":
			if n.DataAtom == atom.Img {
				r.writeAttr("alt", attr.Val)
			}
		case "src":
			if n.DataAtom == atom.Img {
				if src := r.image(r.dir, attr.Val); src != "" {
					r.writeAttr("src", src)
				}
			}
		}
	}
}

func (r *artifactHTMLRenderer) writeAttr(key, value string) {
	r.out.write(" " + key + `="`)
	r.out.write(html.EscapeString(value))
	r.out.write(`"`)
}

func artifactHTMLAttr(n *html.Node, key string) string {
	for _, attr := range n.Attr {
		if attr.Namespace == "" && attr.Key == key {
			return attr.Val
		}
	}
	return ""
}

func (r *artifactHTMLRenderer) writeStyle(sheet, media string) {
	if sheet == "" {
		return
	}
	r.out.write("<style")
	if media != "" {
		r.writeAttr("media", media)
	}
	r.out.write(">")
	// CSS inside a style element is raw HTML text. Keep it inside that
	// element even if a stylesheet contains a literal closing tag.
	r.out.write(strings.ReplaceAll(sheet, "</", "\\3c /"))
	r.out.write("</style>")
}

func (r *artifactHTMLRenderer) assetPath(dir, raw string, sheet bool) string {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil || u.Opaque != "" ||
		u.ForceQuery || u.Fragment != "" || strings.ContainsAny(raw, "?#") ||
		u.Path == "" || strings.HasPrefix(u.Path, "/") || !filepath.IsLocal(u.Path) {
		return ""
	}
	// Check before Join cleans the path. The artifact scope separately checks
	// hidden and reserved paths, and openArtifact refuses filesystem links.
	for part := range strings.SplitSeq(u.Path, "/") {
		if part == ".." || (strings.HasPrefix(part, ".") && part != ".") {
			return ""
		}
	}
	switch strings.ToLower(filepath.Ext(u.Path)) {
	case ".css":
		if !sheet {
			return ""
		}
	case ".png", ".jpg", ".jpeg", ".gif", ".webp":
		if sheet {
			return ""
		}
	default:
		return ""
	}
	full := filepath.Join(dir, u.Path)
	if _, inside := artifactRelative(r.dir, full); !inside {
		return ""
	}
	return full
}

// readAsset caches both successful and failed reads. The absolute path lets the
// existing scope perform the same checks it applies to transcript artifacts.
func (r *artifactHTMLRenderer) readAsset(path string, sheet bool) string {
	if path == "" {
		return ""
	}
	if asset, seen := r.assets[path]; seen {
		return asset
	}
	if len(r.assets) >= maxArtifactHTMLFiles || r.remaining <= 0 {
		return ""
	}
	r.assets[path] = ""
	limit := int64(maxArtifactHTMLImage)
	if sheet {
		limit = maxArtifactHTMLSheet
	}
	limit = min(limit, r.remaining)
	r.scope.candidates(path, func(file artifactFile) bool {
		if sheet && file.imageOnly {
			return false
		}
		f, size, err := openArtifact(file.path)
		if err != nil {
			return true
		}
		defer f.Close()
		if size > limit {
			return true
		}
		data, err := io.ReadAll(io.LimitReader(f, limit+1))
		r.remaining -= int64(len(data))
		if err == nil && int64(len(data)) <= limit {
			if sheet {
				if utf8.Valid(data) {
					r.assets[path] = r.css(string(data), filepath.Dir(path))
				}
			} else {
				r.assets[path] = artifactHTMLRaster(data, "")
			}
		}
		return true
	})
	return r.assets[path]
}

func (r *artifactHTMLRenderer) image(dir, raw string) string {
	raw = strings.TrimSpace(raw)
	header, payload, ok := strings.Cut(raw, ",")
	if ok && strings.HasPrefix(strings.ToLower(header), "data:") {
		mime, encoding, ok := strings.Cut(strings.ToLower(header[len("data:"):]), ";")
		if !ok || !strings.HasPrefix(mime, "image/") || encoding != "base64" ||
			len(payload) > base64.StdEncoding.EncodedLen(maxArtifactHTMLImage) {
			return ""
		}
		data, err := base64.StdEncoding.Strict().DecodeString(payload)
		if err != nil || len(data) > maxArtifactHTMLImage {
			return ""
		}
		return artifactHTMLRaster(data, mime)
	}
	return r.readAsset(r.assetPath(dir, raw, false), false)
}

func artifactHTMLRaster(data []byte, declared string) string {
	mime := attach.ContentType(data)
	if !strings.HasPrefix(mime, "image/") || (declared != "" && declared != mime) {
		return ""
	}
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data)
}

func (r *artifactHTMLRenderer) css(source, dir string) string {
	// CSS replaces NUL with U+FFFD before tokenization.
	lexer := css.NewLexer(parse.NewInputString(strings.ReplaceAll(source, "\x00", "\uFFFD")))
	var out artifactHTMLBuffer
	for !out.tooLarge {
		token, raw := lexer.Next()
		value := string(raw)
		switch token {
		case css.ErrorToken:
			return out.String()
		case css.URLToken:
			urlValue := artifactCSSURL(value)
			if image := r.image(dir, urlValue); image != "" {
				out.write(`url("` + image + `")`)
			} else {
				out.write("none")
			}
		case css.FunctionToken:
			if passiveArtifactCSSFunction(strings.ToLower(value)) {
				out.write(value)
			} else {
				skipArtifactCSS(lexer, css.RightParenthesisToken)
				out.write("none")
			}
		case css.AtKeywordToken:
			switch strings.ToLower(value) {
			case "@container", "@counter-style", "@keyframes", "@-webkit-keyframes", "@layer",
				"@media", "@page", "@property", "@scope", "@starting-style", "@supports":
				out.write(value)
			default:
				if skipArtifactCSS(lexer, css.SemicolonToken) {
					out.write("}")
				} else {
					out.write("/**/")
				}
			}
		case css.BadURLToken:
			out.write("none")
		case css.CommentToken, css.BadStringToken:
			out.write("/**/")
		default:
			out.write(value)
		}
	}
	r.out.tooLarge = true
	return ""
}

func artifactCSSURL(token string) string {
	name, value, ok := strings.Cut(token, "(")
	if !ok || !strings.EqualFold(name, "url") || !strings.HasSuffix(value, ")") {
		return ""
	}
	value = strings.TrimSpace(value[:len(value)-1])
	if len(value) >= 2 && (value[0] == '\'' || value[0] == '"') && value[len(value)-1] == value[0] {
		value = value[1 : len(value)-1]
	}
	if strings.Contains(value, "\\") {
		return ""
	}
	return value
}

func passiveArtifactCSSFunction(name string) bool {
	// Keep the functions needed for layout, colors, selectors, and simple
	// effects. Functions accepting image URLs as bare strings are excluded.
	switch name {
	case "anchor(", "anchor-size(", "attr(", "blur(", "brightness(", "calc(", "circle(", "clamp(",
		"color(", "color-mix(", "conic-gradient(", "contrast(", "counter(", "counters(", "cubic-bezier(",
		"drop-shadow(", "ellipse(", "env(", "fit-content(", "grayscale(", "has(", "hsl(", "hsla(",
		"hue-rotate(", "hwb(", "inset(", "invert(", "is(", "lab(", "lch(", "light-dark(", "linear(",
		"linear-gradient(", "matrix(", "matrix3d(", "max(", "min(", "minmax(", "mod(", "not(",
		"nth-child(", "nth-last-child(", "nth-last-of-type(", "nth-of-type(", "oklab(", "oklch(",
		"opacity(", "path(", "perspective(", "polygon(", "radial-gradient(", "rect(", "repeat(",
		"repeating-conic-gradient(", "repeating-linear-gradient(", "repeating-radial-gradient(",
		"rgb(", "rgba(", "rotate(", "rotate3d(", "rotatex(", "rotatey(", "rotatez(", "round(", "saturate(",
		"scale(", "scale3d(", "scalex(", "scaley(", "scalez(", "scroll(", "selector(", "sepia(", "skew(",
		"skewx(", "skewy(", "steps(", "style(", "symbols(", "translate(", "translate3d(", "translatex(",
		"translatey(", "translatez(", "var(", "view(", "where(", "xywh(":
		return true
	}
	return false
}

// skipArtifactCSS skips an unsupported function or at-rule, including nested
// blocks. It reports whether it consumed the surrounding rule's closing brace.
func skipArtifactCSS(lexer *css.Lexer, end css.TokenType) bool {
	stack := []css.TokenType{end}
	for len(stack) > 0 {
		token, _ := lexer.Next()
		if token == css.ErrorToken {
			return false
		}
		top := len(stack) - 1
		if stack[top] == css.SemicolonToken {
			if token == css.RightBraceToken {
				return true
			}
			if token == css.LeftBraceToken {
				stack[top] = css.RightBraceToken
				continue
			}
		}
		if token == stack[top] {
			stack = stack[:top]
			continue
		}
		switch token {
		case css.LeftBraceToken:
			stack = append(stack, css.RightBraceToken)
		case css.LeftBracketToken:
			stack = append(stack, css.RightBracketToken)
		case css.FunctionToken, css.LeftParenthesisToken:
			stack = append(stack, css.RightParenthesisToken)
		}
	}
	return false
}
