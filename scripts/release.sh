#!/usr/bin/env bash
# Builds and publishes a Lasagna release from this Mac.
#
#   scripts/release.sh v0.3.15 [--notes notes.md] [--dry-run] [--skip-tests]
#
# It checks the checkout and the tools, runs the tests, builds the four CLI
# binaries and Lasagna.app.zip into a temp folder, writes checksums.txt, then
# tags, uploads everything to a draft GitHub release, downloads it back to
# check it, and only then publishes the release.
#
#   --notes FILE      release notes (Markdown). Without it, $EDITOR opens on
#                     the commit subjects since the last tag.
#   --dry-run         everything except tagging and publishing; the built
#                     files are left in the temp folder for a look.
#   --rc N            build vX.Y.Z-rc.N from a stable target vX.Y.Z;
#                     always implies --dry-run. N must be a positive integer.
#   --skip-tests      don't run go vet, go test or swift test.
#   --no-update-check don't ask the local daemon to look for the new release.
#
# The release notes are what the Mac app's update window shows, so write them
# for users.
set -euo pipefail

repo="vaibhavkaul/lasagna"
daemon_addr="127.0.0.1:7433"
assets=(lasagna-darwin-arm64 lasagna-darwin-amd64 lasagna-linux-arm64 lasagna-linux-amd64 Lasagna.app.zip)

bold=$'\033[1m' red=$'\033[31m' yellow=$'\033[33m' green=$'\033[32m' reset=$'\033[0m'
if [ ! -t 1 ]; then bold='' red='' yellow='' green='' reset=''; fi

say() { printf '%s==>%s %s\n' "$bold" "$reset" "$*"; }
warn() { printf '%swarning:%s %s\n' "$yellow" "$reset" "$*" >&2; }
die() {
    printf '%serror:%s %s\n' "$red" "$reset" "$*" >&2
    exit 1
}
usage() {
    sed -n '2,/^set -euo/p' "$0" | sed '$d' | sed 's/^# \{0,1\}//'
    exit "${1:-0}"
}

tag='' rc='' notes_file='' dry_run=0 skip_tests=0 update_check=1
while [ $# -gt 0 ]; do
    case "$1" in
    --notes)
        [ $# -ge 2 ] || die "--notes needs a file"
        notes_file="$2"
        shift 2
        ;;
    --notes=*)
        notes_file="${1#--notes=}"
        shift
        ;;
    --rc | --rc=*)
        [ -z "$rc" ] || die "--rc may only be given once"
        if [ "$1" = --rc ]; then
            [ $# -ge 2 ] || die "--rc needs a positive integer"
            rc="$2"
            shift 2
        else
            rc="${1#--rc=}"
            shift
        fi
        [[ "$rc" =~ ^[1-9][0-9]*$ ]] || die "--rc needs a positive integer without leading zeros"
        dry_run=1
        ;;
    --dry-run)
        dry_run=1
        shift
        ;;
    --skip-tests)
        skip_tests=1
        shift
        ;;
    --no-update-check)
        update_check=0
        shift
        ;;
    -h | --help) usage 0 ;;
    -*) die "unknown option $1 (see --help)" ;;
    *)
        [ -z "$tag" ] || die "one version only (got $tag and $1)"
        tag="$1"
        shift
        ;;
    esac
done
[ -n "$tag" ] || usage 1
if [ -n "$rc" ]; then
    [[ "$tag" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(\.[0-9]+)?$ ]] ||
        die "--rc needs a stable target like v1.2.3 or v1.2.3.1"
    tag="${tag}-rc.${rc}"
fi

root="$(cd "$(dirname "$0")/.." && pwd)"
cd "$root"

# ---------------------------------------------------------------- checks

# In a dry run the checks on the checkout only warn, so one can be tried from
# a branch with local changes. Everything else stops the run either way.
check_git() {
    if [ "$dry_run" = 1 ]; then
        warn "dry run, carrying on: $*"
    else
        die "$*"
    fi
}

say "Checking $tag"
[[ "$tag" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(\.[0-9]+)?(-[0-9A-Za-z.]+)?$ ]] ||
    die "$tag isn't a version like v1.2.3, v1.2.3.1 or v1.2.3-beta.1"
version="${tag#v}"
prerelease=0
case "$version" in *-*) prerelease=1 ;; esac

if [ -n "$notes_file" ]; then
    [ -f "$notes_file" ] || die "no notes file at $notes_file"
    notes_file="$(cd "$(dirname "$notes_file")" && pwd)/$(basename "$notes_file")"
fi

for tool in git go swift gh shasum lipo codesign ditto; do
    command -v "$tool" >/dev/null 2>&1 || die "$tool isn't installed (or isn't on PATH)"
done
go version >/dev/null 2>&1 || die "go is on PATH but doesn't run: $(go version 2>&1 | head -1)"
swift --version >/dev/null 2>&1 || die "the Swift toolchain doesn't run: $(swift --version 2>&1 | head -1)"
gh auth status >/dev/null 2>&1 || die "gh isn't signed in: run gh auth login (gh auth status says: $(gh auth status 2>&1 | tail -1))"

# Releases come from main. 1.0 is built on the long-lived v1 branch, which
# may release only 1.x pre-releases (v1.0.0-beta.1), so they reach just the
# beta channel.
branch="$(git symbolic-ref --quiet --short HEAD || echo '(detached)')"
case "$branch" in
    main) ;;
    v1) [ "$prerelease" = 1 ] && [[ "$version" == 1.* ]] ||
            check_git "v1 releases only 1.x pre-releases, like v1.0.0-beta.1" ;;
    *) check_git "on $branch, not main or v1" ;;
esac
[ -z "$(git status --porcelain)" ] || check_git "the working tree has changes; commit or stash them"
git fetch --quiet origin "$branch" --tags || die "can't fetch $branch from origin"
head="$(git rev-parse HEAD)"
[ "$head" = "$(git rev-parse "origin/$branch")" ] ||
    check_git "HEAD isn't origin/$branch ($(git rev-list --count "origin/$branch..HEAD") ahead, $(git rev-list --count "HEAD..origin/$branch") behind); pull or push first"
if git rev-parse -q --verify "refs/tags/$tag" >/dev/null; then
    die "tag $tag already exists here"
fi
remote_tag="$(git ls-remote --tags origin "refs/tags/$tag")" || die "can't list origin's tags"
[ -z "$remote_tag" ] || die "tag $tag already exists on origin"
if gh release view "$tag" --repo "$repo" >/dev/null 2>&1; then
    die "a GitHub release called $tag already exists (maybe a draft): delete it first"
fi

prev_tag="$(git describe --tags --abbrev=0 --match 'v*' HEAD 2>/dev/null || true)"

# ---------------------------------------------------------------- notes

# Settled before the slow part, so a run isn't lost to an empty editor.
tmp_root="${TMPDIR:-/tmp}"
work="$(mktemp -d "${tmp_root%/}/lasagna-release.XXXXXX")"
dist="$work/dist"
mkdir -p "$dist"
keep_work=0
cleanup() { [ "$keep_work" = 1 ] || rm -rf "$work"; }
trap cleanup EXIT

notes="$work/notes.md"
if [ -n "$notes_file" ]; then
    cp "$notes_file" "$notes"
else
    [ -t 0 ] && [ -t 1 ] || die "no terminal for an editor: pass --notes FILE"
    range="${prev_tag:+$prev_tag..}HEAD"
    {
        echo "#: Release notes for Lasagna $tag. The Mac app's update window shows them."
        echo "#: Lines starting with #: are dropped. Leave the rest empty to stop."
        echo "#: Commits in $range:"
        echo
        git log "$range" --no-merges --format='- %s'
    } >"$notes"
    ${VISUAL:-${EDITOR:-vi}} "$notes" </dev/tty >/dev/tty ||
        die "the editor exited with an error; nothing was released"
    grep -v '^#:' "$notes" >"$notes.tmp" || true
    mv "$notes.tmp" "$notes"
fi
grep -q '[^[:space:]]' "$notes" || die "the release notes are empty; nothing was released"

# ---------------------------------------------------------------- tests

if [ "$skip_tests" = 1 ]; then
    printf '\n%s%s!!! --skip-tests: NOT running go vet, go test or swift test. !!!%s\n\n' "$bold" "$yellow" "$reset" >&2
else
    say "go vet ./..."
    go vet ./...
    say "go test ./..."
    go test ./...
    say "swift test (macapp)"
    (cd macapp && swift test)
fi

# ---------------------------------------------------------------- build

say "Building the CLI into $dist"
for target in darwin/arm64 darwin/amd64 linux/arm64 linux/amd64; do
    os="${target%/*}" arch="${target#*/}"
    CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" \
        go build -trimpath -ldflags "-s -w -X main.version=${tag}" \
        -o "$dist/lasagna-$os-$arch" ./cmd/lasagna
done

say "Building Lasagna.app"
macapp/scripts/bundle.sh "$tag" "$dist"
plist_version="$(/usr/libexec/PlistBuddy -c 'Print :CFBundleVersion' "$dist/Lasagna.app/Contents/Info.plist")"
[ "$plist_version" = "$version" ] ||
    die "Lasagna.app says version $plist_version, expected $version"

for a in "${assets[@]}"; do
    [ -s "$dist/$a" ] || die "the build didn't make $a"
done

(cd "$dist" && shasum -a 256 "${assets[@]}" >checksums.txt)
files=("${assets[@]}" checksums.txt)

say "Built:"
for f in "${files[@]}"; do
    printf '    %-24s %10s bytes\n' "$f" "$(wc -c <"$dist/$f" | tr -d ' ')"
done

if [ "$dry_run" = 1 ]; then
    keep_work=1
    kind=release
    [ "$prerelease" = 1 ] && kind=pre-release
    printf '\n%sDry run: nothing was tagged, pushed or published.%s\n' "$green" "$reset"
    echo "  Files: $dist"
    echo "  Notes: $notes"
    echo "  A real run would tag $tag at $head and publish it as a $kind."
    echo "  Remove the folder when done: rm -rf $work"
    exit 0
fi

# ---------------------------------------------------------------- publish

# From here on a failure leaves a tag on origin and maybe a draft release,
# never a published one. This says how to finish or undo it.
published=0
on_exit() {
    status=$?
    if [ "$status" != 0 ] && [ "$published" = 0 ] && [ -n "${tag_pushed:-}" ]; then
        keep_work=1
        cat >&2 <<EOF

${red}${bold}The release of $tag stopped before it was published.${reset}
The tag is on origin; the release, if it got that far, is still a draft that
users can't see. The built files are in $dist.

To finish it (upload again, check, publish):
    cd "$dist"
    gh release view $tag --repo $repo >/dev/null 2>&1 || gh release create $tag --repo $repo --draft --verify-tag --title $tag --notes-file "$notes"$([ "$prerelease" = 1 ] && echo ' --prerelease')
    gh release upload $tag --repo $repo ${files[*]} --clobber
    mkdir -p check && gh release download $tag --repo $repo --dir check --clobber && (cd check && shasum -a 256 -c checksums.txt)
    gh release edit $tag --repo $repo --draft=false

To undo it instead:
    gh release delete $tag --repo $repo --yes
    git push --delete origin $tag && git tag -d $tag
EOF
    fi
    cleanup
}
trap on_exit EXIT

say "Tagging $tag"
git tag -a "$tag" -m "Lasagna $tag" "$head"
git push --quiet origin "refs/tags/$tag" || {
    git tag -d "$tag" >/dev/null
    die "couldn't push the tag; removed it locally, nothing was released"
}
tag_pushed=1

say "Creating the draft release"
create_args=(--repo "$repo" --draft --verify-tag --title "$tag" --notes-file "$notes")
[ "$prerelease" = 1 ] && create_args+=(--prerelease)
(cd "$dist" && gh release create "$tag" "${create_args[@]}" "${files[@]}")

say "Checking what GitHub has"
uploaded="$(gh release view "$tag" --repo "$repo" --json assets --jq '.assets[] | "\(.name) \(.size)"')"
for f in "${files[@]}"; do
    want="$(wc -c <"$dist/$f" | tr -d ' ')"
    got="$(printf '%s\n' "$uploaded" | awk -v n="$f" '$1 == n { print $2 }')"
    [ "$got" = "$want" ] || die "$f on the release is ${got:-missing} bytes, expected $want"
done
check="$work/check"
mkdir -p "$check"
gh release download "$tag" --repo "$repo" --dir "$check" --pattern checksums.txt --pattern Lasagna.app.zip
cmp -s "$check/checksums.txt" "$dist/checksums.txt" || die "the release's checksums.txt isn't the one built here"
(cd "$check" && grep ' Lasagna.app.zip$' checksums.txt | shasum -a 256 -c -) ||
    die "the release's Lasagna.app.zip doesn't match checksums.txt"

say "Publishing"
gh release edit "$tag" --repo "$repo" --draft=false >/dev/null
published=1
url="$(gh release view "$tag" --repo "$repo" --json url --jq .url)"

printf '\n%sReleased %s%s\n  %s\n' "$green$bold" "$tag" "$reset" "$url"
for f in "${files[@]}"; do echo "  - $f"; done

# Tell this Mac's daemon, if one is running, to look for the release now. The
# check is read-only: it never installs unless the user turned that on.
if [ "$update_check" = 1 ] && [ -r "$HOME/.lasagna/token" ] &&
    curl -fsS -m 2 "http://$daemon_addr/health" >/dev/null 2>&1; then
    if curl -fsS -m 30 -X POST -H "Authorization: Bearer $(cat "$HOME/.lasagna/token")" \
        "http://$daemon_addr/updates/check" >/dev/null 2>&1; then
        echo "  Asked the local daemon to look for updates."
    else
        warn "the local daemon didn't take the update check; it will find $tag on its daily check"
    fi
fi
