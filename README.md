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

### Use a package

A package is a function: `config` goes in, and a Holos `taskSet` comes out.

```cue
import "packages.holos.run/coredns"

components: "coredns": coredns.#Component & {
	config: values: service: clusterIP: "10.96.0.10"
	config: workloads: "Deployment/coredns": {
		replicas: 2
		containers: coredns: limits: memory: "256Mi"
	}
	annotations: "argocd.argoproj.io/sync-wave": "-5"
}
```

- `config` has the parameters, and `#Config` lists them with upstream's values.
  Images, requests, limits, replicas, node selectors and tolerations are there by
  rule, by the names of the workload and the container. A request or limit of
  `null` leaves it out.
- `annotations` go on every object that does not set them itself.
- `patches` are strategic merge patches for what no parameter does, by kind and
  then by `namespace/name`, or by `name` for an object that has no namespace.

A cert-manager `Certificate` must name an ECDSA P-384 key. Any other algorithm, or
none, stops the render.

## Convert an upstream chart or manifest

`holospkg` makes a package from its `packages/<package>/package.yaml`, the only
file of a package that a person writes. It names the upstream URL, version and
digest, the Helm values that fix the shape, and the chart values that stay open as
parameters. [`convert/spec.go`](convert/spec.go) describes every field, and
[`packages/coredns/package.yaml`](packages/coredns/package.yaml) is an example.

```shell
go run ./cmd/holospkg convert -package packages/coredns -version 1.48.2 -sha256 7543caa3d30ef91660bf4373384ef657e09fdb42133d4163b0792613c808a464
```

Without a digest for a new version, it refuses and prints the one that it found.
It writes the package only when the package gives the same objects as upstream. It
also refuses:

- a chart that makes a key while it renders, or a `Secret` with content, since
  every customer would get the same one
- a parameter that changes something that the package can't follow, such as the
  number of objects

The converter sees only what the chart does with one probe value. So don't make a
parameter of a chart value that a template compares with something, such as a
`Service` type. Fix it in the values instead.

It renders charts with the Helm library in `go.mod`, so nothing else has to be
installed. It leaves Helm hooks out, and names them in the pull request.

```shell
go run ./cmd/holospkg check -all
```

`check` converts each package again and refuses a generated file that someone
edited. Every pull request runs it.

### On GitHub

The workflow [`convert`](.github/workflows/convert.yml) runs the same command and
opens a pull request. For a new version, start it on `main`:

```shell
gh workflow run convert.yml -f package=coredns -f version=1.48.2 -f sha256=7543caa3d30ef91660bf4373384ef657e09fdb42133d4163b0792613c808a464
```

For a new package, push a branch that has only its `package.yaml`, and start the
workflow there with `--ref <branch>`. The pull request has both commits.

GitHub holds the checks of such a pull request until someone with write access
approves them. The branch `convert/<package>-<version>` must not exist yet.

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
