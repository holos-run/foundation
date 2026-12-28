#!/usr/bin/env bash
# cosign.sh signs a published package and verifies the signature.
#
#	release/cosign.sh sign <module path> <version> <digest>   sign with $COSIGN_KEY and $COSIGN_PASSWORD
#	release/cosign.sh verify <module path> <version>          verify as a customer does
#
# For example:
#
#	release/cosign.sh verify packages.holos.run/coredns v0.1.0
#
# It needs cosign 3.1.7 or later, and it is a script and not Go so that nothing
# else runs beside the key. $REGISTRY is another place to look, such as a mirror.
# $PUBLIC_KEY is the public key of packages that are not of this repository.
set -euo pipefail

registry=${REGISTRY:-quay.io/holos-run}
here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
public_key=${PUBLIC_KEY:-$here/../signing-keys/holos-foundation.pub}

die() { echo "$0: $*" >&2; exit 1; }

# The version of a module is only its tag, which anyone who can write to the
# registry can move. So the signature is for the path and the version too.
verify() { # <tag or digest, with its : or @>
  cosign verify --key "$public_key" --rekor-threshold=0 "${annotations[@]}" "$repository$1"
}

sign() {
  if verify "@$digest" >/dev/null 2>&1; then
    echo "$repository@$digest has the signature already" >&2
    return
  fi
  cosign public-key --key env://COSIGN_KEY | cmp - "$public_key" ||
    die "the private key does not belong to $public_key"
  # signing-config.json names no service, so nothing goes to a public log.
  # cosign 3 stores the signature as an OCI referrer, which a mirror copies.
  cosign sign --key env://COSIGN_KEY --signing-config "$here/signing-config.json" \
    "${annotations[@]}" --yes "$repository@$digest"
}

[[ ${1:-} == sign && $# == 4 || ${1:-} == verify && $# == 3 ]] || { sed -n '4,5s/^#	//p' "$0" >&2; exit 2; }
command=$1 module=$2 version=$3 digest=${4:-}
[[ $module =~ ^packages\.holos\.run/[a-z0-9]+(-[a-z0-9]+)*$ ]] || die "$module is not a module path such as packages.holos.run/coredns"
[[ $version =~ ^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]] || die "$version is not a version such as v0.1.0"
[[ $command == verify || $digest =~ ^sha256:[0-9a-f]{64}$ ]] || die "$digest is not a digest such as sha256:..."

repository=$registry/$module
annotations=(-a "module=$module@${version%%.*}" -a "version=$version")
[[ $command == verify ]] || sign
verify ":$version"
