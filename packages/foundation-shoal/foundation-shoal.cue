// Package foundation_shoal is the networking layer of the cluster Shoal: Cilium and
// Istio, with one of each component that both of them need. cue.mod/module.cue has
// the versions that were tested together.
package foundation_shoal

import (
	"packages.holos.run/network-cilium:network_cilium"
	"packages.holos.run/network-istio:network_istio"
)

// #Config has the components of both packages. CUE merges the ones that have the
// same name, and stops the render when their settings conflict.
#Config: {
	network_cilium.#Config
	network_istio.#Config
}

// #MetaPackage is the package as a function: config goes in, and taskSets comes
// out, with the TaskSet of each component by its name.
#MetaPackage: {
	config: #Config
	config: components: [string]: "buildContext": buildContext

	// buildContext is what holos gives to a component in the tag
	// holos_build_context. Only a component that sets slice needs it.
	buildContext: {...}

	taskSets: {for Name, C in config.components {(Name): C.taskSet}}
}

// #Example is a config that renders, for the checks of this repository.
#Example: #Config & {components: cilium: config: values: k8sServiceHost: "api.example.com"}
