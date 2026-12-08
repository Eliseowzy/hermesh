#!/bin/sh
# Hermesh installer. Downloads release binaries from GitHub Releases,
# verifies them against a signed checksum list, installs them under
# ~/.local/bin (a Linux machine: with her and her-console/, Her's kernel and
# its console, her-computer/ and her-pdf/, what her computer use and her PDF
# tools run, and hermesh-screen, Computer Control's helper) and (for
# machines) starts pairing.
#
#   Add a machine:   curl -fsSL https://github.com/hermeshai/hermesh/releases/latest/download/install.sh | sh -s -- [connection address]
#                    (without one: $HERMESH_CENTER, else the official center https://hermesh.io)
#   Agent CLI only:  curl -fsSL https://github.com/hermeshai/hermesh/releases/latest/download/install.sh | sh -s -- --cli
#   Trusted device:  … | sh -s -- --device   (a computer that approves and runs no coding agents)
#   As root:         … | sh -s -- --user dev   (installs for that user, creating it if needed; without it, asks, and root is the default)
#
# Environment: HERMESH_VERSION (default latest), HERMESH_BIN_DIR (default ~/.local/bin)
set -eu

REPO="hermeshai/hermesh"
VERSION="${HERMESH_VERSION:-latest}"
BIN_DIR="${HERMESH_BIN_DIR:-$HOME/.local/bin}"

# Release signing public key (ECDSA P-256). Replaced at release time.
PUBKEY='__HERMESH_RELEASE_PUBKEY__'

die() { echo "hermesh install: $*" >&2; exit 1; }

MODE=machine
ADDRESS=""
NAME=""
FOR_USER=""
while [ $# -gt 0 ]; do
  case "$1" in
    --cli) MODE=cli ;;
    --device) MODE=device ;;
    --name) shift; NAME="${1:-}" ;;
    --user) shift; FOR_USER="${1:-}" ;;
    -*) die "unknown option $1" ;;
    *) ADDRESS="$1" ;;
  esac
  shift
done

case "$(uname -s)" in
  Darwin) OS=darwin ;;
  Linux) OS=linux ;;
  *) die "unsupported OS $(uname -s)" ;;
esac
case "$(uname -m)" in
  arm64|aarch64) ARCH=arm64 ;;
  x86_64|amd64) ARCH=amd64 ;;
  *) die "unsupported architecture $(uname -m)" ;;
esac
# A terminal to ask on: under `curl … | sh` stdin is this script.
TTY=""
if (: </dev/tty) 2>/dev/null; then TTY=/dev/tty; fi

CYAN="" BOLD="" DIM="" RESET=""
if [ -n "$TTY" ] && [ -t 1 ] && [ "${TERM:-dumb}" != dumb ] && [ -z "${NO_COLOR+x}" ]; then
  CYAN="$(printf '\033[36m')" BOLD="$(printf '\033[1m')"
  DIM="$(printf '\033[2m')" RESET="$(printf '\033[0m')"
fi
printf '\n%s  /\\  /\\%s\n%s /  \\/  \\   H E R M E S H%s\n' "$CYAN" "$RESET" "$CYAN" "$RESET"
printf '%s             Your coding agents, connected.%s\n\n' "$DIM" "$RESET"

# Hermesh runs as the user it is installed for. As root, the installer says
# so and installs for root, or for another user you name.
if [ "$(id -u)" = 0 ] && [ -z "$FOR_USER" ] && [ -n "$TTY" ]; then
  echo "You are root: Hermesh will be installed for root."
  echo "  (Remote CLI install from the Hermesh app requires a non-root user.)"
  printf 'Press Enter to continue, or type another user to install for (q quits): '
  read -r FOR_USER <"$TTY" || true
  case "$FOR_USER" in q | Q) echo "Nothing was installed."; exit 0 ;; esac
fi
if [ "$(id -u)" = 0 ] && [ "${FOR_USER:-root}" = root ]; then
  # For root itself, whose service starts at boot with nobody logged in.
  # USER may be unset (cloud-init, docker exec) or still another's (su).
  FOR_USER=""
  export USER=root LOGNAME=root
  if command -v loginctl >/dev/null && loginctl enable-linger root 2>/dev/null; then
    echo "✓ Installing for root, with lingering on"
  else
    echo "✓ Installing for root"
  fi
elif [ "$(id -u)" = 0 ]; then
  if ! id "$FOR_USER" >/dev/null 2>&1; then
    if [ -n "$TTY" ]; then
      printf '“%s” doesn'"'"'t exist. Create it? [Y/n] ' "$FOR_USER"
      read -r yes <"$TTY" || true
      case "$yes" in n* | N*) die "nothing was installed" ;; esac
    fi
    useradd -m -s /bin/bash "$FOR_USER" || die "could not create the user $FOR_USER"
    echo "✓ Created $FOR_USER"
  fi
  uid="$(id -u "$FOR_USER")"
  home="$(getent passwd "$FOR_USER" | cut -d: -f6)"
  shell="$(getent passwd "$FOR_USER" | cut -d: -f7)"
  if loginctl enable-linger "$FOR_USER" 2>/dev/null; then
    echo "✓ Installing for $FOR_USER, with lingering on"
  else
    echo "✓ Installing for $FOR_USER"
  fi
  BIN_DIR="${HERMESH_BIN_DIR:-$home/.local/bin}"
elif [ -n "$FOR_USER" ]; then
  die "--user is for root; you are installing for yourself already"
fi

as_user() {
  if [ -n "$FOR_USER" ]; then
    runuser -u "$FOR_USER" -- env \
      -u XDG_DATA_HOME -u XDG_CONFIG_HOME -u XDG_CACHE_HOME -u XDG_STATE_HOME \
      -u DBUS_SESSION_BUS_ADDRESS -u TMPDIR \
      "HOME=$home" "USER=$FOR_USER" "LOGNAME=$FOR_USER" \
      "SHELL=${shell:-/bin/sh}" "PATH=$BIN_DIR:$PATH" \
      "XDG_RUNTIME_DIR=/run/user/$uid" "$@"
  else
    "$@"
  fi
}

command -v curl >/dev/null || die "curl is required"
command -v openssl >/dev/null || die "openssl is required to verify the download"
[ "$MODE" != machine ] || command -v tar >/dev/null || die "tar is required"

if [ -n "${HERMESH_DOWNLOAD_BASE:-}" ]; then
  BASE="$HERMESH_DOWNLOAD_BASE"
elif [ "$VERSION" = latest ]; then
  BASE="https://github.com/$REPO/releases/latest/download"
else
  BASE="https://github.com/$REPO/releases/download/$VERSION"
fi

TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

# Keep the ordinary data path as a stable entry point. A first install
# may link it to another disk; commands and future updates then find the
# same data without shell exports or a second configuration system.
prepare_data_dir() {
  target_home="$HOME"
  target_uid="$(id -u)"
  data_base="${XDG_DATA_HOME:-$HOME/.local/share}"
  if [ -n "$FOR_USER" ]; then
    target_home="$home"
    target_uid="$uid"
    # Match the environment runuser passes to hermeshd (never root's XDG_DATA_HOME).
    data_base="$home/.local/share"
  fi
  DATA_ENTRY="$data_base/hermesh"
  [ "$OS" = darwin ] && DATA_ENTRY="$target_home/Library/Application Support/Hermesh"
  DATA_ENTRY="${HERMESH_DATA_DIR:-$DATA_ENTRY}"

  printf '\n%s  Where should Hermesh keep its data?%s\n' "$BOLD" "$RESET"
  echo '  Sessions, logs and worktrees will live here.'
  echo
  if [ -L "$DATA_ENTRY" ] && [ ! -d "$DATA_ENTRY" ]; then
    die "data directory link is unavailable: $DATA_ENTRY. Mount its disk before installing again."
  fi
  if [ -e "$DATA_ENTRY" ]; then
    [ -d "$DATA_ENTRY" ] || die "$DATA_ENTRY is not a directory"
    printf '  Existing data: %s\n' "$DATA_ENTRY"
    # shellcheck disable=SC2016 # Expanded by the target user's shell.
    printf '  Stored at:    %s\n' "$( as_user sh -c 'cd "$1" && pwd -P' sh "$DATA_ENTRY" )"
    show_space "$DATA_ENTRY"
    echo '  Keeping this location. Moving existing data is a separate migration.'
    return
  fi

  # DSM and fnOS (and Linux NAS systems with local /volumeN or /volN data pools)
  # get storage-volume suggestions so a small OS boot partition is not filled up.
  # Ordinary Linux and macOS keep their platform default. Never mistake an
  # unmounted directory, an NFS share or tmpfs for a NAS data volume.
  : > "$TMP/volumes"
  recommended="$DATA_ENTRY"
  best_free=0
  home_on_volume=false
  nas_volumes_heading="NAS storage volumes:"
  if [ "$OS" = linux ] && [ -z "${HERMESH_DATA_DIR:-}" ]; then
    : > "$TMP/mounts"
    if [ -f /etc.defaults/VERSION ]; then
      nas_volumes_heading="Synology storage volumes:"
      awk '$2 ~ /^\/volume[0-9]+$/ && ($3 == "btrfs" || $3 == "ext4") && $4 ~ /(^|,)rw(,|$)/ {print $2}' /proc/mounts > "$TMP/mounts" 2>/dev/null || true
    elif [ -d /usr/trim ] || [ -f /etc/trim_version ]; then
      awk '$2 ~ /^\/vol[0-9]+$/ && ($3 == "btrfs" || $3 == "ext4" || $3 == "xfs") && $4 ~ /(^|,)rw(,|$)/ {print $2}' /proc/mounts > "$TMP/mounts" 2>/dev/null || true
    fi
    while IFS= read -r volume; do
      [ -n "$volume" ] || continue
      destination=""
      if as_user test -w "$volume"; then
        destination="$volume/@hermesh-$target_uid"
      elif as_user test -d "$volume/$target_uid" && as_user test -w "$volume/$target_uid"; then
        destination="$volume/$target_uid/.hermesh"
      else
        continue
      fi
      available="$(free_kb "$volume")"
      [ "$available" -ge 2097152 ] || continue
      case "$DATA_ENTRY" in "$volume"/*) home_on_volume=true ;; esac
      # A pre-existing destination might belong to another installation.
      if [ -e "$destination" ] || [ -L "$destination" ]; then continue; fi
      printf '%s\n' "$destination" >> "$TMP/volumes"
      if [ "$available" -gt "$best_free" ]; then
        best_free="$available"
        recommended="$destination"
      fi
    done < "$TMP/mounts"
    # A home already on a data volume needs no special placement.
    if [ "$home_on_volume" = true ]; then recommended="$DATA_ENTRY"; fi
  fi

  printf '  %sDefault: %s%s\n' "$CYAN" "$recommended" "$RESET"
  show_space "$recommended"
  if [ -s "$TMP/volumes" ]; then
    echo
    printf '  %s\n' "$nas_volumes_heading"
    number=0
    while IFS= read -r destination; do
      number=$((number + 1))
      printf '  %s) %s\n' "$number" "$destination"
      show_space "$destination"
    done < "$TMP/volumes"
  fi
  echo
  echo '  Enter accepts the default. Or paste an absolute path (~/ works too).'
  [ -s "$TMP/volumes" ] && echo '  You can also type a volume number.'
  echo '  Spaces are welcome; no quotes needed. Type q to quit.'

  while :; do
    choice=""
    if [ -n "$TTY" ]; then
      printf '\n%s  Data location [%s]: %s' "$BOLD" "$recommended" "$RESET"
      IFS= read -r choice < "$TTY" || die "input closed; nothing was installed"
    else
      echo '  No terminal: using the default location.'
    fi
    case "$choice" in
      q | Q) echo 'Nothing was installed.'; exit 0 ;;
      '') selected="$recommended" ;;
      *[!0-9]*) selected="$choice" ;;
      *) selected="$(awk -v number="$choice" 'NR == number {print; exit}' "$TMP/volumes")" ;;
    esac
    # shellcheck disable=SC2088 # Match a literal tilde entered at the prompt.
    case "$selected" in '~') selected="$target_home" ;; '~/'*) selected="$target_home/${selected#\~/}" ;; esac
    while [ "$selected" != / ] && [ "${selected%/}" != "$selected" ]; do selected="${selected%/}"; done
    problem=""
    case "$selected" in /*) ;; *) problem='Please enter an absolute path or a listed volume number.' ;; esac
    case "$selected" in "$DATA_ENTRY"/*) problem='Choose a folder outside the default data directory, or press Enter to use the default.' ;; esac
    if printf '%s' "$selected" | LC_ALL=C grep '[[:cntrl:]]' >/dev/null; then
      problem='Please use a path without control characters.'
    fi
    if [ -z "$problem" ] && { [ -e "$selected" ] || [ -L "$selected" ]; }; then
      if ! as_user test -d "$selected" || ! as_user test -w "$selected"; then
        problem='This location is not a writable directory.'
      elif [ -n "$( as_user ls -A "$selected" )" ]; then
        problem='This folder is not empty. Choose a new or empty folder for Hermesh.'
      fi
    fi
    if [ -z "$problem" ]; then
      available="$(free_kb "$selected")"
      if [ "$available" -lt 2097152 ]; then
        echo '  Less than 2 GiB is available here (or space could not be checked).'
        echo '  Worktrees and session history may run out of space. A larger disk is recommended.'
        if [ -n "$TTY" ]; then
          printf '  Use this location anyway? [y/N] '
          IFS= read -r answer < "$TTY" || die 'input closed; nothing was installed'
          case "$answer" in y | Y | yes | YES) ;; *) continue ;; esac
        fi
      fi
    fi
    if [ -z "$problem" ] && ! (umask 077; as_user mkdir -p "$selected"); then
      problem='Could not create this folder as the installation user. Choose a writable location.'
    fi
    if [ -n "$problem" ]; then
      printf '\n  %s\n' "$problem"
      [ -n "$TTY" ] || die "set HERMESH_DATA_DIR to a writable data directory"
      continue
    fi
    if [ "$selected" != "$DATA_ENTRY" ]; then
      # ln (without -f) never replaces an existing installation. The
      # dangling link also prevents writes if its data volume goes away.
      (umask 077; as_user mkdir -p "$(dirname "$DATA_ENTRY")")
      as_user ln -sT "$selected" "$DATA_ENTRY" 2>/dev/null || {
        # BSD ln has no -T; check first so it cannot put a link inside a directory.
        if [ -e "$DATA_ENTRY" ] || [ -L "$DATA_ENTRY" ]; then
          die "data entry already exists: $DATA_ENTRY; it was not replaced"
        fi
        as_user ln -s "$selected" "$DATA_ENTRY"
      }
    fi
    printf '\n%s  ✓ Data location: %s%s\n' "$CYAN" "$selected" "$RESET"
    echo '  Hermesh will remember this location for future commands and updates.'
    break
  done
}

# df needs an existing ancestor for a folder the installer will create.
free_kb() {
  probe="$1"
  while [ ! -e "$probe" ] && [ "$probe" != / ]; do probe="$(dirname "$probe")"; done
  df -Pk "$probe" 2>/dev/null | awk 'NR == 2 {print $4; found=1} END {if (!found) print 0}'
}
show_space() {
  free_kb "$1" | awk '{printf "     %.1f GiB available\n", $1 / 1048576}'
}

case "$MODE" in
  cli) BINS="hermesh" ;;
  device) BINS="hermeshd" ;;
  *) BINS="hermeshd hermesh" ;;
esac

echo "› downloading checksums"
curl -fsSL "$BASE/checksums.txt" -o "$TMP/checksums.txt"
curl -fsSL "$BASE/checksums.txt.sig" -o "$TMP/checksums.txt.sig"
case "$PUBKEY" in
  __HERMESH*) die "this installer has no release signing key; download a released install.sh" ;;
esac
printf '%s\n' "$PUBKEY" > "$TMP/pub.pem"
openssl dgst -sha256 -verify "$TMP/pub.pem" -signature "$TMP/checksums.txt.sig" "$TMP/checksums.txt" >/dev/null 2>&1 \
  || die "checksum signature verification FAILED; refusing to install"

sha256() {
  if command -v sha256sum >/dev/null; then sha256sum "$1" | cut -d' ' -f1; else shasum -a 256 "$1" | cut -d' ' -f1; fi
}
# fetch downloads a release file into $TMP, checked against the signed list.
fetch() {
  echo "› downloading $1"
  curl -fsSL "$BASE/$1" -o "$TMP/$1"
  want="$(grep " $1\$" "$TMP/checksums.txt" | cut -d' ' -f1)"
  [ -n "$want" ] || die "$1 is not in the signed checksum list"
  [ "$(sha256 "$TMP/$1")" = "$want" ] || die "$1 checksum mismatch"
}
put() { # file, where: installed for the user Hermesh is for
  if [ -n "$FOR_USER" ]; then
    install -m 0755 -o "$FOR_USER" -g "$(id -gn "$FOR_USER")" "$1" "$2"
  else
    install -m 0755 "$1" "$2"
  fi
}

[ "$MODE" = cli ] || prepare_data_dir

as_user mkdir -p "$BIN_DIR"
for b in $BINS; do
  fetch "$b-$OS-$ARCH"
  put "$TMP/$b-$OS-$ARCH" "$BIN_DIR/$b"
done
# Her's kernel and its console, beside hermeshd, which runs them while Her
# is on for this machine (docs/her-server.md §6.4): from a release that has
# them for this system.
if [ "$MODE" = machine ] && grep -q " her-$OS-$ARCH\$" "$TMP/checksums.txt"; then
  fetch "her-$OS-$ARCH"
  fetch her-console.tar.gz
  mkdir "$TMP/her-console"
  tar --no-same-owner -xzf "$TMP/her-console.tar.gz" -C "$TMP/her-console"
  put "$TMP/her-$OS-$ARCH" "$BIN_DIR/her"
  rm -rf "$BIN_DIR/her-console"
  cp -R "$TMP/her-console" "$BIN_DIR/her-console"
  [ -z "$FOR_USER" ] || chown -R "$FOR_USER:$(id -gn "$FOR_USER")" "$BIN_DIR/her-console"
fi
# agent-desktop, which Her's computer use runs on a desktop (docs/linux.md
# §5), in a folder of its own beside her: its clipboard helper refuses a
# folder that others can write to. It needs glibc.
if [ "$MODE" = machine ] && grep -q " her-computer-$OS-$ARCH.tar.gz\$" "$TMP/checksums.txt" \
  && { [ -e /lib64/ld-linux-x86-64.so.2 ] || [ -e /lib/ld-linux-aarch64.so.1 ]; }; then
  fetch "her-computer-$OS-$ARCH.tar.gz"
  mkdir "$TMP/her-computer"
  tar --no-same-owner -xzf "$TMP/her-computer-$OS-$ARCH.tar.gz" -C "$TMP/her-computer"
  rm -rf "$BIN_DIR/her-computer"
  cp -R "$TMP/her-computer" "$BIN_DIR/her-computer"
  chmod -R u+rwX,go-w,go+rX "$BIN_DIR/her-computer"
  [ -z "$FOR_USER" ] || chown -R "$FOR_USER:$(id -gn "$FOR_USER")" "$BIN_DIR/her-computer"
fi
# Her's PDF worker and PDFium (docs/linux.md §4), from the same release as
# her, which is static and cannot load the library itself. They need glibc.
if [ "$MODE" = machine ] && grep -q " her-pdf-$OS-$ARCH.tar.gz\$" "$TMP/checksums.txt" \
  && { [ -e /lib64/ld-linux-x86-64.so.2 ] || [ -e /lib/ld-linux-aarch64.so.1 ]; }; then
  fetch "her-pdf-$OS-$ARCH.tar.gz"
  mkdir "$TMP/her-pdf"
  tar --no-same-owner -xzf "$TMP/her-pdf-$OS-$ARCH.tar.gz" -C "$TMP/her-pdf"
  rm -rf "$BIN_DIR/her-pdf"
  cp -R "$TMP/her-pdf" "$BIN_DIR/her-pdf"
  [ -z "$FOR_USER" ] || chown -R "$FOR_USER:$(id -gn "$FOR_USER")" "$BIN_DIR/her-pdf"
fi
# Computer Control's helper, beside hermeshd, which starts it while one of
# the owner's devices sees this screen (docs/computer-control-linux.md).
if [ "$MODE" = machine ] && grep -q " hermesh-screen-$OS-$ARCH\$" "$TMP/checksums.txt"; then
  fetch "hermesh-screen-$OS-$ARCH"
  put "$TMP/hermesh-screen-$OS-$ARCH" "$BIN_DIR/hermesh-screen"
fi
echo "✓ installed to $BIN_DIR"
if [ -z "$FOR_USER" ]; then
  case ":$PATH:" in
    *":$BIN_DIR:"*) ;;
    *) echo "note: $BIN_DIR is not on your PATH; add it with:"
       echo "  echo 'export PATH=\"\$HOME/.local/bin:\$PATH\"' >> ~/.profile && . ~/.profile" ;;
  esac
fi

if [ "$MODE" = cli ]; then
  echo "Next: hermesh auth login   (the official center; or give a connection address)"
  exit 0
fi

if [ "$MODE" = device ]; then
  # A trusted device joins your Hermesh, or, with no other device yet,
  # sets it up (signing in with a code a browser shows).
  set -- device join
  if [ -z "$ADDRESS" ] && [ -n "$TTY" ]; then
    printf 'Is Hermesh set up on another device already (your iPhone or Mac)? [Y/n] '
    read -r yes <"$TTY" || true
    case "$yes" in n* | N*) set -- device setup ;; esac
  fi
else
  set -- pair
  [ -n "$NAME" ] && set -- "$@" --name "$NAME"
fi
[ -n "$ADDRESS" ] && set -- "$@" "$ADDRESS"
# The terminal goes to hermeshd as its stdin, for what it asks.
[ -z "$FOR_USER" ] || cd "$home"
if [ -n "$TTY" ]; then
  as_user "$BIN_DIR/hermeshd" "$@" <"$TTY"
else
  as_user "$BIN_DIR/hermeshd" "$@"
fi
# Installed by root: its commands, as the service, are that user's.
if [ -n "$FOR_USER" ]; then
  echo
  echo "Hermesh runs as $FOR_USER: run these as $FOR_USER (su - $FOR_USER)"
  if ! su - "$FOR_USER" -c 'command -v hermeshd' >/dev/null 2>&1; then
    echo "  ($FOR_USER's PATH lacks $BIN_DIR: echo 'export PATH=\"\$HOME/.local/bin:\$PATH\"' >> $home/.profile)"
  fi
fi
