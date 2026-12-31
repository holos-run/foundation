package agent_substrate

// _version is the build of the commit in upstream.sh: version 1.1.0 of Agent Substrate, with the
// changes of https://github.com/holos-run/substrate.
_version: "v0.0.0-holos.20261229.682b19f"

// _digests has the images of that build by name.
_digests: {
	"ate-idp-server":     "sha256:41a8558b9d1ce635260d76280900f266c2d72f97ae24c363fdcb03a7bdd999ae"
	"ateapi":             "sha256:93858001bf4ece01e3d9995d0f1387906d2973d6e81a1f9c04bb2372ff6716cf"
	"atecontroller":      "sha256:4ce1d39c40bed098b991cbd39baaedb79d489b4f84d88f137bf104b0e6e4287d"
	"atelet":             "sha256:0007c5987263dcdfa1f07c925122c23e59242424e11dd00eb3f8bd2b38bb52e3"
	"atenet":             "sha256:587dd52db6f384789294aea59ca45be0f0b3806d5b25c3edce3d8753759d1d1c"
	"ateworker-gvisor":   "sha256:d3006960ff4f82440aa45634ff64bb87ba37bc5fc287290a3bea20489da4a259"
	"envoy-dataplane":    "sha256:87574cbdbf23caf52f1a3350784001175f37dd83364a93da86caff3cad841698"
	"objectstore-plugin": "sha256:1b6658324e802a4e0be6f0ac8c57953fd04ad37a3670277e397507791ecba3b6"
	"podcertcontroller":  "sha256:bffd1b9503906a9a8df9ec814fde287489cd08214a1735bc646f3cb148f0f662"
}

_images: {for Name, Digest in _digests {(Name): "ghcr.io/holos-run/substrate/\(Name):\(_version)@\(Digest)"}}

// _placeholders are what the manifests of upstream have in place of an image.
_placeholders: {
	"${ENVOY_DATAPLANE_IMAGE}": _images["envoy-dataplane"]
	for Name, Image in _images {"ko://go.ate.dev/substrate/cmd/\(Name)": Image}
}
