# The Holos foundation

The open source foundation of [Holos](https://holos.run), as signed CUE module
packages, and the converter that makes a package from an upstream Helm chart or
manifest.

Nothing is released yet.

## Packages

A package is a CUE module named `packages.holos.run/<package>`. The modules are
on Quay.io, and one line tells CUE where:

```shell
export CUE_REGISTRY=packages.holos.run=quay.io/holos-run
```

`packages.holos.run` is only a name in the modules. It has no DNS record.

## Releases

A tag `<package>/vX.Y.Z` on `main` releases one package, such as
`cilium/v0.2.0`. Only the maintainer can make a tag, and nobody can move or
delete one.

Holos signs each release with a key of its own, and that key signs no commercial
software. The public key is
[`signing-keys/holos-foundation.pub`](signing-keys/holos-foundation.pub). Get it
from [holos.run](https://holos.run/security/#foundation-packages), and compare
its SHA-256:

```text
b7556864d2726c452ed5943828d5d5b959b92cb71efbd03f85d514cfc009fba7
```

### The environment `release`

The key and the login of the registry are secrets of the GitHub environment
`release`, which only a tag `<package>/v*` can use. They are not repository
secrets, since a workflow on any branch could read those.

| Secret | What it is |
| --- | --- |
| `FOUNDATION_COSIGN_KEY` | the private key, encrypted with its password |
| `FOUNDATION_COSIGN_PASSWORD` | the password of the key |
| `QUAY_USERNAME` | the name of the Quay.io robot account that only releases use |
| `QUAY_TOKEN` | the token of the robot account |

### Restore the signing key

GitHub never shows a secret again, so the maintainer keeps a backup in Apple
Passwords: the entry `Holos Foundation cosign.key` of the group `holos.run`. It
is the base64 text of an archive with the private key, its password and the
public key, encrypted to the maintainer's GPG key, whose own entry there is
`claude.lan GPG KEY A51E85C2B50A1AA2`. The backup cannot be opened without that
key and its passphrase.

Restore on a Linux machine with GnuPG, cosign 3 and `gh`, from the root of this
repository. This prints the GPG key when the machine has it. When it does not,
import it from its entry with `gpg --import` first:

```shell
gpg --list-secret-keys A51E85C2B50A1AA2
```

After `cat`, paste the text of the entry, then press Enter and Ctrl-D:

```shell
D=$(mktemp -d /dev/shm/restore.XXXXXX)
cat > "$D/entry"
```

Unpack the archive, and compare the key with the public half:

```shell
base64 --decode "$D/entry" | gpg --decrypt | tar -C "$D" -x
COSIGN_PASSWORD="$(cat "$D/password")" cosign public-key --key "$D/cosign.key" | cmp - signing-keys/holos-foundation.pub && echo "the key is the right one"
```

Only when it says that the key is the right one, set the two secrets:

```shell
gh secret set FOUNDATION_COSIGN_KEY --env release < "$D/cosign.key"
gh secret set FOUNDATION_COSIGN_PASSWORD --env release < "$D/password"
```

Delete the files in every case:

```shell
rm -rf "$D"
```

## License

[Apache-2.0](LICENSE). A package that is made from an upstream project keeps
that project's license.
