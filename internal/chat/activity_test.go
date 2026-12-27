package chat

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestActivityExcerptBoundsAndCredentials(t *testing.T) {
	raw := "ready\n\x1b[31mcoloured\x1b[0m\nToken: hunter2\nAuthorization: Basic dGVzdA==\n" +
		"at /Users/local/project/run\nhttps://example.org/manual?page=2#auth\n\x1b]8;;file:///private/test\aordinary\x1b]8;;\a"
	got := ActivityText(raw)
	if want := "ready\ncoloured\nat [local path]\nhttps://example.org/manual\nordinary"; got != want {
		t.Fatalf("excerpt = %q, want %q", got, want)
	}
	if got := ActivityText("before\n-----BEGIN OPENSSH PRIVATE KEY-----\ncontents"); got != "" {
		t.Fatalf("credential block = %q", got)
	}
	long := ActivityText(strings.Repeat("漢字", 1000))
	if len(long) > MaxActivityDetail || !utf8.ValidString(long) || !strings.HasSuffix(long, "…") {
		t.Fatal("excerpt was not bounded at a rune boundary")
	}
	if got := ActivityCommand(json.RawMessage(`["/bin/zsh","-lc","printf 'ready'"]`)); got != "printf 'ready'" {
		t.Fatalf("command = %q", got)
	}
	if got := ActivityCommand(json.RawMessage(`"curl --token very-short-credential https://example.org"`)); got != "" {
		t.Fatal("unsafe command was published")
	}
}

func TestActivityURLsAndMCPFields(t *testing.T) {
	got := ActivityLinks("file:///tmp/note", "javascript:alert(1)", "https://user:pass@example.org/a",
		"http://127.0.0.1", "https://example.org/a?q=one#two", "https://example.org/a", "https://example.org/a?token=example")
	if want := []string{"https://example.org/a"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("links = %v, want %v", got, want)
	}
	args := ActivityParameters(json.RawMessage(`{"query":"test query","limit":3,"access_token":"hidden","nested":{"token":"hidden"},"private_reasoning":"hidden"}`))
	if args != "limit: 3\nnested\nquery: test query" {
		t.Fatalf("parameter preview = %q", args)
	}
	result, links := ActivityMCPResult(json.RawMessage(`{"content":[{"type":"text","text":"Found one row"},{"type":"image","data":"hidden"},{"type":"resource_link","uri":"https://example.org/artifact"}],"_meta":{"instructions":"hidden"}}`))
	if result != "Found one row" || !reflect.DeepEqual(links, []string{"https://example.org/artifact"}) {
		t.Fatalf("result = %q, links = %v", result, links)
	}
}

func TestActivityKeepsCredentialFreeLocalPreviewAddresses(t *testing.T) {
	got := ActivityText("Local: http://localhost:5173/docs?signature=hidden#state\n" +
		"Other: http://user:pass@localhost:5173\nWrong port: http://127.0.0.1:22\n" +
		"IPv6: http://[::1]:3000/")
	want := "Local: http://localhost:5173/docs\nOther: [link omitted]\nWrong port: [link omitted]\nIPv6: http://[::1]:3000/"
	if got != want {
		t.Fatalf("development addresses = %q, want %q", got, want)
	}
}

func TestActivityFilePreview(t *testing.T) {
	if got := ActivityFilePreview("demo.txt", "HELLO_QA_123\n"); got != "+HELLO_QA_123" {
		t.Fatal(got)
	}
	for _, tc := range [][2]string{{".env", "value"}, {".secret.txt", "hidden"}, {"settings.pem", "value"}, {"main.ts", "ok\nconst password = 'invisible'\nmore"}, {"file.md", "contains\x00binary"}} {
		if ActivityFilePreview(tc[0], tc[1]) != "" {
			t.Fatal("unexpected preview", tc[0])
		}
	}
}
