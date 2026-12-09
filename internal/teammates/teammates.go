// Package teammates keeps profiles of how the people the user works with
// review and write code: collected with gh from what the user's login can
// already see, summed up by one headless Claude pass, checked in Go, and
// kept in ~/.lasagna/teammates as a readable Markdown file with a JSON
// sidecar. The user's own edits are kept apart from what was built, so a
// refresh never loses them.
package teammates

import (
	"crypto/rand"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// RefreshEvery is how old a profile gets before it is built again.
const RefreshEvery = 14 * 24 * time.Hour

// GuestRefreshEvery is the same for a guest: public reviews change slowly.
const GuestRefreshEvery = 30 * 24 * time.Hour

// IsGuest reports whether a profile is a guest's, built from public
// GitHub.
func IsGuest(t api.Teammate) bool { return t.Source == api.SourceGuest }

// GuestLabel is what every guest surface says.
const GuestLabel = "guest · simulated from public reviews"

// Ranges a profile can read back over.
const (
	Since3m = "3m"
	Since6m = "6m"
	Since1y = "1y"
	Since2y = "2y"
)

// SinceTime is the start of a range, from now.
func SinceTime(since string, now time.Time) time.Time {
	switch since {
	case Since3m:
		return now.AddDate(0, -3, 0)
	case Since1y:
		return now.AddDate(-1, 0, 0)
	case Since2y:
		return now.AddDate(-2, 0, 0)
	}
	return now.AddDate(0, -6, 0)
}

// SinceLabel is "the last 6 months".
func SinceLabel(since string) string {
	switch since {
	case Since3m:
		return "the last 3 months"
	case Since1y:
		return "the last year"
	case Since2y:
		return "the last 2 years"
	}
	return "the last 6 months"
}

// ParseSince is a range as typed: 3m, 6m, 1y or 2y, and 12m and 24m for
// the last two.
func ParseSince(since string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(since)) {
	case Since3m:
		return Since3m, true
	case Since6m:
		return Since6m, true
	case Since1y, "12m":
		return Since1y, true
	case Since2y, "24m":
		return Since2y, true
	}
	return "", false
}

// CleanSince is a known range, 6m by default.
func CleanSince(since string) string {
	if s, ok := ParseSince(since); ok {
		return s
	}
	return Since6m
}

var loginRE = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})$`)

// ValidLogin reports whether s can be a GitHub login. Logins name files, so
// nothing else is let through.
func ValidLogin(s string) bool { return loginRE.MatchString(s) }

// CleanLogin trims a login as typed: spaces, an @, a profile URL.
func CleanLogin(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "https://github.com/")
	s = strings.TrimPrefix(s, "github.com/")
	s = strings.TrimPrefix(s, "@")
	return strings.Trim(s, "/")
}

// FirstName is what the UIs call someone: their name's first word, or
// their login.
func FirstName(t api.Teammate) string {
	if f := strings.Fields(t.Name); len(f) > 0 {
		return f[0]
	}
	return t.Login
}

// Display is "Dana Ortiz", or the login.
func Display(t api.Teammate) string {
	if strings.TrimSpace(t.Name) != "" {
		return strings.TrimSpace(t.Name)
	}
	return t.Login
}

// ---- edits ----

// Kinds of edit.
const (
	EditChange = "change"
	EditAdd    = "add"
	EditDelete = "delete"
)

// Edit is one change the user made to a profile: a line's new words, a
// line taken out, or a line added. Target is the line's id; an added
// line's id is its own.
type Edit struct {
	Section string `json:"section"`
	Op      string `json:"op"`
	Target  string `json:"target"`
	Text    string `json:"text,omitempty"`
	At      int64  `json:"at"`
}

// File is the JSON sidecar: the profile as built, and the user's edits.
type File struct {
	Version int          `json:"version"`
	Profile api.Teammate `json:"profile"`
	Edits   []Edit       `json:"edits"`
}

func sectionLines(t *api.Teammate, section string) *[]api.ProfileLine {
	switch section {
	case api.SectionAsks:
		return &t.Asks
	case api.SectionStyle:
		return &t.Style
	case api.SectionBlocks:
		return &t.Blocks
	case api.SectionReviews:
		return &t.Reviews
	}
	return nil
}

// Sections are the editable sections, in page order.
var Sections = []string{api.SectionAsks, api.SectionStyle, api.SectionBlocks, api.SectionReviews}

func newEditID() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return "e-" + hex.EncodeToString(b)
}

// LineID is a built line's id: its section and words, so the same line
// keeps its id across refreshes.
func LineID(section, text string) string {
	norm := strings.Join(strings.Fields(strings.ToLower(text)), " ")
	sum := sha1.Sum([]byte(section + "\x00" + norm))
	return section[:1] + "-" + hex.EncodeToString(sum[:4])
}

// Merged is the profile with the user's edits applied. A changed line that
// a refresh dropped stays, as the user's own line; a deleted line stays
// deleted if it comes back.
func Merged(f File) api.Teammate {
	t := f.Profile
	for _, sec := range Sections {
		p := sectionLines(&t, sec)
		lines := append([]api.ProfileLine{}, (*p)...)
		for _, e := range f.Edits {
			if e.Section != sec {
				continue
			}
			i := -1
			for k, l := range lines {
				if l.ID == e.Target {
					i = k
					break
				}
			}
			switch e.Op {
			case EditChange:
				if i >= 0 {
					lines[i].Text, lines[i].Mine = e.Text, true
				} else {
					lines = append(lines, api.ProfileLine{ID: e.Target, Text: e.Text, Mine: true})
				}
			case EditDelete:
				if i >= 0 {
					lines = append(lines[:i], lines[i+1:]...)
				}
			case EditAdd:
				if i < 0 {
					lines = append(lines, api.ProfileLine{ID: e.Target, Text: e.Text, Mine: true})
				}
			}
		}
		if lines == nil && sec != api.SectionReviews {
			lines = []api.ProfileLine{}
		}
		*p = lines
	}
	if t.Repos == nil {
		t.Repos = []string{}
	}
	if t.Areas == nil {
		t.Areas = []api.ProfileArea{}
	}
	return t
}

// ErrNoLine means an edit names a line the profile doesn't have.
var ErrNoLine = errors.New("no such line")

// ApplyEdit adds the user's edit to the file. Changing a line again
// replaces the earlier change; deleting a line the user added forgets it.
func ApplyEdit(f *File, e api.ProfileEdit, now time.Time) (string, error) {
	if sectionLines(&f.Profile, e.Section) == nil {
		return "", fmt.Errorf("%q isn't a section (asks, style, blocks or reviews)", e.Section)
	}
	text := oneLine(e.Text, 200)
	merged := Merged(*f)
	if e.ID == "" {
		if e.Delete {
			return "", errors.New("say which line to delete")
		}
		if text == "" {
			return "", errors.New("say what the line is")
		}
		id := newEditID()
		f.Edits = append(f.Edits, Edit{Section: e.Section, Op: EditAdd, Target: id, Text: text, At: now.Unix()})
		return id, nil
	}
	found := false
	for _, l := range *sectionLines(&merged, e.Section) {
		if l.ID == e.ID {
			found = true
		}
	}
	if !found {
		return "", ErrNoLine
	}
	keep := f.Edits[:0:0]
	added := false
	for _, old := range f.Edits {
		if old.Section == e.Section && old.Target == e.ID {
			if old.Op == EditAdd {
				added = true
				if !e.Delete {
					old.Text = text
					keep = append(keep, old)
				}
			}
			continue // an earlier change or delete of the same line
		}
		keep = append(keep, old)
	}
	f.Edits = keep
	switch {
	case added:
	case e.Delete:
		f.Edits = append(f.Edits, Edit{Section: e.Section, Op: EditDelete, Target: e.ID, At: now.Unix()})
	case text == "":
		return "", errors.New("say what the line is, or delete it")
	default:
		f.Edits = append(f.Edits, Edit{Section: e.Section, Op: EditChange, Target: e.ID, Text: text, At: now.Unix()})
	}
	return e.ID, nil
}

// oneLine trims s to one line of at most max runes.
func oneLine(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > max {
		s = strings.TrimSpace(string(r[:max-1])) + "…"
	}
	return s
}

// ---- files ----

// Dir is where profiles are kept.
func Dir(home string) string { return filepath.Join(home, "teammates") }

func jsonPath(dir, login string) string { return filepath.Join(dir, strings.ToLower(login)+".json") }
func mdPath(dir, login string) string   { return filepath.Join(dir, strings.ToLower(login)+".md") }
func avatarPath(dir, login string) string {
	return filepath.Join(dir, strings.ToLower(login)+".avatar")
}

// AvatarPath is the kept copy of someone's GitHub avatar.
func AvatarPath(dir, login string) string { return avatarPath(dir, login) }

var fileMu sync.Mutex

// ErrNoTeammate means there is no profile for that login.
var ErrNoTeammate = errors.New("no such teammate")

// Load reads one profile's file.
func Load(dir, login string) (File, error) {
	if !ValidLogin(login) {
		return File{}, ErrNoTeammate
	}
	fileMu.Lock()
	defer fileMu.Unlock()
	return load(dir, login)
}

func load(dir, login string) (File, error) {
	b, err := os.ReadFile(jsonPath(dir, login))
	if errors.Is(err, os.ErrNotExist) {
		return File{}, ErrNoTeammate
	}
	if err != nil {
		return File{}, err
	}
	var f File
	if err := json.Unmarshal(b, &f); err != nil {
		return File{}, fmt.Errorf("reading %s: %w", jsonPath(dir, login), err)
	}
	return f, nil
}

// Update reads a profile's file, changes it and writes it back, under one
// lock so a build and an edit can't lose each other's change.
func Update(dir, login string, change func(*File) error) (File, error) {
	if !ValidLogin(login) {
		return File{}, ErrNoTeammate
	}
	fileMu.Lock()
	defer fileMu.Unlock()
	f, err := load(dir, login)
	if err != nil {
		return f, err
	}
	if err := change(&f); err != nil {
		return f, err
	}
	return f, save(dir, f)
}

// Save writes a profile's sidecar and its Markdown.
func Save(dir string, f File) error {
	if !ValidLogin(f.Profile.Login) {
		return fmt.Errorf("%q isn't a GitHub login", f.Profile.Login)
	}
	fileMu.Lock()
	defer fileMu.Unlock()
	return save(dir, f)
}

func save(dir string, f File) error {
	f.Version = 1
	f.Profile.Build = nil
	if f.Edits == nil {
		f.Edits = []Edit{}
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	if err := writeAtomic(jsonPath(dir, f.Profile.Login), b); err != nil {
		return err
	}
	return writeAtomic(mdPath(dir, f.Profile.Login), []byte(Markdown(Merged(f))))
}

func writeAtomic(path string, b []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Remove deletes a profile, its Markdown and its avatar.
func Remove(dir, login string) error {
	if !ValidLogin(login) {
		return ErrNoTeammate
	}
	fileMu.Lock()
	defer fileMu.Unlock()
	if _, err := os.Stat(jsonPath(dir, login)); errors.Is(err, os.ErrNotExist) {
		return ErrNoTeammate
	}
	for _, p := range []string{jsonPath(dir, login), mdPath(dir, login), avatarPath(dir, login)} {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// List reads every profile, with edits applied, by name.
func List(dir string) ([]api.Teammate, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return []api.Teammate{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []api.Teammate{}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".json") {
			continue
		}
		f, err := Load(dir, strings.TrimSuffix(name, ".json"))
		if err != nil || f.Profile.Login == "" {
			continue
		}
		t := Merged(f)
		_, err = os.Stat(avatarPath(dir, t.Login))
		t.Avatar = err == nil
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(Display(out[i])) < strings.ToLower(Display(out[j]))
	})
	return out, nil
}

// Find is the teammate with a login, any case.
func Find(list []api.Teammate, login string) (api.Teammate, bool) {
	for _, t := range list {
		if strings.EqualFold(t.Login, login) {
			return t, true
		}
	}
	return api.Teammate{}, false
}

// ---- Markdown ----

type frontMatter struct {
	Login        string   `yaml:"login"`
	Name         string   `yaml:"name,omitempty"`
	Source       string   `yaml:"source,omitempty"`
	Strength     string   `yaml:"strength,omitempty"`
	Repos        []string `yaml:"repos"`
	Since        string   `yaml:"since"`
	ReadComments int      `yaml:"read_comments"`
	ReadPRs      int      `yaml:"read_prs"`
	Capped       string   `yaml:"capped,omitempty"`
	Updated      string   `yaml:"updated,omitempty"`
	Avatar       string   `yaml:"avatar_url,omitempty"`
}

// Markdown is the profile as a person reads it: front matter, then each
// section. Lines the user wrote say so.
func Markdown(t api.Teammate) string {
	fm := frontMatter{Login: t.Login, Name: t.Name, Source: t.Source, Strength: t.Strength, Repos: t.Repos, Since: t.Since,
		ReadComments: t.ReadComments, ReadPRs: t.ReadPRs, Capped: t.Capped, Avatar: t.AvatarURL}
	if fm.Repos == nil {
		fm.Repos = []string{}
	}
	if t.Updated > 0 {
		fm.Updated = time.Unix(t.Updated, 0).UTC().Format(time.RFC3339)
	}
	head, _ := yaml.Marshal(fm)
	first := FirstName(t)
	var b strings.Builder
	b.WriteString("---\n")
	b.Write(head)
	b.WriteString("---\n\n")
	fmt.Fprintf(&b, "# %s (@%s)\n\n", Display(t), t.Login)
	if IsGuest(t) {
		b.WriteString("A guest, " + GuestLabel + " on GitHub: a lens from their own projects, never your code. Lasagna never posts, mentions or contacts them.\n\n")
	}
	if t.Updated > 0 {
		fmt.Fprintf(&b, "Built from %s in %s, over %s. ", Counts(t), strings.Join(t.Repos, ", "), SinceLabel(t.Since))
		if t.Filtered > 0 {
			fmt.Fprintf(&b, "%d of their replies on their own PRs were left out. ", t.Filtered)
		}
	}
	b.WriteString("It describes how they review and write code; it doesn't rate anyone. Lines marked (your edit) are yours and stay when the profile refreshes. Edit it in Lasagna, not here: this file is rewritten.\n")
	section := func(title string, lines []api.ProfileLine) {
		fmt.Fprintf(&b, "\n## %s\n\n", title)
		if len(lines) == 0 {
			b.WriteString("Nothing yet.\n")
			return
		}
		for _, l := range lines {
			b.WriteString("- ")
			if l.Count > 0 {
				fmt.Fprintf(&b, "(%d) ", l.Count)
			}
			b.WriteString(l.Text)
			if l.Mine {
				b.WriteString(" (your edit)")
			}
			if len(l.Evidence) > 0 {
				b.WriteString(" e.g. " + strings.Join(l.Evidence, ", "))
			}
			b.WriteString("\n")
		}
	}
	section("What "+first+" asks for in reviews", t.Asks)
	section("How "+first+" writes code", t.Style)
	section("Has blocked a PR for", t.Blocks)
	if IsGuest(t) {
		section("What "+first+" reviews", t.Reviews)
		b.WriteString("\n## Expertise\n\n")
		if len(t.Expertise) == 0 {
			b.WriteString("Nothing yet.\n")
		}
		for _, e := range t.Expertise {
			fmt.Fprintf(&b, "- %s (%s)\n", e.Name, e.Kind)
		}
		b.WriteString("\n## Where " + first + " fits your code\n\n")
		if len(t.Fits) == 0 {
			b.WriteString("Nothing yet.\n")
		}
		for _, f := range t.Fits {
			fit := "outside their expertise"
			if f.Fit {
				fit = "good fit"
			}
			fmt.Fprintf(&b, "- %s: %s (%s)\n", f.Repo, f.Why, fit)
		}
		return b.String()
	}
	b.WriteString("\n## Areas they review or touch most\n\n")
	if len(t.Areas) == 0 {
		b.WriteString("Nothing yet.\n")
	}
	for _, a := range t.Areas {
		fmt.Fprintf(&b, "- %s %s (%d)\n", a.Repo, a.Path, a.Count)
	}
	return b.String()
}

// Counts is "84 review comments and 31 PRs".
func Counts(t api.Teammate) string {
	plural := func(n int, one, many string) string {
		if n == 1 {
			return "1 " + one
		}
		return fmt.Sprintf("%d %s", n, many)
	}
	return plural(t.ReadComments, "review comment", "review comments") + " and " + plural(t.ReadPRs, "PR", "PRs")
}

// Stale reports whether a built profile is due its automatic refresh.
func Stale(t api.Teammate, now time.Time) bool {
	every := RefreshEvery
	if IsGuest(t) {
		every = GuestRefreshEvery
	}
	return t.Updated > 0 && now.Sub(time.Unix(t.Updated, 0)) >= every
}
