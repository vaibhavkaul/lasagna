# Releasing

Releases are built and published from the maintainer's Mac with one command, from an up-to-date, clean `main`:

```sh
scripts/release.sh v0.3.15                    # opens $EDITOR on the commits since the last tag
scripts/release.sh v0.3.15 --notes notes.md   # or takes the notes from a file
scripts/release.sh v0.3.15 --dry-run          # builds and checks everything, publishes nothing
```

The release notes are the GitHub release's body, which the Mac app's update window shows, so write them for users. Empty notes stop the run.

## Picking the version

- **New feature:** bump the middle number. v0.9.2 becomes v0.10.0.
- **Improvement to something already released:** bump the third number. v0.9.1 becomes v0.9.2.
- **Bug fixes only:** add or bump a fourth number. v0.9.1 becomes v0.9.1.1, then v0.9.1.2.

v0.9.1.1 comes after v0.9.1 and before v0.9.2. The Mac app's Info.plist keeps the full version in `CFBundleVersion`, which the app shows and compares, and only the first three numbers in `CFBundleShortVersionString`, as macOS expects. Lasagna before v0.9.1 can't read a fourth number, so it isn't offered a bug-fix release until v0.9.1 or later is installed.

Test builds go one step above the newest release with a suffix, such as `0.9.1.1-test1` after v0.9.1. A suffix sorts before its plain version, so a test build labelled with the current release's version would be offered a "downgrade".

## Links to the latest release

These always point at the newest published release (not drafts or pre-releases), so nothing needs changing after a release:

- Mac app: https://github.com/vaibhavkaul/lasagna/releases/latest/download/Lasagna.app.zip
- Any other asset: `https://github.com/vaibhavkaul/lasagna/releases/latest/download/<asset>`, which `install.sh` uses
- Release page: https://github.com/vaibhavkaul/lasagna/releases/latest

## Local release candidates

From the branch under test, give the candidate its intended stable target and a positive candidate number:

```sh
scripts/release.sh v0.8.1 --rc 1 --notes notes.md  # builds v0.8.1-rc.1 locally
scripts/release.sh v0.8.1 --rc 2 --notes notes.md  # next candidate for the same target
```

`--rc` always implies `--dry-run` and never tags or publishes. Candidate numbers start at 1 and cannot have leading zeros. If the intended stable version changes, change the target too, for example `v0.8.2 --rc 1`. The script uses the same full version for the CLI, the Mac app and both Linux binaries. An explicit tag such as `v0.8.1-rc.1 --dry-run` also works.

For remote setup tests, put the matching `lasagna-linux-arm64` and `lasagna-linux-amd64` files in `~/.lasagna/machine-bin/`. The daemon uploads the matching architecture because the local candidate has no published assets.

Leave updates on Stable when testing the transition to the intended stable release. A candidate targeting `v0.8.1` can receive stable `v0.8.1`; a candidate targeting a later version cannot. Use **Check Now** to request a check after publishing. A normal publish asks the running local daemon to check automatically, unless `--no-update-check` is given. A dry run, including `--rc`, does not publish or request that check.

## What it does

1. **Checks** that you're on `main` (or on `v1` for a 1.x pre-release) with a clean tree that matches its origin branch, that the tag exists neither here nor on origin (nor as a release), that `gh` is signed in, that Go and Swift run, and that the version looks like `v1.2.3`, `v1.2.3.1` or `v1.2.3-beta.1`.
2. **Tests:** `go vet ./...`, `go test ./...` and `swift test` in `macapp`. `--skip-tests` skips them, with a warning.
3. **Builds** into a temp folder: `lasagna-{darwin,linux}-{arm64,amd64}` with `CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=<tag>"`, and `Lasagna.app.zip` with `macapp/scripts/bundle.sh <tag>` (the app's version is the tag without its `v`; see [Picking the version](#picking-the-version)). Then `checksums.txt`, `shasum -a 256` of all five.
4. **Publishes:** pushes an annotated tag, creates a draft release with the six files, checks the uploaded sizes, downloads `checksums.txt` and `Lasagna.app.zip` back and runs `shasum -c`, and only then publishes the draft. A tag with a suffix (`v1.2.3-beta.1`) is published as a pre-release, which only the Beta update channel takes.
5. **Says** where the release is and, if this Mac's daemon is running, asks it to look for updates (the same as **Check Now**; it installs only if you turned automatic installs on). `--no-update-check` skips that.

`--dry-run` does steps 1 to 3 (checks on the checkout only warn) and leaves the built files in the temp folder it prints.

## When it fails

Before the tag is pushed, nothing has changed anywhere: fix it and run the command again.

After the tag is pushed, the release is at most a draft, which users can't see. The script prints the commands to finish it (upload again, check, publish) or to undo it (delete the draft and the tag), and keeps the built files.

## CI

A tag push no longer builds anything. `.github/workflows/release.yml` waits for the tag's release to be published, then checks it has all five assets and that `checksums.txt` matches them, and fails loudly if not.

The old CI build is still there for emergencies: push the tag yourself, then run **Actions > Release > Run workflow** with it. It builds the CLI on Linux, publishes the release with generated notes, then builds the Mac app on `macos-latest` and adds it (that job can sit in GitHub's queue for a long while). Edit the release notes afterwards. The tag push's verify job may fail if it looks before the Mac app is added; re-run it once the release is complete.
