package teammates

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Dependencies: what the user's repos use, read from their manifests on
// disk, and the GitHub repo each resolves to through its registry. They
// suggest guests ("Because web uses @tanstack/react-query") and say where
// a guest fits the user's code.

// Ecosystems a dependency comes from.
const (
	EcoNPM       = "npm"
	EcoPyPI      = "pypi"
	EcoMaven     = "maven"
	EcoGo        = "go"
	EcoCargo     = "cargo"
	EcoTerraform = "terraform"
)

// Dep is one dependency: its ecosystem, its name (group:artifact for
// Maven) and whether it is direct (not dev, test or indirect).
type Dep struct {
	Eco    string `json:"eco"`
	Name   string `json:"name"`
	Direct bool   `json:"direct"`
}

// Key is a dependency's identity across repos: "npm:react".
func (d Dep) Key() string { return d.Eco + ":" + strings.ToLower(d.Name) }

// Short is how a reason names it: the artifact for Maven, else the name.
func (d Dep) Short() string {
	if d.Eco == EcoMaven {
		if _, a, ok := strings.Cut(d.Name, ":"); ok {
			return a
		}
	}
	return d.Name
}

// ---- reading a checkout ----

// maxManifestDepth is how deep in a repo manifests are read.
const maxManifestDepth = 3

var langByExt = map[string]string{
	".go": "Go", ".rs": "Rust", ".py": "Python", ".kt": "Kotlin", ".kts": "Kotlin", ".java": "Java",
	".ts": "TypeScript", ".tsx": "TypeScript", ".js": "JavaScript", ".jsx": "JavaScript", ".mjs": "JavaScript",
	".swift": "Swift", ".rb": "Ruby", ".tf": "Terraform", ".scala": "Scala", ".cs": "C#", ".cpp": "C++",
	".cc": "C++", ".c": "C", ".php": "PHP", ".ex": "Elixir", ".exs": "Elixir", ".sql": "SQL", ".dart": "Dart",
}

// ExtLanguage is the language a file's extension says, or "".
func ExtLanguage(file string) string { return langByExt[strings.ToLower(path.Ext(file))] }

// files lists a checkout's tracked files, or walks it when it isn't a git
// checkout, skipping what is never source.
func files(dir string) []string {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", dir, "ls-files")
	var out bytes.Buffer
	cmd.Stdout = &out
	if cmd.Run() == nil && out.Len() > 0 {
		return strings.Split(strings.TrimSpace(out.String()), "\n")
	}
	var list []string
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "vendor", "build", "dist", ".venv", "venv", "target", ".gradle":
				return filepath.SkipDir
			}
			return nil
		}
		if rel, err := filepath.Rel(dir, p); err == nil {
			list = append(list, filepath.ToSlash(rel))
		}
		if len(list) > 50000 {
			return filepath.SkipAll
		}
		return nil
	})
	return list
}

// ScanRepo reads a checkout on disk: its languages, most files first (at
// most 3, each with at least 5% of the source files), and its
// dependencies from every manifest near the top. Nothing goes over the
// network.
func ScanRepo(dir string) (langs []string, deps []Dep) {
	count := map[string]int{}
	total := 0
	seen := map[string]bool{}
	add := func(ds []Dep) {
		for _, d := range ds {
			if d.Name == "" {
				continue
			}
			k := d.Key()
			if seen[k] {
				if d.Direct {
					for i := range deps {
						if deps[i].Key() == k {
							deps[i].Direct = true
						}
					}
				}
				continue
			}
			seen[k] = true
			deps = append(deps, d)
		}
	}
	terraform := false
	for _, f := range files(dir) {
		// Gradle's Kotlin scripts are build files, not the repo's Kotlin.
		if l := ExtLanguage(f); l != "" && !strings.HasSuffix(f, ".gradle.kts") {
			count[l]++
			total++
			if l == "Terraform" {
				terraform = true
			}
		}
		if strings.Count(f, "/") >= maxManifestDepth || strings.Contains(f, "node_modules/") || strings.Contains(f, "vendor/") {
			continue
		}
		base := path.Base(f)
		read := func() []byte {
			b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(f)))
			if err != nil || len(b) > 2<<20 {
				return nil
			}
			return b
		}
		switch {
		case base == "package.json":
			add(ParsePackageJSON(read()))
		case base == "pyproject.toml":
			add(ParsePyproject(read()))
		case strings.HasPrefix(base, "requirements") && strings.HasSuffix(base, ".txt"):
			add(ParseRequirements(read(), !strings.Contains(base, "dev") && !strings.Contains(base, "test")))
		case base == "libs.versions.toml":
			add(ParseVersionCatalog(read()))
		case base == "build.gradle" || base == "build.gradle.kts":
			add(ParseGradle(read()))
		case base == "go.mod":
			add(ParseGoMod(read()))
		case base == "Cargo.toml":
			add(ParseCargo(read()))
		case strings.HasSuffix(base, ".tf"):
			add(ParseTerraform(read()))
		}
	}
	if terraform {
		// Terraform the language: its own reviewers.
		add([]Dep{{Eco: EcoTerraform, Name: "terraform", Direct: true}})
	}
	type lc struct {
		l string
		n int
	}
	var ls []lc
	for l, n := range count {
		if total > 0 && n*20 >= total {
			ls = append(ls, lc{l, n})
		}
	}
	sort.Slice(ls, func(i, j int) bool {
		if ls[i].n != ls[j].n {
			return ls[i].n > ls[j].n
		}
		return ls[i].l < ls[j].l
	})
	for i, x := range ls {
		if i == 3 {
			break
		}
		langs = append(langs, x.l)
	}
	return langs, deps
}

// ParsePackageJSON reads dependencies (direct) and devDependencies.
func ParsePackageJSON(b []byte) []Dep {
	var p struct {
		Deps    map[string]any `json:"dependencies"`
		DevDeps map[string]any `json:"devDependencies"`
	}
	if json.Unmarshal(b, &p) != nil {
		return nil
	}
	var out []Dep
	for _, n := range sortedKeys(p.Deps) {
		out = append(out, Dep{Eco: EcoNPM, Name: n, Direct: true})
	}
	for _, n := range sortedKeys(p.DevDeps) {
		out = append(out, Dep{Eco: EcoNPM, Name: n})
	}
	return out
}

func sortedKeys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

var pyNameRE = regexp.MustCompile(`^\s*([A-Za-z0-9][A-Za-z0-9._-]*)`)

// pyName is a requirement's distribution name: "fastapi" from
// "fastapi[all]>=0.110; python_version>'3.9'".
func pyName(req string) string {
	m := pyNameRE.FindStringSubmatch(req)
	if m == nil {
		return ""
	}
	return strings.ToLower(m[1])
}

// tomlSections splits a TOML file into its [section] bodies, keeping
// multi-line arrays whole.
func tomlSections(b []byte) map[string][]string {
	out := map[string][]string{}
	sec := ""
	var pending strings.Builder
	depth := 0
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		if i := strings.Index(line, " #"); i >= 0 && !strings.Contains(line[:i], `"`) {
			line = line[:i]
		}
		t := strings.TrimSpace(line)
		if depth == 0 && strings.HasPrefix(t, "[") && strings.HasSuffix(t, "]") && !strings.Contains(t, "=") {
			sec = strings.Trim(t, "[] ")
			continue
		}
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		pending.WriteString(t + " ")
		depth += strings.Count(t, "[") + strings.Count(t, "{") - strings.Count(t, "]") - strings.Count(t, "}")
		if depth <= 0 {
			out[sec] = append(out[sec], strings.TrimSpace(pending.String()))
			pending.Reset()
			depth = 0
		}
	}
	return out
}

var quotedRE = regexp.MustCompile(`"([^"]*)"|'([^']*)'`)

func quoted(s string) []string {
	var out []string
	for _, m := range quotedRE.FindAllStringSubmatch(s, -1) {
		out = append(out, m[1]+m[2])
	}
	return out
}

func tomlKey(entry string) (string, string) {
	k, v, ok := strings.Cut(entry, "=")
	if !ok {
		return "", ""
	}
	return strings.Trim(strings.TrimSpace(k), `"'`), strings.TrimSpace(v)
}

// ParsePyproject reads [project] dependencies (direct), optional and
// Poetry's dependencies (direct) and dev groups.
func ParsePyproject(b []byte) []Dep {
	secs := tomlSections(b)
	var out []Dep
	for _, e := range secs["project"] {
		if k, v := tomlKey(e); k == "dependencies" {
			for _, r := range quoted(v) {
				if n := pyName(r); n != "" {
					out = append(out, Dep{Eco: EcoPyPI, Name: n, Direct: true})
				}
			}
		}
	}
	for sec, entries := range secs {
		direct := sec == "tool.poetry.dependencies"
		dev := strings.HasPrefix(sec, "tool.poetry.group.") || sec == "tool.poetry.dev-dependencies" || sec == "project.optional-dependencies" || sec == "dependency-groups"
		if !direct && !dev {
			continue
		}
		for _, e := range entries {
			k, v := tomlKey(e)
			if sec == "project.optional-dependencies" || sec == "dependency-groups" {
				for _, r := range quoted(v) {
					if n := pyName(r); n != "" {
						out = append(out, Dep{Eco: EcoPyPI, Name: n})
					}
				}
				continue
			}
			if k == "" || strings.EqualFold(k, "python") {
				continue
			}
			out = append(out, Dep{Eco: EcoPyPI, Name: strings.ToLower(k), Direct: direct})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// ParseRequirements reads a requirements file; direct says whether its
// lines are (not a dev or test file).
func ParseRequirements(b []byte, direct bool) []Dep {
	var out []Dep
	for _, line := range strings.Split(string(b), "\n") {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "#") || strings.HasPrefix(t, "-") || strings.Contains(t, "://") {
			continue
		}
		if n := pyName(t); n != "" {
			out = append(out, Dep{Eco: EcoPyPI, Name: n, Direct: direct})
		}
	}
	return out
}

var gavRE = regexp.MustCompile(`^([A-Za-z0-9_.-]+):([A-Za-z0-9_.-]+)`)

// ParseVersionCatalog reads gradle/libs.versions.toml's [libraries]:
// module = "g:a", "g:a:v", or group = and name =. All count as direct;
// what the build uses for tests isn't said there.
func ParseVersionCatalog(b []byte) []Dep {
	var out []Dep
	for _, e := range tomlSections(b)["libraries"] {
		_, v := tomlKey(e)
		ga := ""
		if strings.HasPrefix(v, "{") {
			fields := map[string]string{}
			for _, part := range strings.Split(strings.Trim(v, "{} "), ",") {
				k, val := tomlKey(part)
				fields[k] = strings.Trim(val, `"' `)
			}
			if m := fields["module"]; m != "" {
				ga = m
			} else if fields["group"] != "" && fields["name"] != "" {
				ga = fields["group"] + ":" + fields["name"]
			}
		} else if q := quoted(v); len(q) > 0 {
			ga = q[0]
		}
		if m := gavRE.FindStringSubmatch(ga); m != nil {
			out = append(out, Dep{Eco: EcoMaven, Name: m[1] + ":" + m[2], Direct: true})
		}
	}
	return out
}

var gradleDepRE = regexp.MustCompile(`(?m)^\s*(implementation|api|compileOnly|runtimeOnly|kapt|ksp|annotationProcessor|testImplementation|testRuntimeOnly|testCompileOnly|androidTestImplementation)\s*\(?\s*(?:platform\()?\s*["']([A-Za-z0-9_.-]+):([A-Za-z0-9_.-]+)(?::[^"']*)?["']`)

// ParseGradle reads the coordinates written out in build.gradle(.kts);
// test configurations aren't direct. Catalog references (libs.x) are read
// from the catalog instead.
func ParseGradle(b []byte) []Dep {
	var out []Dep
	for _, m := range gradleDepRE.FindAllStringSubmatch(string(b), -1) {
		test := strings.HasPrefix(m[1], "test") || strings.HasPrefix(m[1], "androidTest")
		out = append(out, Dep{Eco: EcoMaven, Name: m[2] + ":" + m[3], Direct: !test})
	}
	return out
}

// ParseGoMod reads require lines; "// indirect" ones aren't direct.
func ParseGoMod(b []byte) []Dep {
	var out []Dep
	in := false
	for _, line := range strings.Split(string(b), "\n") {
		t := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(t, "require ("):
			in = true
			continue
		case in && t == ")":
			in = false
			continue
		case strings.HasPrefix(t, "require "):
			t = strings.TrimSpace(strings.TrimPrefix(t, "require "))
		case !in:
			continue
		}
		f := strings.Fields(t)
		if len(f) >= 2 && !strings.HasPrefix(f[0], "//") {
			out = append(out, Dep{Eco: EcoGo, Name: f[0], Direct: !strings.Contains(t, "// indirect")})
		}
	}
	return out
}

// ParseCargo reads [dependencies] (direct), [dev-dependencies] and
// [build-dependencies].
func ParseCargo(b []byte) []Dep {
	var out []Dep
	for sec, entries := range tomlSections(b) {
		direct := sec == "dependencies" || (strings.HasSuffix(sec, ".dependencies") && !strings.Contains(sec, "dev-") && !strings.Contains(sec, "build-"))
		dev := sec == "dev-dependencies" || sec == "build-dependencies" || strings.HasSuffix(sec, ".dev-dependencies")
		if !direct && !dev {
			continue
		}
		for _, e := range entries {
			if k, _ := tomlKey(e); k != "" {
				out = append(out, Dep{Eco: EcoCargo, Name: k, Direct: direct})
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

var tfSourceRE = regexp.MustCompile(`source\s*=\s*"([A-Za-z0-9_-]+/[A-Za-z0-9_-]+)"`)

// ParseTerraform reads required providers' sources ("hashicorp/aws").
// Module sources with a registry host or a path aren't providers.
func ParseTerraform(b []byte) []Dep {
	var out []Dep
	for _, m := range tfSourceRE.FindAllStringSubmatch(string(b), -1) {
		out = append(out, Dep{Eco: EcoTerraform, Name: strings.ToLower(m[1]), Direct: true})
	}
	return out
}

// ---- resolving to GitHub ----

// UserAgent is what Lasagna calls itself to package registries (crates.io
// asks for one).
const UserAgent = "lasagna-guest-suggestions (https://github.com/vaibhavkaul/lasagna)"

// maxRegistry is the most one registry answer may take.
const maxRegistry = 8 << 20

// ErrNotFound means the registry has no such package.
var ErrNotFound = errors.New("not in the registry")

// Fetch GETs a registry's JSON. Tests replace it; the real one is never
// run by them.
var Fetch = func(ctx context.Context, u string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", UserAgent)
	req.Header.Set("Accept", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, ErrNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", u, resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxRegistry+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxRegistry {
		return nil, fmt.Errorf("%s: the answer is too big", u)
	}
	return b, nil
}

var ghRepoRE = regexp.MustCompile(`(?i)github\.com[/:]([A-Za-z0-9_.-]+)/([A-Za-z0-9_.-]+)`)

// GitHubRepo is the owner/name in a link to GitHub, in any of the shapes
// registries use (git+https, git+ssh, git@, with .git or a path after),
// or "".
func GitHubRepo(s string) string {
	m := ghRepoRE.FindStringSubmatch(s)
	if m == nil {
		return ""
	}
	name := strings.TrimSuffix(m[2], ".git")
	if name == "" || m[1] == "sponsors" || m[1] == "orgs" {
		return ""
	}
	return m[1] + "/" + name
}

// jvmRepos maps well-known Maven coordinates to their repos: a
// group:artifact prefix, or a group and its subgroups. Maven Central has
// no reliable source link, so this is the map.
var jvmRepos = map[string]string{
	"com.squareup.okhttp3":                               "square/okhttp",
	"com.squareup.retrofit2":                             "square/retrofit",
	"com.squareup.okio":                                  "square/okio",
	"com.squareup.moshi":                                 "square/moshi",
	"com.squareup.wire":                                  "square/wire",
	"com.squareup:kotlinpoet":                            "square/kotlinpoet",
	"com.squareup.sqldelight":                            "sqldelight/sqldelight",
	"app.cash.sqldelight":                                "sqldelight/sqldelight",
	"org.jetbrains.kotlinx:kotlinx-coroutines":           "Kotlin/kotlinx.coroutines",
	"org.jetbrains.kotlinx:kotlinx-serialization":        "Kotlin/kotlinx.serialization",
	"org.jetbrains.kotlinx:kotlinx-datetime":             "Kotlin/kotlinx-datetime",
	"org.jetbrains.kotlin":                               "JetBrains/kotlin",
	"io.ktor":                                            "ktorio/ktor",
	"org.jooq":                                           "jOOQ/jOOQ",
	"org.flywaydb":                                       "flyway/flyway",
	"org.springframework.boot":                           "spring-projects/spring-boot",
	"org.springframework.security":                       "spring-projects/spring-security",
	"org.springframework.kafka":                          "spring-projects/spring-kafka",
	"org.springframework":                                "spring-projects/spring-framework",
	"com.fasterxml.jackson.module:jackson-module-kotlin": "FasterXML/jackson-module-kotlin",
	"com.fasterxml.jackson":                              "FasterXML/jackson-databind",
	"tools.jackson.module:jackson-module-kotlin":         "FasterXML/jackson-module-kotlin",
	"tools.jackson":                                      "FasterXML/jackson-databind",
	"com.google.guava":                                   "google/guava",
	"com.google.code.gson":                               "google/gson",
	"com.google.dagger":                                  "google/dagger",
	"com.google.protobuf":                                "protocolbuffers/protobuf",
	"io.grpc":                                            "grpc/grpc-java",
	"io.mockk":                                           "mockk/mockk",
	"org.mockito.kotlin":                                 "mockito/mockito-kotlin",
	"org.mockito":                                        "mockito/mockito",
	"org.junit":                                          "junit-team/junit-framework",
	"org.assertj":                                        "assertj/assertj",
	"io.kotest":                                          "kotest/kotest",
	"org.testcontainers":                                 "testcontainers/testcontainers-java",
	"io.micrometer":                                      "micrometer-metrics/micrometer",
	"ch.qos.logback":                                     "qos-ch/logback",
	"org.slf4j":                                          "qos-ch/slf4j",
	"io.github.resilience4j":                             "resilience4j/resilience4j",
	"com.zaxxer":                                         "brettwooldridge/HikariCP",
	"org.postgresql":                                     "pgjdbc/pgjdbc",
	"io.sentry":                                          "getsentry/sentry-java",
	"software.amazon.awssdk":                             "aws/aws-sdk-java-v2",
	"io.reactivex.rxjava3":                               "ReactiveX/RxJava",
	"org.apache.kafka":                                   "apache/kafka",
	"io.netty":                                           "netty/netty",
	"com.github.ben-manes.caffeine":                      "ben-manes/caffeine",
	"io.arrow-kt":                                        "arrow-kt/arrow",
	"org.hibernate":                                      "hibernate/hibernate-orm",
	"io.jsonwebtoken":                                    "jwtk/jjwt",
	"com.auth0":                                          "auth0/java-jwt",
}

// JVMRepo is a Maven coordinate's repo from the built-in map: the longest
// group:artifact prefix, then the longest group, or "".
func JVMRepo(coord string) string {
	group, artifact, _ := strings.Cut(coord, ":")
	best, bestLen := "", 0
	for k, repo := range jvmRepos {
		kg, ka, hasArtifact := strings.Cut(k, ":")
		ok := false
		switch {
		case hasArtifact:
			ok = group == kg && strings.HasPrefix(artifact, ka)
		default:
			ok = group == k || strings.HasPrefix(group, k+".")
		}
		// An artifact prefix beats any group match.
		score := len(k)
		if hasArtifact {
			score += 1000
		}
		if ok && score > bestLen {
			best, bestLen = repo, score
		}
	}
	return best
}

// goHosts maps vanity Go module hosts to GitHub owners.
var goHosts = map[string]string{
	"golang.org/x/":            "golang/",
	"k8s.io/":                  "kubernetes/",
	"sigs.k8s.io/":             "kubernetes-sigs/",
	"go.uber.org/":             "uber-go/",
	"go.opentelemetry.io/otel": "open-telemetry/opentelemetry-go",
}

// GoRepo is a Go module path's repo, or "".
func GoRepo(module string) string {
	switch {
	case strings.HasPrefix(module, "github.com/"):
		parts := strings.Split(module, "/")
		if len(parts) >= 3 {
			return parts[1] + "/" + parts[2]
		}
		return ""
	case strings.HasPrefix(module, "gopkg.in/yaml."):
		return "go-yaml/yaml"
	case module == "google.golang.org/grpc":
		return "grpc/grpc-go"
	case module == "google.golang.org/protobuf":
		return "protocolbuffers/protobuf-go"
	case strings.HasPrefix(module, "cloud.google.com/go"):
		return "googleapis/google-cloud-go"
	}
	for host, owner := range goHosts {
		if strings.HasPrefix(module, host) {
			if !strings.HasSuffix(owner, "/") {
				return owner
			}
			name := strings.Split(strings.TrimPrefix(module, host), "/")[0]
			if name != "" {
				return owner + name
			}
		}
	}
	return ""
}

// Resolve is the GitHub repo (owner/name) a dependency's source lives in,
// through its registry: the npm registry's repository.url, PyPI's
// project_urls or home_page, crates.io's repository, the module path for
// Go, the built-in map for Maven, the provider's repo for Terraform. ""
// with no error means the registry doesn't say.
func Resolve(ctx context.Context, d Dep) (string, error) {
	switch d.Eco {
	case EcoGo:
		return GoRepo(d.Name), nil
	case EcoMaven:
		return JVMRepo(d.Name), nil
	case EcoTerraform:
		if d.Name == "terraform" {
			return "hashicorp/terraform", nil
		}
		ns, name, ok := strings.Cut(d.Name, "/")
		if !ok {
			return "", nil
		}
		return ns + "/terraform-provider-" + name, nil
	case EcoNPM:
		b, err := Fetch(ctx, "https://registry.npmjs.org/"+strings.Replace(url.PathEscape(d.Name), "%40", "@", 1)+"/latest")
		if err != nil {
			return "", err
		}
		var p struct {
			Repository json.RawMessage `json:"repository"`
			Homepage   string          `json:"homepage"`
		}
		if err := json.Unmarshal(b, &p); err != nil {
			return "", err
		}
		var s string
		if json.Unmarshal(p.Repository, &s) != nil {
			var o struct {
				URL string `json:"url"`
			}
			_ = json.Unmarshal(p.Repository, &o)
			s = o.URL
		}
		if r := GitHubRepo(s); r != "" {
			return r, nil
		}
		if strings.HasPrefix(s, "github:") {
			return strings.TrimPrefix(s, "github:"), nil
		}
		return GitHubRepo(p.Homepage), nil
	case EcoPyPI:
		b, err := Fetch(ctx, "https://pypi.org/pypi/"+url.PathEscape(d.Name)+"/json")
		if err != nil {
			return "", err
		}
		var p struct {
			Info struct {
				ProjectURLs map[string]string `json:"project_urls"`
				HomePage    string            `json:"home_page"`
			} `json:"info"`
		}
		if err := json.Unmarshal(b, &p); err != nil {
			return "", err
		}
		// The source first, then anything on GitHub.
		for _, k := range []string{"Source", "Source Code", "source", "Repository", "repository", "Code", "GitHub", "Github", "Homepage", "homepage"} {
			if r := GitHubRepo(p.Info.ProjectURLs[k]); r != "" {
				return r, nil
			}
		}
		keys := make([]string, 0, len(p.Info.ProjectURLs))
		for k := range p.Info.ProjectURLs {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if r := GitHubRepo(p.Info.ProjectURLs[k]); r != "" && !strings.Contains(strings.ToLower(k), "fund") {
				return r, nil
			}
		}
		return GitHubRepo(p.Info.HomePage), nil
	case EcoCargo:
		b, err := Fetch(ctx, "https://crates.io/api/v1/crates/"+url.PathEscape(d.Name))
		if err != nil {
			return "", err
		}
		var p struct {
			Crate struct {
				Repository string `json:"repository"`
				Homepage   string `json:"homepage"`
			} `json:"crate"`
		}
		if err := json.Unmarshal(b, &p); err != nil {
			return "", err
		}
		if r := GitHubRepo(p.Crate.Repository); r != "" {
			return r, nil
		}
		return GitHubRepo(p.Crate.Homepage), nil
	}
	return "", nil
}

// ImportToken is what a source file that uses a dependency likely holds:
// the npm name, the Python module, the Go module path, the JVM package,
// the crate's module name. "" for none.
func ImportToken(d Dep) string {
	switch d.Eco {
	case EcoNPM, EcoGo:
		return d.Name
	case EcoPyPI:
		return strings.ReplaceAll(d.Name, "-", "_")
	case EcoCargo:
		return strings.ReplaceAll(d.Name, "-", "_") + "::"
	case EcoMaven:
		group, _, _ := strings.Cut(d.Name, ":")
		parts := strings.Split(group, ".")
		return parts[len(parts)-1]
	}
	return ""
}
