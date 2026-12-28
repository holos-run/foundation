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

GitHub never shows a secret again. Holos keeps an encrypted backup of the key
offline.

## License

[Apache-2.0](LICENSE). A package that is made from an upstream project keeps
that project's license.
