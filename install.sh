#!/bin/sh
# Installs the latest Lasagna release to ~/.local/bin/lasagna.
#
#   curl -fsSL https://raw.githubusercontent.com/vaibhavkaul/lasagna/main/install.sh | sh
#
# Then, when a person is at a terminal, it offers to run `lasagna setup`,
# which checks logins and tools. The apps ask where your code lives the
# first time they open.
#
# On a Mac it also installs the Mac app, Lasagna.app, to ~/Applications when
# the release has one. The app is optional: if anything about it fails, the
# script warns and carries on. LASAGNA_NO_APP=1 skips it.
#
# LASAGNA_VERSION=v0.1.0 picks a release; LASAGNA_BIN_DIR picks the folder.
# LASAGNA_APP_DIR picks the app's folder (and installs it off a Mac too, for
# testing).
# LASAGNA_RELEASES_URL points somewhere else than GitHub (for testing), and
# LASAGNA_INSTALL_TTY names the file the setup question is answered from
# (tests use it in place of /dev/tty).
set -eu

repo="vaibhavkaul/lasagna"
bin_dir="${LASAGNA_BIN_DIR:-$HOME/.local/bin}"

case "$(uname -s)" in
    Darwin) os=darwin ;;
    Linux) os=linux ;;
    *) echo "lasagna: unsupported OS $(uname -s)" >&2; exit 1 ;;
esac
case "$(uname -m)" in
    arm64 | aarch64) arch=arm64 ;;
    x86_64 | amd64) arch=amd64 ;;
    *) echo "lasagna: unsupported CPU $(uname -m)" >&2; exit 1 ;;
esac

asset="lasagna-$os-$arch"
base="${LASAGNA_RELEASES_URL:-https://github.com/$repo/releases}"
if [ -n "${LASAGNA_VERSION:-}" ]; then
    url="$base/download/$LASAGNA_VERSION/$asset"
else
    url="$base/latest/download/$asset"
fi

mkdir -p "$bin_dir"
tmp="$(mktemp "$bin_dir/.lasagna.XXXXXX")"
trap 'rm -f "$tmp"' EXIT
echo "Downloading $url"
if ! curl -fsSL "$url" -o "$tmp"; then
    if [ -n "${LASAGNA_VERSION:-}" ]; then
        echo "lasagna: release $LASAGNA_VERSION has no $asset (see $base)" >&2
    else
        echo "lasagna: no published release has $asset yet (see $base)" >&2
    fi
    exit 1
fi
# The binary must match the release's checksums.txt, as `lasagna update`
# checks.
rel="${url%/*}"
if ! sums="$(curl -fsSL "$rel/checksums.txt")"; then
    echo "lasagna: can't read the release's checksums ($rel/checksums.txt)" >&2
    exit 1
fi
want="$(printf '%s\n' "$sums" | awk -v a="$asset" '$2 == a || $2 == "*" a { print $1 }')"
got="$( (shasum -a 256 "$tmp" 2>/dev/null || sha256sum "$tmp") | awk '{ print $1 }')"
if [ -z "$want" ] || [ "$got" != "$want" ]; then
    echo "lasagna: $asset doesn't match the release's checksum; not installed" >&2
    exit 1
fi
chmod +x "$tmp"
mv "$tmp" "$bin_dir/lasagna"
trap - EXIT

echo "Installed $("$bin_dir/lasagna" version) to $bin_dir/lasagna"

# install_app puts the release's Lasagna.app in $app_dir, checked against
# the release's checksums. A release without the app is skipped quietly. An
# app that is running is left alone: the new one waits beside it as
# .Lasagna-next.app, and the app swaps it in when it next starts.
app_dir="${LASAGNA_APP_DIR:-$HOME/Applications}"
install_app() {
    want="$(printf '%s\n' "$sums" | awk '$2 == "Lasagna.app.zip" || $2 == "*Lasagna.app.zip" { print $1 }')"
    [ -n "$want" ] || return 0
    app_tmp="$(mktemp -d)"
    if ! curl -fsSL "$rel/Lasagna.app.zip" -o "$app_tmp/app.zip"; then
        rm -rf "$app_tmp"
        echo "can't download Lasagna.app.zip"
        return 1
    fi
    got="$( (shasum -a 256 "$app_tmp/app.zip" 2>/dev/null || sha256sum "$app_tmp/app.zip") | awk '{ print $1 }')"
    if [ "$got" != "$want" ]; then
        rm -rf "$app_tmp"
        echo "Lasagna.app.zip doesn't match the release's checksum"
        return 1
    fi
    if command -v ditto >/dev/null 2>&1; then
        ditto -x -k "$app_tmp/app.zip" "$app_tmp/x" || { rm -rf "$app_tmp"; echo "can't unpack Lasagna.app.zip"; return 1; }
    else
        unzip -q "$app_tmp/app.zip" -d "$app_tmp/x" || { rm -rf "$app_tmp"; echo "can't unpack Lasagna.app.zip"; return 1; }
    fi
    if [ ! -f "$app_tmp/x/Lasagna.app/Contents/Info.plist" ]; then
        rm -rf "$app_tmp"
        echo "Lasagna.app.zip holds no Lasagna.app"
        return 1
    fi
    mkdir -p "$app_dir" || { rm -rf "$app_tmp"; return 1; }
    if pgrep -f "$app_dir/Lasagna.app/Contents/MacOS/Lasagna" >/dev/null 2>&1; then
        rm -rf "$app_dir/.Lasagna-next.app"
        mv "$app_tmp/x/Lasagna.app" "$app_dir/.Lasagna-next.app" || { rm -rf "$app_tmp"; return 1; }
        echo "Lasagna.app is ready: quit Lasagna.app to finish updating."
    else
        rm -rf "$app_dir/Lasagna.app" "$app_dir/.Lasagna-next.app"
        mv "$app_tmp/x/Lasagna.app" "$app_dir/Lasagna.app" || { rm -rf "$app_tmp"; return 1; }
        echo "Installed Lasagna.app to $app_dir/Lasagna.app (open it with: lasagna app)"
    fi
    rm -rf "$app_tmp"
}
if [ -z "${LASAGNA_NO_APP:-}" ] && { [ "$os" = darwin ] || [ -n "${LASAGNA_APP_DIR:-}" ]; }; then
    if ! app_msg="$(install_app 2>&1)"; then
        echo "lasagna: warning: the Mac app wasn't installed: $app_msg" >&2
    elif [ -n "$app_msg" ]; then
        echo "$app_msg"
    fi
fi

on_path=yes
case ":$PATH:" in
    *":$bin_dir:"*) ;;
    *)
        on_path=no
        case "${SHELL:-}" in
            */zsh) rc="$HOME/.zshrc" ;;
            */bash) rc="$HOME/.bashrc" ;;
            *) rc="your shell's startup file" ;;
        esac
        echo
        echo "$bin_dir is not on your PATH. Add it with:"
        echo "  echo 'export PATH=\"$bin_dir:\$PATH\"' >> $rc"
        ;;
esac

state="${LASAGNA_HOME:-$HOME/.lasagna}"
# Installing over a running Lasagna restarts its daemon and its own panes on
# the new binary. Agents keep running.
if [ -f "$state/daemon.pid" ] && kill -0 "$(cat "$state/daemon.pid" 2>/dev/null)" 2>/dev/null; then
    echo
    echo "Restarting Lasagna's daemon and panes on the new binary (agents keep running)..."
    if ! "$bin_dir/lasagna" update --restart-only; then
        echo "lasagna: the restart didn't finish; run: lasagna update --restart-only" >&2
    fi
fi

# Already set up: nothing to ask.
if [ -f "$state/config.yaml" ]; then
    echo
    echo "Already set up ($state/config.yaml). Start Lasagna with: lasagna"
    exit 0
fi

# Offer setup when a person is at a terminal. Under `curl | sh` the script
# itself is stdin, so the answer (and setup's own questions) come from
# /dev/tty.
tty_in="${LASAGNA_INSTALL_TTY:-}"
if [ -z "$tty_in" ] && [ -t 1 ] && (: </dev/tty) 2>/dev/null; then
    tty_in=/dev/tty
fi
next="run lasagna to start it (it asks how you use it), or lasagna setup to check this machine first"
if [ -z "$tty_in" ]; then
    echo
    echo "Next: $next"
    exit 0
fi
echo
printf "Check this machine now with lasagna setup? [Y/n] "
# Opened once, so setup goes on reading where the answer stopped.
exec 3<"$tty_in"
answer=""
read -r answer <&3 || true
case "$answer" in
    [nN]*)
        echo "Next: $next"
        ;;
    *)
        "$bin_dir/lasagna" setup <&3
        if [ "$on_path" = no ]; then
            echo "Once $bin_dir is on your PATH, start Lasagna with: lasagna"
        fi
        ;;
esac
