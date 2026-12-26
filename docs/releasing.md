# Releasing

Releases are built and published from the maintainer's Mac with one command, from an up-to-date, clean `main`:

```sh
scripts/release.sh v0.3.15                    # opens $EDITOR on the commits since the last tag
scripts/release.sh v0.3.15 --notes notes.md   # or takes the notes from a file
scripts/release.sh v0.3.15 --dry-run          # builds and checks everything, publishes nothing
```

The release notes are the GitHub release's body, which the Mac app's update window shows, so write them for users. Empty notes stop the run.

## Local release candidates

Give a candidate the version it targets and an increasing suffix, such as `v0.8.1-rc.1`. Use the same tag for the CLI, the Mac app and both Linux binaries. From the branch under test, run `scripts/release.sh v0.8.1-rc.1 --dry-run --notes notes.md` to build the files locally. The dry run leaves tags and GitHub releases untouched.

For remote setup tests, put the matching `lasagna-linux-arm64` and `lasagna-linux-amd64` files in `~/.lasagna/machine-bin/`. The daemon uploads the matching architecture because the local candidate has no published assets.

Leave updates on Stable. The updater skips older versions such as `v0.8.0` and offers `v0.8.1` as soon as it sees that release.

## What it does

1. **Checks** that you're on `main` with a clean tree that matches `origin/main`, that the tag exists neither here nor on origin (nor as a release), that `gh` is signed in, that Go and Swift run, and that the version looks like `v1.2.3` or `v1.2.3-beta.1`.
2. **Tests:** `go vet ./...`, `go test ./...` and `swift test` in `macapp`. `--skip-tests` skips them, with a warning.
3. **Builds** into a temp folder: `lasagna-{darwin,linux}-{arm64,amd64}` with `CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=<tag>"`, and `Lasagna.app.zip` with `macapp/scripts/bundle.sh <tag>` (the app's version is the tag without its `v`). Then `checksums.txt`, `shasum -a 256` of all five.
4. **Publishes:** pushes an annotated tag, creates a draft release with the six files, checks the uploaded sizes, downloads `checksums.txt` and `Lasagna.app.zip` back and runs `shasum -c`, and only then publishes the draft. A tag with a suffix (`v1.2.3-beta.1`) is published as a pre-release, which only the Beta update channel takes.
5. **Says** where the release is and, if this Mac's daemon is running, asks it to look for updates (the same as **Check Now**; it installs only if you turned automatic installs on). `--no-update-check` skips that.

`--dry-run` does steps 1 to 3 (checks on the checkout only warn) and leaves the built files in the temp folder it prints.

## When it fails

Before the tag is pushed, nothing has changed anywhere: fix it and run the command again.

After the tag is pushed, the release is at most a draft, which users can't see. The script prints the commands to finish it (upload again, check, publish) or to undo it (delete the draft and the tag), and keeps the built files.

## CI

A tag push no longer builds anything. `.github/workflows/release.yml` waits for the tag's release to be published, then checks it has all five assets and that `checksums.txt` matches them, and fails loudly if not.

The old CI build is still there for emergencies: push the tag yourself, then run **Actions > Release > Run workflow** with it. It builds the CLI on Linux, publishes the release with generated notes, then builds the Mac app on `macos-latest` and adds it (that job can sit in GitHub's queue for a long while). Edit the release notes afterwards. The tag push's verify job may fail if it looks before the Mac app is added; re-run it once the release is complete.
