#!/usr/bin/env bash
#
# Start a local OpenFGA server backed by XuguDB.
#
# The XuguDB driver is pure Go, so no cgo, shared library or build tag is needed:
# a plain `go build` produces a binary that speaks the xugu engine.
#
# The connection string is passed to the server through the environment, never
# through argv, so credentials do not appear in `ps` output. Nothing is written
# to this repository: the DSN is read from an env file outside it.
#
# Usage:
#   ./scripts/run-xugu-local.sh                 # xugu, migrate first, foreground
#   ./scripts/run-xugu-local.sh --memory        # in-memory, no database needed
#   ./scripts/run-xugu-local.sh --build         # force a rebuild first
#   ./scripts/run-xugu-local.sh --no-migrate    # serve without running migrations
#   ./scripts/run-xugu-local.sh --check         # verify connectivity, then exit
#
# Environment:
#   XUGU_ENV_FILE        env file holding XUGU_TEST_DSN or OPENFGA_DATASTORE_URI
#                        (default: ~/.config/openfga/xugu-test.env)
#   OPENFGA_DATASTORE_URI / XUGU_TEST_DSN   connect string, takes precedence
#   OPENFGA_GRPC_ADDR    default 0.0.0.0:8081
#   OPENFGA_HTTP_ADDR    default 0.0.0.0:8080
#   OPENFGA_PLAYGROUND   set to true to serve the playground on :3000
#   OPENFGA_LOG_LEVEL    default info
#   BIN_DIR              build output directory (default: <repo>/bin)

set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
BIN_DIR="${BIN_DIR:-$REPO_ROOT/bin}"
BIN="$BIN_DIR/openfga"
ENV_FILE="${XUGU_ENV_FILE:-$HOME/.config/openfga/xugu-test.env}"

ENGINE="xugu"
FORCE_BUILD=0
RUN_MIGRATE=1
CHECK_ONLY=0

GRPC_ADDR="${OPENFGA_GRPC_ADDR:-0.0.0.0:8081}"
HTTP_ADDR="${OPENFGA_HTTP_ADDR:-0.0.0.0:8080}"
PLAYGROUND="${OPENFGA_PLAYGROUND:-false}"
LOG_LEVEL="${OPENFGA_LOG_LEVEL:-info}"

usage() {
	cat <<'USAGE'
Start a local OpenFGA server backed by XuguDB.

The XuguDB driver is pure Go, so no cgo, shared library or build tag is needed:
a plain `go build` produces a binary that speaks the xugu engine.

The connection string is passed to the server through the environment, never
through argv, so credentials do not appear in `ps` output. Nothing is written
to this repository: the DSN is read from an env file outside it.

Usage:
  ./scripts/run-xugu-local.sh                 # xugu, migrate first, foreground
  ./scripts/run-xugu-local.sh --memory        # in-memory, no database needed
  ./scripts/run-xugu-local.sh --build         # force a rebuild first
  ./scripts/run-xugu-local.sh --no-migrate    # serve without running migrations
  ./scripts/run-xugu-local.sh --check         # verify connectivity, then exit
  ./scripts/run-xugu-local.sh --http-addr 127.0.0.1:8080 --grpc-addr 127.0.0.1:8081

Options:
  --engine memory|xugu   datastore engine (default: xugu)
  --memory               shorthand for --engine memory
  --build                rebuild the binary even if it exists
  --no-migrate           skip migrations before serving
  --check                run migrations and a connectivity check, then exit
  --http-addr ADDR       HTTP listen address (default 0.0.0.0:8080)
  --grpc-addr ADDR       gRPC listen address (default 0.0.0.0:8081)
  --playground           serve the playground on :3000
  -h, --help             show this help

Environment:
  XUGU_ENV_FILE        env file holding XUGU_TEST_DSN or OPENFGA_DATASTORE_URI
                       (default: ~/.config/openfga/xugu-test.env)
  OPENFGA_DATASTORE_URI / XUGU_TEST_DSN   connect string, takes precedence
  OPENFGA_GRPC_ADDR    default 0.0.0.0:8081
  OPENFGA_HTTP_ADDR    default 0.0.0.0:8080
  OPENFGA_PLAYGROUND   set to true to serve the playground on :3000
  OPENFGA_LOG_LEVEL    default info
  BIN_DIR              build output directory (default: <repo>/bin)
USAGE
}

while [ $# -gt 0 ]; do
	case "$1" in
	--memory) ENGINE="memory" ;;
	--engine)
		shift
		[ $# -gt 0 ] || { echo "error: --engine needs a value" >&2; exit 2; }
		ENGINE="$1"
		;;
	--build) FORCE_BUILD=1 ;;
	--no-migrate) RUN_MIGRATE=0 ;;
	--check) CHECK_ONLY=1 ;;
	--playground) PLAYGROUND="true" ;;
	--http-addr)
		shift
		[ $# -gt 0 ] || { echo "error: --http-addr needs a value" >&2; exit 2; }
		HTTP_ADDR="$1"
		;;
	--grpc-addr)
		shift
		[ $# -gt 0 ] || { echo "error: --grpc-addr needs a value" >&2; exit 2; }
		GRPC_ADDR="$1"
		;;
	-h | --help)
		usage
		exit 0
		;;
	*)
		echo "error: unknown argument: $1" >&2
		usage >&2
		exit 2
		;;
	esac
	shift
done

case "$ENGINE" in
memory | xugu) ;;
*)
	echo "error: --engine must be memory or xugu, got: $ENGINE" >&2
	exit 2
	;;
esac

# ---------------------------------------------------------------- credentials

# Load the env file before validating, so a user who keeps the DSN there need
# not export anything. Existing values win.
if [ "$ENGINE" = "xugu" ] && [ -f "$ENV_FILE" ]; then
	# shellcheck disable=SC1090
	set -a
	. "$ENV_FILE"
	set +a
fi

if [ "$ENGINE" = "xugu" ]; then
	DSN="${OPENFGA_DATASTORE_URI:-${XUGU_TEST_DSN:-}}"
	if [ -z "$DSN" ]; then
		env_dir="$(dirname "$ENV_FILE")"
		mkdir_hint=""
		case "$env_dir" in
		/ | .) ;;
		*) mkdir_hint="  mkdir -p '$env_dir'"$'\n' ;;
		esac
		cat >&2 <<EOF
error: no XuguDB connection string.

Set XUGU_TEST_DSN or OPENFGA_DATASTORE_URI, or put one of them in an env file:

${mkdir_hint}  cat > '$ENV_FILE' <<'ENV'
  export OPENFGA_DATASTORE_URI='IP=host;Port=5138;DB=database;User=user;PWD=secret;SCHEMA=schema;CHAR_SET=UTF8;COMPATIBLE_MODE=MySQL;AUTO_COMMIT=on'
  ENV
  chmod 600 '$ENV_FILE'

Keep that file out of version control. Use --memory for a database-free run.
EOF
		exit 1
	fi
	# Export rather than pass on the command line: argv is world-readable.
	export OPENFGA_DATASTORE_ENGINE="xugu"
	export OPENFGA_DATASTORE_URI="$DSN"
fi

# ---------------------------------------------------------------------- build

need_build=$FORCE_BUILD
if [ ! -x "$BIN" ]; then
	need_build=1
fi

if [ "$need_build" -eq 1 ]; then
	echo "==> building $BIN"
	# CGO is deliberately off: the xugu driver is pure Go, and disabling cgo
	# keeps the binary free of the host toolchain's libc assumptions.
	(cd "$REPO_ROOT" && CGO_ENABLED=0 go build -o "$BIN" ./cmd/openfga)
fi

if [ "$ENGINE" = "xugu" ] && [ "$RUN_MIGRATE" -eq 1 ]; then
	# Migrating first is safe to repeat: at revision 5 it only re-reads the
	# version marker and projects the required columns.
	echo "==> applying/verifying migrations"
	"$BIN" migrate
fi

if [ "$CHECK_ONLY" -eq 1 ]; then
	echo "==> connectivity check"
	# validate-models reports per-store progress on stderr; keep a quiet summary
	# on success and show everything only when it actually fails.
	err_log="$(mktemp)"
	trap 'rm -f "$err_log"' EXIT
	if ! "$BIN" validate-models >/dev/null 2>"$err_log"; then
		echo "error: connectivity check failed" >&2
		cat "$err_log" >&2
		exit 1
	fi
	echo "ok: connected and migrations are current"
	exit 0
fi

# --------------------------------------------------------------------- serve

echo
echo "==> starting OpenFGA"
echo "    engine     : $ENGINE"
echo "    grpc       : $GRPC_ADDR"
echo "    http       : $HTTP_ADDR"
echo "    playground : $PLAYGROUND${PLAYGROUND:+ (port 3000 when enabled)}"
echo "    log level  : $LOG_LEVEL"
if [ "$ENGINE" = "xugu" ]; then
	# Report the target without revealing credentials.
	case "$DSN" in
	*IP=*)
		printf '    datastore  : %s\n' \
			"$(printf '%s' "$DSN" | tr ';' '\n' | sed -n 's/^[Ii][Pp]=//p') $(printf '%s' "$DSN" | tr ';' '\n' | sed -n 's/^[Pp]ort=//p')" \
			| sed 's/ *$//'
		;;
	esac
fi
echo "    stop       : Ctrl-C"
echo

exec "$BIN" run \
	--grpc-addr "$GRPC_ADDR" \
	--http-addr "$HTTP_ADDR" \
	--playground-enabled="$PLAYGROUND" \
	--log-level "$LOG_LEVEL"
