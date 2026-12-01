#!/usr/bin/env sh

SCRIPT_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
. "$SCRIPT_DIR/../script.sh"

if [ -z "$1" ]; then usage; fi

. "$SCRIPT_DIR/release.sh"

# skip tells the runner to skip all tests of this MTA (exit code integration.ExitSkip)
skip() {
  echo "$@"
  exit 99
}

TARGET=$(release_target)
CACHE_DIR="${STALWART_CACHE_DIR:-${XDG_CACHE_HOME:-$HOME/.cache}/go-milter-integration}/stalwart-$STALWART_VERSION-cli-$STALWART_CLI_VERSION-$TARGET"

installed() {
  command -v stalwart >/dev/null && command -v stalwart-cli >/dev/null
}

cached() {
  [ -x "$CACHE_DIR/stalwart" ] && [ -x "$CACHE_DIR/stalwart-cli" ]
}

# download_stalwart downloads stalwart and stalwart-cli into the directory $1
download_stalwart() {
  download_release stalwartlabs/stalwart "stalwart-$TARGET.tar.gz" "$STALWART_VERSION" "$1" &&
    download_release stalwartlabs/cli "stalwart-cli-$TARGET.tar.xz" "$STALWART_CLI_VERSION" "$1" &&
    tar -xzf "$1/stalwart-$TARGET.tar.gz" -C "$1" stalwart &&
    tar -xJf "$1/stalwart-cli-$TARGET.tar.xz" -C "$1" "stalwart-cli-$TARGET/stalwart-cli" &&
    mv "$1/stalwart-cli-$TARGET/stalwart-cli" "$1/stalwart-cli" &&
    chmod 0755 "$1/stalwart" "$1/stalwart-cli" &&
    rm -rf "$1/stalwart-$TARGET.tar.gz" "$1/stalwart-cli-$TARGET.tar.xz" "$1/stalwart-cli-$TARGET"
}

# use_stalwart puts stalwart and stalwart-cli on the PATH, downloading them when necessary.
# When we cannot get them, we tell the runner to skip this MTA.
use_stalwart() {
  if installed; then
    return 0
  fi
  if ! cached; then
    can_download || skip "stalwart/stalwart-cli are not installed and we cannot download them on this machine"
    mkdir -p "$(dirname "$CACHE_DIR")" || skip "could not create $(dirname "$CACHE_DIR")"
    tmp=$(mktemp -d "$CACHE_DIR.XXXXXX") || skip "could not create temporary directory"
    if ! download_stalwart "$tmp"; then
      rm -rf "$tmp"
      skip "could not download stalwart/stalwart-cli"
    fi
    # another run might have been faster
    if cached; then
      rm -rf "$tmp"
    else
      rm -rf "$CACHE_DIR"
      if ! mv "$tmp" "$CACHE_DIR"; then
        rm -rf "$tmp"
        skip "could not move $tmp to $CACHE_DIR"
      fi
    fi
  fi
  PATH="$CACHE_DIR:$PATH"
  export PATH
}

if [ "tags" = "$1" ]; then
  # The runner gives the tags command only one minute, so we only check here if we can download Stalwart.
  # The download happens in the start command (that skips all tests when the download fails).
  installed || cached || can_download || die "stalwart/stalwart-cli are not installed and we cannot download them on this machine"
  echo "exec-foreground"
  echo "mta-stalwart"
  echo "auth-no"
  echo "auth-plain"
  echo "tls-no"
  echo "tls-starttls"
  exit 0
fi

# Stalwart (>= 0.16/1.0) keeps its configuration in its data store. The only file is config.json that names the store.
# We start Stalwart in recovery mode (management API only, no mail services), push our configuration with
# stalwart-cli apply and then start Stalwart normally.
ADMIN_PASSWORD="integration-admin"

# wait_for_recovery waits until the recovery mode management API on port $1 answers.
# It returns 2 when Stalwart could not bind to the port (log file $2) and 1 when Stalwart exited or did not come up.
wait_for_recovery() {
  i=0
  while [ $i -lt 100 ]; do
    if stalwart-cli --no-color --url "http://127.0.0.1:$1" --user admin --password "$ADMIN_PASSWORD" describe Domain >/dev/null 2>&1; then
      return 0
    fi
    if grep -q "Failed to bind" "$2" 2>/dev/null; then
      return 2
    fi
    kill -0 "$RECOVERY_PID" 2>/dev/null || return 1
    i=$((i + 1))
    sleep 0.2
  done
  return 1
}

# random_port prints a random port between 20000 and 29999.
# These ports are outside the ephemeral port ranges of Linux and macOS, so they do not collide with the ports the
# runner reserved for us (those come from the ephemeral range).
random_port() {
  awk -v seed="$$$1$MTA_PORT" 'BEGIN { srand(seed % 2147483647); print 20000 + int(rand() * 10000) }'
}

if [ "start" = "$1" ]; then
  parse_args "$@"
  use_stalwart
  mkdir -p "$SCRATCH_DIR/data" || die "could not create $SCRATCH_DIR/data"
  cp "$SCRATCH_DIR/../cert.pem" "$SCRATCH_DIR/cert.pem" || die "could not create $SCRATCH_DIR/cert.pem"
  cp "$SCRATCH_DIR/../key.pem" "$SCRATCH_DIR/key.pem" || die "could not create $SCRATCH_DIR/key.pem"
  printf '{"@type":"RocksDb","path":"%s/data/"}\n' "$SCRATCH_DIR" >"$SCRATCH_DIR/config.json" || die "could not create $SCRATCH_DIR/config.json"
  render_template <"$SCRIPT_DIR/setup.ndjson" >"$SCRATCH_DIR/setup.ndjson" || die "could not create $SCRATCH_DIR/setup.ndjson"
  render_template <"$SCRIPT_DIR/accounts.ndjson" >"$SCRATCH_DIR/accounts.ndjson" || die "could not create $SCRATCH_DIR/accounts.ndjson"

  # do not leave the recovery mode Stalwart running when we get killed or fail
  RECOVERY_PID=
  trap '[ -n "$RECOVERY_PID" ] && kill $RECOVERY_PID 2>/dev/null' EXIT
  trap 'exit 1' INT TERM

  # The recovery mode needs its own HTTP port. We cannot ask the runner for one, so try random ports.
  attempt=0
  while :; do
    attempt=$((attempt + 1))
    RECOVERY_PORT=$(random_port "$attempt")
    STALWART_RECOVERY_MODE=1 STALWART_RECOVERY_MODE_PORT=$RECOVERY_PORT STALWART_RECOVERY_ADMIN="admin:$ADMIN_PASSWORD" \
      stalwart --config "$SCRATCH_DIR/config.json" >"$SCRATCH_DIR/recovery.log" 2>&1 &
    RECOVERY_PID=$!
    wait_for_recovery "$RECOVERY_PORT" "$SCRATCH_DIR/recovery.log"
    result=$?
    if [ $result -eq 0 ]; then
      break
    fi
    kill $RECOVERY_PID 2>/dev/null
    wait $RECOVERY_PID 2>/dev/null
    RECOVERY_PID=
    if [ $result -ne 2 ] || [ $attempt -ge 5 ]; then
      cat "$SCRATCH_DIR/recovery.log"
      die "stalwart recovery mode did not come up"
    fi
  done
  export STALWART_URL="http://127.0.0.1:$RECOVERY_PORT" STALWART_USER=admin STALWART_PASSWORD="$ADMIN_PASSWORD"
  stalwart-cli --no-color apply --quiet --file "$SCRATCH_DIR/setup.ndjson" || die "stalwart-cli apply setup.ndjson failed"
  # the relaxed password policy only applies after a reload, and we need it for password1/password2
  echo '{}' | stalwart-cli --no-color create Action/ReloadSettings --stdin >/dev/null || die "stalwart reload failed"
  stalwart-cli --no-color apply --quiet --file "$SCRATCH_DIR/accounts.ndjson" || die "stalwart-cli apply accounts.ndjson failed"
  kill $RECOVERY_PID
  wait $RECOVERY_PID 2>/dev/null
  RECOVERY_PID=
  trap - EXIT INT TERM
  unset STALWART_URL STALWART_USER STALWART_PASSWORD

  echo $$ >"$SCRATCH_DIR/stalwart.pid"
  exec stalwart --config "$SCRATCH_DIR/config.json"
fi

if [ "stop" = "$1" ]; then
  parse_args "$@"
  kill "$(head -n1 "${SCRATCH_DIR}/stalwart.pid")"
  exit 0
fi

usage "Unknown command $1"
