package teammates

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// Guests: teammates built from public GitHub instead of the user's org. A
// guest's lookup reads where they review anywhere on GitHub; their build
// reads only review comments on other people's PRs; their takes and
// chime-ins are a lens from their own projects. Lasagna never posts,
// mentions or contacts a guest.

// Profile strength thresholds, in written review comments on other
// people's PRs (what a build actually reads, at most MaxComments):
//
//   - strong: 150 or more. Enough for several examples behind each of the
//     8 asks and 5 blocks a profile keeps, spread over many PRs.
//   - medium: 40 to 149. A handful of real asks, each with a couple of
//     examples; takes will be lighter.
//   - thin: under 40. Too few to tell habits from one-offs: typical of
//     people who review on mailing lists, Gerrit or in issues, or inside
//     companies, rather than in public GitHub reviews.
//
// Approvals with no words count towards what they review, never towards
// strength.
const (
	StrongComments = 150
	MediumComments = 40
)

// Strength is a profile's strength from its written review comments.
func Strength(written int) string {
	switch {
	case written >= StrongComments:
		return api.StrengthStrong
	case written >= MediumComments:
		return api.StrengthMedium
	}
	return api.StrengthThin
}

// EstimateWritten is about how many written review comments a build
// would read: those in the PRs a lookup sampled, scaled to every PR they
// reviewed in the range, at most MaxComments.
func EstimateWritten(writtenInSample, sampled, total int) int {
	if sampled <= 0 || writtenInSample <= 0 {
		return 0
	}
	if total < sampled {
		total = sampled
	}
	est := int(math.Round(float64(writtenInSample) * float64(total) / float64(sampled)))
	return min(est, MaxComments)
}

// lookupYears is how many calendar years the per-year chart covers.
const lookupYears = 9

// lookupRepos is how many of their public repos a guest's lookup counts
// exactly.
const lookupRepos = 8

// maxPicked is how many repos a guest's lookup ticks at first.
const maxPicked = 3

// GuestLookupOptions say whom to look up and against what.
type GuestLookupOptions struct {
	Login string
	Since string
	Now   time.Time
	// OwnerOrgs are the user's orgs (lower case): reviewing in one makes
	// the person a teammate, not a guest.
	OwnerOrgs []string
	// Prefer is a repo (owner/name) to tick first: a suggestion's source.
	Prefer string
}

func yearQuery(login string, year int) string {
	return fmt.Sprintf("is:pr reviewed-by:%s -author:%s created:%d-01-01..%d-12-31", login, login, year, year)
}

// LookUpGuest says who a login is on public GitHub and where they review:
// the repos, most active first (a few ticked), PRs reviewed each year, and
// about how much written review a build would find. Three GraphQL requests
// at most, whatever the history; never the search REST API.
func LookUpGuest(ctx context.Context, o GuestLookupOptions) (api.TeammateLookup, error) {
	if o.Now.IsZero() {
		o.Now = time.Now()
	}
	since := CleanSince(o.Since)
	u, err := LookUp(ctx, o.Login)
	if err != nil {
		return api.TeammateLookup{}, err
	}
	login := u.Login
	out := api.TeammateLookup{Login: login, Name: u.Name, AvatarURL: u.AvatarURL, Since: since, Guest: true, Repos: []api.TeammateRepoHit{}}
	from := SinceTime(since, o.Now).Format("2006-01-02")
	qs := []gqlSearch{
		{Alias: "recent", Query: fmt.Sprintf("is:pr reviewed-by:%s -author:%s updated:>=%s sort:updated-desc", login, login, from), First: perPage, Detail: login},
		{Alias: "commented", Query: fmt.Sprintf("is:pr commenter:%s -author:%s updated:>=%s sort:updated-desc", login, login, from), First: 50, Detail: login},
	}
	first := o.Now.Year() - lookupYears + 1
	for y := first; y <= o.Now.Year(); y++ {
		qs = append(qs, gqlSearch{Alias: fmt.Sprintf("y%d", y), Query: yearQuery(login, y)})
	}
	res, err := graphQL(ctx, qs)
	if err != nil {
		return out, err
	}
	for y := first; y <= o.Now.Year(); y++ {
		out.Years = append(out.Years, api.YearCount{Year: y, Reviewed: res[fmt.Sprintf("y%d", y)].IssueCount})
	}
	// Group what was sampled by repo: how many PRs, and their written
	// comments there.
	type agg struct{ prs, written int }
	byRepo := map[string]*agg{}
	seen := map[string]bool{}
	sampled, writtenAll := 0, 0
	for _, alias := range []string{"recent", "commented"} {
		for _, n := range res[alias].Nodes {
			it := n.item()
			if it.Repo == "" || seen[normURL(it.HTMLURL)] || strings.EqualFold(it.Author, login) {
				continue
			}
			seen[normURL(it.HTMLURL)] = true
			a := byRepo[it.Repo]
			if a == nil {
				a = &agg{}
				byRepo[it.Repo] = a
			}
			a.prs++
			w := written(it.Theirs)
			a.written += w
			if alias == "recent" {
				sampled++
				writtenAll += w
			}
		}
	}
	repos := make([]string, 0, len(byRepo))
	for r := range byRepo {
		repos = append(repos, r)
	}
	sort.Slice(repos, func(i, j int) bool {
		if byRepo[repos[i]].prs != byRepo[repos[j]].prs {
			return byRepo[repos[i]].prs > byRepo[repos[j]].prs
		}
		return repos[i] < repos[j]
	})
	if len(repos) > lookupRepos {
		repos = repos[:lookupRepos]
	}
	prefer := strings.TrimSpace(o.Prefer)
	if prefer != "" && !containsFold(repos, prefer) {
		repos = append([]string{prefer}, repos...)
		if len(repos) > lookupRepos {
			repos = repos[:lookupRepos]
		}
	}
	counts, err := RepoCounts(ctx, login, repos, SinceTime(since, o.Now))
	if err != nil {
		return out, err
	}
	for _, r := range repos {
		h := api.TeammateRepoHit{Name: r, Repo: r, Reviewed: counts[r].Reviewed, Authored: counts[r].Authored}
		if a := byRepo[r]; a != nil {
			h.Written = a.written
		}
		out.Repos = append(out.Repos, h)
	}
	sort.SliceStable(out.Repos, func(i, j int) bool { return out.Repos[i].Reviewed > out.Repos[j].Reviewed })
	picked := 0
	for i := range out.Repos {
		h := &out.Repos[i]
		if prefer != "" && strings.EqualFold(h.Repo, prefer) {
			h.Picked, h.Why = true, "where the suggestion came from"
			picked++
		}
	}
	for i := range out.Repos {
		h := &out.Repos[i]
		if h.Picked || h.Reviewed == 0 || picked >= maxPicked {
			continue
		}
		h.Picked = true
		if picked == 0 || (prefer != "" && picked == 1) {
			h.Why = "most reviews in " + SinceLabel(since)
		}
		picked++
	}
	for _, h := range out.Repos {
		out.Reviewed += h.Reviewed
		out.Authored += h.Authored
	}
	out.Written = EstimateWritten(writtenAll, sampled, res["recent"].IssueCount)
	out.Strength = Strength(out.Written)
	out.InOrg = InOrg(ctx, login, repos, o.OwnerOrgs)
	return out, nil
}

func containsFold(list []string, s string) bool {
	for _, x := range list {
		if strings.EqualFold(x, s) {
			return true
		}
	}
	return false
}

// InOrg is the user's org someone already works in: one of the repos they
// review is the org's, or the org lists them as a member. Empty when
// neither.
func InOrg(ctx context.Context, login string, repos, orgs []string) string {
	for _, r := range repos {
		owner, _, _ := strings.Cut(r, "/")
		for _, org := range orgs {
			if strings.EqualFold(owner, org) {
				return org
			}
		}
	}
	for _, org := range orgs {
		if IsOrgMember(ctx, org, login) {
			return org
		}
	}
	return ""
}

// IsOrgMember asks GitHub whether login is a member of org, as the user
// sees it (members see private memberships too). Any error is a no.
func IsOrgMember(ctx context.Context, org, login string) bool {
	return IsOrgMemberWith(ctx, call, org, login)
}

// IsBot reports whether a login is an app or a bot, never a person to
// suggest.
func IsBot(login string) bool {
	l := strings.ToLower(login)
	if strings.HasSuffix(l, "[bot]") || strings.HasSuffix(l, "-bot") || strings.HasSuffix(l, "_bot") || strings.HasSuffix(l, "-robot") {
		return true
	}
	switch l {
	case "dependabot", "renovate", "github-actions", "codecov", "netlify", "vercel", "mergify", "allcontributors",
		"copilot", "coderabbitai", "sonarcloud", "k8s-ci-robot", "googlebot", "facebook-github-tools", "pre-commit-ci":
		return true
	}
	return false
}

// ---- where a guest fits the user's code ----

// OwnerRepo is one of the user's repos as a guest's fit reads it: its
// name, its languages (most files first), and its dependencies with the
// GitHub repo each resolves to ("" when unknown).
type OwnerRepo struct {
	Name      string
	Full      string
	Languages []string
	Deps      []Dep
	// DepRepos maps a dependency's key (Dep.Key) to its GitHub repo.
	DepRepos map[string]string
}

// maxFits is the most repos "Where they fit" lists.
const maxFits = 8

// Fits matches a guest's expertise to the user's repos: a repo fits by a
// dependency whose repo they review in, or by a language they review in.
// Fits come first.
func Fits(t api.Teammate, owners []OwnerRepo) []api.GuestFit {
	langs := map[string]bool{}
	for _, e := range t.Expertise {
		if e.Kind == api.ExpertiseLanguage {
			langs[strings.ToLower(e.Name)] = true
		}
	}
	reviewsIn := map[string]bool{}
	for _, r := range t.Repos {
		reviewsIn[strings.ToLower(r)] = true
	}
	out := []api.GuestFit{}
	for _, o := range owners {
		if len(o.Languages) == 0 {
			continue
		}
		var why []string
		for _, l := range o.Languages {
			if langs[strings.ToLower(l)] {
				why = append(why, l)
			}
		}
		for _, d := range o.Deps {
			if gh := o.DepRepos[d.Key()]; gh != "" && reviewsIn[strings.ToLower(gh)] {
				why = append(why, "uses "+d.Name)
				break
			}
		}
		if len(why) > 0 {
			out = append(out, api.GuestFit{Repo: o.Name, Why: strings.Join(why, ", "), Fit: true})
		} else {
			out = append(out, api.GuestFit{Repo: o.Name, Why: strings.Join(o.Languages, ", ") + ", outside their expertise"})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Fit != out[j].Fit {
			return out[i].Fit
		}
		return strings.ToLower(out[i].Repo) < strings.ToLower(out[j].Repo)
	})
	if len(out) > maxFits {
		out = out[:maxFits]
	}
	return out
}

// ---- the lens ----

// Projects is a guest's projects, for phrasing: "quill-db/quill and
// quill-db/quill-go".
func Projects(t api.Teammate) string {
	repos := t.Repos
	if len(repos) > 3 {
		repos = repos[:3]
	}
	switch len(repos) {
	case 0:
		return "their open source projects"
	case 1:
		return repos[0]
	}
	return strings.Join(repos[:len(repos)-1], ", ") + " and " + repos[len(repos)-1]
}

// LensRule is what every guest prompt adds: speak from their own
// projects, never as if they knew this code. Empty for a teammate.
func LensRule(t api.Teammate) string {
	if !IsGuest(t) {
		return ""
	}
	first := FirstName(t)
	return fmt.Sprintf(`%s is a guest: a simulation from their public reviews in %s, not someone who knows this codebase, its history or this team. Phrase every point as a lens from their own projects, naming the project: "In %s, %s has blocked changes like this unless...", "In %s, %s asks for...". Never claim to know why this code was written this way or what the team decided. Never write as if %s has seen this code.`,
		first, Projects(t), projectName(t), first, projectName(t), first, first)
}

// projectName is a guest's main project, short: "quill-db" for
// quill-db/quill.
func projectName(t api.Teammate) string {
	if len(t.Repos) == 0 {
		return "their projects"
	}
	owner, name, ok := strings.Cut(t.Repos[0], "/")
	if !ok {
		return t.Repos[0]
	}
	if strings.EqualFold(owner, t.Login) {
		return name
	}
	return owner
}

// who is how a prompt introduces someone: "Dana Ortiz (@dortiz)", or for
// a guest "Mira Kovacs (@mkovacs, a guest simulated from their public
// reviews)".
func who(t api.Teammate) string {
	if IsGuest(t) {
		return Display(t) + " (@" + t.Login + ", a guest simulated from their public reviews)"
	}
	return Display(t) + " (@" + t.Login + ")"
}
