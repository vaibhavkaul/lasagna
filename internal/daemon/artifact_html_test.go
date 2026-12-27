package daemon

import (
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

const artifactHTMLTestPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+aU90AAAAASUVORK5CYII="

func artifactHTMLFixture(t *testing.T, dir, name string, data []byte) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func artifactHTMLTestImage(t *testing.T) []byte {
	t.Helper()
	data, err := base64.StdEncoding.DecodeString(artifactHTMLTestPNG)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func artifactHTMLTestScope(t *testing.T, relativePath string) (string, artifactScope, artifactFile) {
	t.Helper()
	dir := artifactPath(t.TempDir())
	return dir, newArtifactScope(api.Work{ID: "report", Folder: dir}), artifactFile{path: filepath.Join(dir, relativePath)}
}

func TestRenderArtifactHTMLStyles(t *testing.T) {
	dir, scope, file := artifactHTMLTestScope(t, "report/index.html")
	image := artifactHTMLTestImage(t)
	artifactHTMLFixture(t, dir, "report/assets/sky blue.png", image)
	artifactHTMLFixture(t, dir, "report/styles/mark.png", image)
	artifactHTMLFixture(t, dir, "report/styles/report.css", []byte(`
		@media (width > 20px) { .card { color: rgb(1, 2, 3); background-image: URL("mark.png"); } }
	`))
	source := `<!doctype html><html lang="fr"><head><title>Café</title>
		<link rel="stylesheet" href="styles/report.css" media="screen">
		<style>.card { border-radius: 8px; background: url("assets/sky%20blue.png"); }</style>
		</head><body><main class="card" style="padding: calc(2px + 1em); color: blue">
		<h1>Résumé &amp; figures</h1><img width="10" src="./assets/sky%20blue.png" alt="Local image">
		<img src="data:image/png;base64,` + artifactHTMLTestPNG + `" alt="Embedded image">
		<p style="background: url(assets/sky%20blue.png)">Styled paragraph</p>
		<a href="details.html">Read more</a></main></body></html>`
	data, err := renderArtifactHTML(scope, file, []byte(source))
	if err != nil {
		t.Fatal(err)
	}
	out := string(data)
	if !strings.HasPrefix(out, `<!doctype html><html lang="fr"><head>`+artifactHTMLHead) {
		t.Fatalf("missing policy at start of head: %s", out)
	}
	for _, want := range []string{
		"<title>Café</title>", "<h1>Résumé &amp; figures</h1>", `<main class="card" style="padding: calc(2px + 1em); color: blue">`,
		`<style media="screen">`, "@media (width > 20px)", "color: rgb(1, 2, 3)", "border-radius: 8px",
		`alt="Local image"`, `alt="Embedded image"`, "<a>Read more</a>",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in %s", want, out)
		}
	}
	if count := strings.Count(out, "data:image/png;base64,"+artifactHTMLTestPNG); count != 5 {
		t.Fatalf("got %d embedded references: %s", count, out)
	}
	if strings.Contains(out, "href=") {
		t.Errorf("navigation attribute in %s", out)
	}
}

func TestRenderArtifactHTMLInert(t *testing.T) {
	dir, scope, file := artifactHTMLTestScope(t, "report.html")
	artifactHTMLFixture(t, dir, "imposter.png", []byte("<svg></svg>"))
	artifactHTMLFixture(t, dir, "sheet.css", []byte(`.safe { color: green; content: "</sTyLe><img src=x>"; }`))
	source := `<head>
		<base href="https://remote.invalid/base/"><meta http-equiv="refresh" content="0;url=https://remote.invalid/meta">
		<link rel="prefetch" href="https://remote.invalid/prefetch">
		<link rel="stylesheet" href="//remote.invalid/remote.css">
		<link rel="stylesheet" href="sheet.css">
		<style>
			@import "https://remote.invalid/import";
			@namespace url("https://remote.invalid/namespace");
			@\69mport url("https://remote.invalid/escaped-import");
			@font-face {font-family: external; src: url("https://remote.invalid/font");}
			.banner {
				background: image-set("https://remote.invalid/image-set" 1x);
				list-style-image: \75rl("https://remote.invalid/escaped-url");
				border-image: url(https://remote.invalid/background);
				color: rgb(4, 5, 6);
			}
		</style>
	</head><body onload="alert(1)">
		<script>activeScript()</script>
		<button onclick="alert(1)" type="submit" formaction="/send">Show tip</button>
        <p hidden>Closed tip</p>
        <form action="/submit"><button>activeForm</button></form>
		<iframe srcdoc="<script>frameScript()</script>">activeFrame</iframe>
		<svg><script>activeSVG()</script><image href="https://remote.invalid/svg"/></svg>
		<math><mi>activeMath</mi></math>
		<template shadowrootmode="open"><p>activeTemplate</p></template>
		<img src="//remote.invalid/image" srcset="https://remote.invalid/srcset" onerror="alert(2)" alt="Remote">
		<img src="imposter.png" alt="SVG">
		<img src="data:image/svg+xml;base64,PHN2Zz4=" alt="SVG data">
		<img src="data:image/jpeg;base64,` + artifactHTMLTestPNG + `" alt="Mislabeled data">
		<a href="javascript:alert(3)" ping="https://remote.invalid/ping" target="_blank">Passive text</a>
		<p style="background-image: src('https://remote.invalid/src'); color: blue">Useful text</p>
	</body>`
	data, err := renderArtifactHTML(scope, file, []byte(source))
	if err != nil {
		t.Fatal(err)
	}
	out := string(data)
	withoutCSSString := strings.ReplaceAll(out, `\3c /sTyLe><img src=x>`, "")
	for _, bad := range []string{
		"remote.invalid", "activeScript", "activeForm", "activeFrame", "activeSVG", "activeMath", "activeTemplate",
		"alert(", "formaction=", "onclick=", "onload=", "onerror=", "target=", "href=", "src=", "srcset=", "<sTyLe", "<iframe", "<form",
		"<svg", "<math", "<template", "<base", `http-equiv="refresh"`, "@import", "@font-face",
	} {
		if strings.Contains(withoutCSSString, bad) {
			t.Errorf("unexpected %q in %s", bad, out)
		}
	}
	for _, want := range []string{
		`<button type="button" disabled>Show tip</button>`, `<p hidden="">Closed tip</p>`,
		"<a>Passive text</a>", ">Useful text</p>", "color: blue", "color: rgb(4, 5, 6)",
		`content: "\3c /sTyLe><img src=x>";`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in %s", want, out)
		}
	}
}

func TestRenderArtifactHTMLContainedAssets(t *testing.T) {
	dir, scope, file := artifactHTMLTestScope(t, "report.html")
	image := artifactHTMLTestImage(t)
	inside := artifactHTMLFixture(t, dir, "assets/inside.png", image)
	outsideDir := artifactPath(t.TempDir())
	outside := artifactHTMLFixture(t, outsideDir, "outside.png", image)
	artifactHTMLFixture(t, dir, "attachments/reserved.png", image)
	artifactHTMLFixture(t, dir, ".hidden/private.png", image)
	artifactHTMLFixture(t, dir, "assets/private.txt", image)
	artifactHTMLFixture(t, dir, "assets/private.txt.css.png", []byte("not an image"))
	artifactHTMLFixture(t, dir, "attachments/report.css", []byte(".reserved { color: pink }"))
	artifactHTMLFixture(t, outsideDir, "outside.css", []byte(".outside { color: pink }"))
	for link, target := range map[string]string{
		"assets/linked-file.png": outside, "assets/alias.png": inside, "linked-dir": outsideDir,
		"linked-sheet.css": filepath.Join(outsideDir, "outside.css"),
	} {
		if err := os.Symlink(target, filepath.Join(dir, link)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Link(outside, filepath.Join(dir, "assets/hard-link.png")); err != nil {
		t.Fatal(err)
	}
	var source strings.Builder
	source.WriteString(`<link rel=stylesheet href="attachments/report.css"><link rel=stylesheet href="linked-sheet.css">`)
	source.WriteString(`<style>.local {background: url(./assets/inside.png)} .rejected {background: url("assets/%2e%2e/assets/inside.png")}</style>`)
	for _, path := range []string{
		"assets/inside.png", "assets/linked-file.png", "assets/alias.png", "linked-dir/outside.png", "assets/hard-link.png",
		"attachments/reserved.png", ".hidden/private.png", "assets/private.txt", "assets/private.txt.css.png",
		"assets/../assets/inside.png", "assets/%2e%2e%2fassets/inside.png", "assets/inside.png?", "assets/inside.png#",
		"//localhost/inside.png", outside, "file://" + inside,
	} {
		fmt.Fprintf(&source, `<img src="%s">`, path)
	}
	data, err := renderArtifactHTML(scope, file, []byte(source.String()))
	if err != nil {
		t.Fatal(err)
	}
	out := string(data)
	if strings.Count(out, "data:image/png;base64,"+artifactHTMLTestPNG) != 2 ||
		strings.Count(out, "src=") != 1 || strings.Contains(out, "color: pink") {
		t.Fatalf("unexpected asset included: %s", out)
	}
}

func TestRenderArtifactHTMLLimits(t *testing.T) {
	dir, scope, file := artifactHTMLTestScope(t, "report.html")
	image := artifactHTMLTestImage(t)
	if _, err := renderArtifactHTML(scope, file, make([]byte, maxArtifactHTMLInput+1)); !errors.Is(err, errArtifactHTMLInput) {
		t.Fatalf("oversized HTML: %v", err)
	}
	if _, err := renderArtifactHTML(scope, file, []byte{0xff}); err == nil {
		t.Fatal("invalid UTF-8 preview succeeded")
	}

	t.Run("asset size and count", func(t *testing.T) {
		artifactHTMLFixture(t, dir, "oversized.png", make([]byte, maxArtifactHTMLImage+1))
		artifactHTMLFixture(t, dir, "oversized.css", []byte(".oversized{}"+strings.Repeat(" ", maxArtifactHTMLSheet)))
		var source strings.Builder
		source.WriteString(`<img src="oversized.png"><link rel="stylesheet" href="oversized.css">`)
		for i := range maxArtifactHTMLFiles {
			name := fmt.Sprintf("image-%d.png", i)
			artifactHTMLFixture(t, dir, name, image)
			fmt.Fprintf(&source, `<img src="%s">`, name)
		}
		data, err := renderArtifactHTML(scope, file, []byte(source.String()))
		if err != nil {
			t.Fatal(err)
		}
		out := string(data)
		if count := strings.Count(out, "data:image/png;base64,"); count != maxArtifactHTMLFiles-2 {
			t.Fatalf("got %d assets before reaching the file limit", count)
		}
		if strings.Contains(out, "oversized") {
			t.Fatal("oversized asset included")
		}
	})

	t.Run("aggregate asset bytes", func(t *testing.T) {
		large := make([]byte, maxArtifactHTMLImage)
		copy(large, image)
		artifactHTMLFixture(t, dir, "first-large.png", large)
		artifactHTMLFixture(t, dir, "second-large.png", large)
		artifactHTMLFixture(t, dir, "small.png", image)
		source := `<img src="first-large.png"><img src="second-large.png"><img src="small.png">`
		data, err := renderArtifactHTML(scope, file, []byte(source))
		if err != nil {
			t.Fatal(err)
		}
		if count := strings.Count(string(data), "data:image/png;base64,"); count != 2 {
			t.Fatalf("got %d assets before reaching the aggregate size limit", count)
		}
	})

	t.Run("output bytes", func(t *testing.T) {
		_, err := renderArtifactHTML(scope, file, []byte(strings.Repeat(`<img src="first-large.png">`, 4)))
		if !errors.Is(err, errArtifactHTMLOutput) {
			t.Fatalf("oversized output: %v", err)
		}
	})
}
