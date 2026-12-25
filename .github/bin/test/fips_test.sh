#!/usr/bin/env bash
# Copyright 2026 Aerospike
# SPDX-License-Identifier: Apache-2.0
#
# Tests asconfig in FIPS 140-3 mode against an Aerospike Database server that is
# in FIPS mode too.
#
#   fips_test.sh <image> [<binary>]
#
# Runs the asconfig installed in <image>, or <binary> (a Linux one) mounted into
# it. Needs docker, or CONTAINER_ENGINE=podman, and openssl.
#
# FIPS mode follows the kernel's flag, /proc/sys/crypto/fips_enabled. Hosted
# runners can't boot a kernel in FIPS mode, and Ubuntu's kernels don't even have
# the flag, so docker has nothing to mount a file over. Instead, each container
# mounts a /proc/sys of its own that has it: see with-flag.sh below. asconfig and
# the server read it as they would the real one. On a host whose kernel is in FIPS
# mode, the test runs the same.
# shellcheck disable=SC2015 # `A && B || fail` fails when either is false, as intended.
set -euo pipefail

IMAGE="${1:?usage: $0 <image> [<binary>]}"
BINARY="${2:-}"
ENGINE="${CONTAINER_ENGINE:-docker}"
# FIPS mode needs the UBI image: the Ubuntu one has no OpenSSL FIPS provider. It
# comes with an evaluation feature key.
SERVER_IMAGE="${FIPS_SERVER_IMAGE:-aerospike/aerospike-server-enterprise-ubi:8.2.1.0}"

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd)"
MODULE="$(sed -n 's/^GOFIPS140 := //p' "$REPO_ROOT/Makefile")"
[ -n "$MODULE" ] || { echo "no GOFIPS140 in the Makefile" >&2; exit 1; }

# For with-flag.sh, since the server's image has no mount command. It is static, so
# it runs in any image.
BUSYBOX_IMAGE="busybox:1.37.0-musl"

SERVER="asconfig-fips-test-$$"
WORK="$(mktemp -d)"
trap '"$ENGINE" rm -f "$SERVER" >/dev/null 2>&1 || true; rm -rf "$WORK"' EXIT

fail() {
  echo "FAIL: $1" >&2
  shift
  [ "$#" -eq 0 ] || printf '%s\n' "$@" >&2
  exit 1
}

busybox="$("$ENGINE" create "$BUSYBOX_IMAGE")"
"$ENGINE" cp "$busybox:/bin/busybox" "$WORK/busybox" >/dev/null
"$ENGINE" rm "$busybox" >/dev/null

# with-flag.sh <0|1> <command>...
# Runs the command where the kernel's FIPS flag is as given, and the rest of
# /proc/sys is the real one.
cat >"$WORK/with-flag.sh" <<'EOF'
set -e
bb=/work/busybox
flag=$1
shift
$bb mkdir -p /run/proc-sys
$bb mount -t tmpfs tmpfs /run/proc-sys
for dir in /proc/sys/*; do
  name=${dir##*/}
  [ "$name" != crypto ] || continue
  $bb mkdir "/run/proc-sys/$name"
  $bb mount -o bind "$dir" "/run/proc-sys/$name"
done
$bb mkdir /run/proc-sys/crypto
echo "$flag" >/run/proc-sys/crypto/fips_enabled
$bb mount -o rbind /run/proc-sys /proc/sys
exec "$@"
EOF

# The CA, the server's certificate, and one for the server's first user, admin.
openssl req -x509 -newkey rsa:2048 -nodes -sha256 -days 2 -subj "/CN=asconfig-test-ca" \
  -keyout "$WORK/ca.key" -out "$WORK/ca.pem" 2>/dev/null
for name in server admin; do
  openssl req -newkey rsa:2048 -nodes -sha256 -subj "/CN=$name" \
    -keyout "$WORK/$name.key" -out "$WORK/$name.csr" 2>/dev/null
  openssl x509 -req -sha256 -days 2 -in "$WORK/$name.csr" -CA "$WORK/ca.pem" -CAkey "$WORK/ca.key" \
    -CAcreateserial -extfile <(echo "subjectAltName=DNS:$name") -out "$WORK/$name.pem" 2>/dev/null
done

cat >"$WORK/aerospike.conf" <<'EOF'
service {
    cluster-name fips-test
    feature-key-file /etc/aerospike/features.conf
    enforce-fips true
}
logging {
    console {
        context any info
    }
}
security {
}
network {
    tls server {
        ca-file /work/ca.pem
        cert-file /work/server.pem
        key-file /work/server.key
        protocols TLSv1.2,+TLSv1.3
    }
    service {
        address any
        port 3000
        tls-address any
        tls-port 4333
        tls-name server
        tls-authenticate-client any
    }
    heartbeat {
        mode mesh
        address local
        port 3002
        interval 150
        timeout 10
    }
    fabric {
        address local
        port 3001
    }
}
namespace test {
    replication-factor 1
    storage-engine memory {
        data-size 1G
    }
}
EOF
# Containers read these files as other users.
chmod 755 "$WORK"
chmod 644 "$WORK"/*
chmod 755 "$WORK/busybox"

# --privileged is for the mounts.
"$ENGINE" run -d --name "$SERVER" --privileged --user 0 -v "$WORK:/work:ro" --entrypoint /work/busybox \
  "$SERVER_IMAGE" sh /work/with-flag.sh 1 /usr/bin/asd --foreground --config-file /work/aerospike.conf >/dev/null

for _ in $(seq 60); do
  logs="$("$ENGINE" logs "$SERVER" 2>&1)"
  ! grep -q 'service ready' <<<"$logs" || break
  sleep 1
done
grep -q 'service ready' <<<"$logs" || fail "the server did not start" "$logs"
grep 'FIPS mode on:' <<<"$logs" || fail "the server is not in FIPS mode" "$logs"

# asconfig <fips-on|fips-off> <engine option>... -- <argument>...
# Runs asconfig on a host that is in FIPS mode, or isn't.
# Sets out, err and rc.
asconfig() {
  local options=(--privileged --user 0 -v "$WORK:/work:ro" --entrypoint /work/busybox --network "container:$SERVER")
  local flag=0
  [ "$1" != fips-on ] || flag=1
  shift
  [ -z "$BINARY" ] || options+=(-v "$BINARY:/usr/bin/asconfig:ro")
  while [ "$1" != -- ]; do
    options+=("$1")
    shift
  done
  shift
  rc=0
  out="$("$ENGINE" run --rm "${options[@]}" "$IMAGE" sh /work/with-flag.sh "$flag" asconfig "$@" 2>"$WORK/stderr")" || rc=$?
  err="$(cat "$WORK/stderr")"
}

connect=(-h 127.0.0.1:4333 --no-config-file --tls-enable --tls-name server --tls-cafile /work/ca.pem
  --tls-certfile /work/admin.pem --tls-keyfile /work/admin.key)
on="FIPS 140-3 mode on (Go Cryptographic Module $MODULE)"
off="FIPS 140-3 mode off (Go Cryptographic Module $MODULE)"

asconfig fips-on -- --version
[ "$rc" -eq 0 ] && grep -qxF "$on" <<<"$out" || fail "FIPS mode is not on, on a host in FIPS mode" "$out" "$err"
echo "ok: on a host in FIPS mode, $on"

asconfig fips-off -- --version
[ "$rc" -eq 0 ] && grep -qxF "$off" <<<"$out" || fail "FIPS mode is not off, on any other host" "$out" "$err"
echo "ok: on any other host, $off"

asconfig fips-on -e GODEBUG=fips140=off -- --version
[ "$rc" -eq 0 ] && grep -qxF "$on" <<<"$out" || fail "GODEBUG turned FIPS mode off" "$out" "$err"
grep -qF 'Ignoring GODEBUG=fips140=off' <<<"$err" || fail "GODEBUG was ignored without a warning" "$err"
echo "ok: GODEBUG can't turn FIPS mode off"

asconfig fips-on -- generate "${connect[@]}" --auth PKI
[ "$rc" -eq 0 ] && grep -qE 'enforce-fips +true' <<<"$out" || fail "generate with a PKI login" "$out" "$err"
grep -qF "$on" <<<"$err" || fail "generate does not log that FIPS mode is on" "$err"
echo "ok: generate with a PKI login"

printf '%s\n' "$out" >"$WORK/generated.conf"
asconfig fips-on -- diff server "${connect[@]}" --auth PKI /work/generated.conf
[ "$rc" -eq 0 ] || fail "diff server with a PKI login" "$out" "$err"
echo "ok: diff server with a PKI login"

asconfig fips-on -- generate "${connect[@]}" -U admin -P admin
[ "$rc" -ne 0 ] && grep -qF "internal users can't log in with a password in FIPS 140-3 mode" <<<"$err" ||
  fail "an internal login was not refused, or not clearly" "$out" "$err"
echo "ok: an internal login is refused"
