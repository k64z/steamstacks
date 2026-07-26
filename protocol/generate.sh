#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
TEMP_DIR="$(mktemp -d)"
CONTAINER_ID=""
# The container is created mid-script and removed at the end; without it in
# the trap, any failure in between (a docker cp for a proto upstream renamed,
# say) aborts under set -e and orphans a container pinning the image layers.
cleanup() {
    rm -rf "$TEMP_DIR"
    [ -n "$CONTAINER_ID" ] && docker rm "$CONTAINER_ID" > /dev/null 2>&1
    return 0
}
trap cleanup EXIT

PROTO_REPO="https://github.com/SteamDatabase/Protobufs"
PROTO_DIR="$TEMP_DIR/Protobufs"
REV_FILE="$SCRIPT_DIR/UPSTREAM_REV"

# protoc-gen-go must match the google.golang.org/protobuf the library links
# against, or generated code and runtime disagree about protoimpl versions.
# Derived from go.mod rather than restated in the Dockerfile so the two
# cannot drift — nothing in CI would catch it if they did.
# Handles both `require google.golang.org/protobuf v1.2.3` and the
# indented form inside a require ( ... ) block.
PROTOBUF_VERSION="$(awk '{ for (i = 1; i < NF; i++) if ($i == "google.golang.org/protobuf") { print $(i + 1); exit } }' "$SCRIPT_DIR/../go.mod")"
if [ -z "$PROTOBUF_VERSION" ]; then
    echo "error: could not read google.golang.org/protobuf version from go.mod" >&2
    exit 1
fi
echo "protoc-gen-go version (from go.mod): $PROTOBUF_VERSION"

echo "Cloning SteamDatabase/Protobufs..."
git clone --depth 1 "$PROTO_REPO" "$PROTO_DIR"

# Record which upstream revision produced this output — the clone is
# throwaway, so without this there is no way to tell later what the
# committed .pb.go files were generated from. Written to a tracked file
# (not just printed) so the two endpoints of a future `git diff
# <old-rev>..<new-rev>` against the upstream repo are recoverable.
UPSTREAM_REV="$(git -C "$PROTO_DIR" rev-parse HEAD)"
echo "Upstream revision: $UPSTREAM_REV"

BUILD_DIR="$TEMP_DIR/build"
mkdir -p "$BUILD_DIR"

# Paths are relative to the upstream repo root: the mobile-only services live
# under webui/ rather than steam/, and upstream has no steam/ equivalent for
# them. Everything is copied flat into the build dir because the protos import
# each other by bare filename.
PROTOS=(
    "steam/steammessages_base.proto"
    "steam/steammessages_unified_base.steamclient.proto"
    "steam/steammessages_auth.steamclient.proto"
    "steam/steammessages_clientserver_login.proto"
    "steam/steammessages_clientserver_friends.proto"
    "steam/encrypted_app_ticket.proto"
    "steam/steammessages_clientserver.proto"
    "steam/steammessages_clientserver_2.proto"
    "steam/enums.proto"
    "steam/steammessages_twofactor.steamclient.proto"
    "steam/steammessages_credentials.steamclient.proto"
    "webui/service_mobiledevice.proto"
    "webui/service_mobileapp.proto"
    "webui/service_mobileperaccount.proto"
)

# Entries come from more than one upstream directory but are copied flat, so
# two of them sharing a basename would silently overwrite each other: protoc
# would compile only the survivor, the extraction loop below would docker cp
# its output twice, and the run would exit 0 with one service's messages
# missing from the package. Upstream has many cross-directory basename
# collisions (steammessages_base.proto alone exists in several), so the
# clash is a plausible slip when adding a proto, not a hypothetical.
copied_basenames=""
for proto in "${PROTOS[@]}"; do
    base="$(basename "$proto")"
    case " $copied_basenames " in
        *" $base "*)
            echo "error: two PROTOS entries share the basename $base; flattened into one build dir they would overwrite each other" >&2
            exit 1
            ;;
    esac
    copied_basenames="$copied_basenames $base"
    cp "$PROTO_DIR/$proto" "$BUILD_DIR/"
done

# grep exits 2 on error, which `if grep -q ...` cannot tell apart from 1 (no
# match) — a guard that reads "no match" out of a failed read is not a guard.
# Every scan below routes through this, which treats anything above 1 as
# fatal. Never call it in a subshell, or the exit will not take the run down.
COMMON_BASE_IMPORT='^import "common_base\.proto";$'
proto_matches() {
    local status
    if grep -l "$1" "$BUILD_DIR"/*.proto > /dev/null 2>&1; then
        return 0
    else
        status=$?
    fi
    if [ "$status" -gt 1 ]; then
        echo "error: grep failed scanning the copied protos (exit $status) for: $1" >&2
        exit 1
    fi
    return 1
}

# webui/ protos import common_base.proto, which redeclares the extensions
# (description, service_description, method_description, …) and the NoResponse
# message that steammessages_unified_base.steamclient.proto already declares —
# same names, same extension field numbers, same (empty) proto package. protoc
# rejects that outright ("description is already defined"), and since every
# proto here generates into the single protocol Go package there is no
# namespace to separate the two into. Point the webui protos at the steam base
# instead: every symbol the protos listed above use from common_base exists
# there identically, so nothing about the wire format or the generated
# messages changes.
#
# The steam base is NOT a superset, though: common_base also declares
# NotImplemented, which it does not. Plenty of webui protos reference
# .NotImplemented, so adding one to PROTOS would otherwise fail as an opaque
# protoc error against a file whose import line no longer mentions
# common_base at all — hence the explicit check after the rewrite.
if ! proto_matches "$COMMON_BASE_IMPORT"; then
    # Upstream dropping the import is a benign cleanup that makes the rewrite
    # unnecessary; say so and carry on rather than blocking every unrelated
    # regeneration until someone edits this script.
    echo "note: no proto imports common_base.proto; the rewrite below is now a no-op and can be dropped" >&2
fi
sed -i.bak 's|^import "common_base\.proto";$|import "steammessages_unified_base.steamclient.proto";|' "$BUILD_DIR"/*.proto
rm -f "$BUILD_DIR"/*.bak
# Anchored to exactly what sed rewrote, so a mention of common_base.proto in
# a comment or a path-qualified import does not fail a run that is fine.
if proto_matches "$COMMON_BASE_IMPORT"; then
    echo "error: common_base.proto still imported after rewrite" >&2
    exit 1
fi
if proto_matches '\.NotImplemented'; then
    echo "error: a listed proto references .NotImplemented, which common_base.proto declares and steammessages_unified_base.steamclient.proto does not; the import rewrite above cannot cover it" >&2
    exit 1
fi

cp "$SCRIPT_DIR/Dockerfile" "$BUILD_DIR/"

echo "Building protoc Docker image..."
docker build \
    --build-arg "PROTOBUF_VERSION=$PROTOBUF_VERSION" \
    -t steamstacks-protoc "$BUILD_DIR"

echo "Extracting generated Go files..."
CONTAINER_ID=$(docker create steamstacks-protoc)
for proto in "${PROTOS[@]}"; do
    go_file="$(basename "${proto%.proto}").pb.go"
    docker cp "$CONTAINER_ID:/build/$go_file" "$SCRIPT_DIR/$go_file"
    echo "  $go_file"
done

printf '%s\n' "$UPSTREAM_REV" > "$REV_FILE"

echo "Done. Generated from SteamDatabase/Protobufs $UPSTREAM_REV"
