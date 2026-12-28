package component

import (
	"encoding/json"
	"list"
)

// #Component is the package as a function: config goes in, and taskSet comes
// out.
#Component: {
	config: #Config

	// annotations go on every object that does not set them itself, such as an
	// Argo CD sync wave.
	annotations: [string]: string

	// patches change what no parameter does. They are strategic merge patches,
	// by kind and then by name, or by namespace/name for an object that has a
	// namespace. A patch of an object or a container that the package does not
	// have stops the render. A new container needs an image.
	patches: [string]: [string]: {...}
	patches: Certificate?: [string]: spec?: privateKey?: {
		algorithm?: "ECDSA"
		size?:      384
		...
	}

	taskSet: {
		kind:       "TaskSet"
		apiVersion: "v1beta1"
		metadata: name: _name
		spec: tasks: {
			resources: {
				kind:      "Resources"
				output:    "resources.yaml"
				resources: _resources
			}
			if _customized {
				customize: {
					kind: "Kustomize"
					inputs: ["resources.yaml"]
					output: "customized.yaml"
					kustomize: kustomization: {
						resources: ["resources.yaml"]
						patches: _patches
					}
				}
			}
			artifact: {
				kind: "Artifact"
				inputs: [[if _customized {"customized.yaml"}, "resources.yaml"][0]]
				// holos evaluates the spec alone, so use all of config here.
				// Otherwise a misspelled parameter would pass.
				artifact: path: [if len(json.Marshal(close(#Config & config))) > 0 {"\(_name)/resources.yaml"}][0]
			}
		}
	}

	_config: config
	_name:   string
	_resources: [string]: [string]: {...}

	// Every certificate names an allowed key. The rule is here and not a
	// default, so that a certificate without a key algorithm stops the render
	// too. Allow ML-DSA when cert-manager issues it without an alpha gate.
	_resources: Certificate?: [string]: spec: privateKey: {
		algorithm!: "ECDSA"
		size!:      384
		...
	}

	_customized: len(annotations)+len(patches) > 0
	_patches: [
		for Kind, Objects in _resources for O in Objects
		for K, V in annotations if O.metadata.annotations[K] == _|_ {
			patch: json.Marshal({
				apiVersion: O.apiVersion
				kind:       Kind
				metadata: {
					name: O.metadata.name
					if O.metadata.namespace != _|_ {namespace: O.metadata.namespace}
					annotations: (K): V
				}
			})
		},
		for Kind, Objects in patches for Name, P in Objects {
			let O = _resources[Kind][Name]
			patch: [
				if O == _|_ {error("patches: the package has no \(Kind) \(Name)")},
				if P.spec.template.spec != _|_
				for L in ["initContainers", "containers"] if P.spec.template.spec[L] != _|_
				for C in P.spec.template.spec[L] if C.image == _|_
				if !list.Contains([if O.spec.template.spec[L] != _|_ for X in O.spec.template.spec[L] {X.name}], C.name) {
					error("patches: \(Kind) \(Name) has no container \(C.name)")
				},
				json.Marshal(P & {
					apiVersion: O.apiVersion
					kind:       Kind
					metadata: {
						name: O.metadata.name
						if O.metadata.namespace != _|_ {namespace: O.metadata.namespace}
					}
				}),
			][0]
		},
	]
}

// _#ContainerResources has the requests and limits of a container: what config
// sets, and upstream's value where it sets none. A null leaves one out.
_#ContainerResources: {
	config: {
		requests: [string]: string | number | null
		limits: [string]:   string | number | null
		...
	}
	upstream: [string]: _
	out: {
		for K, V in upstream if K != "requests" && K != "limits" {(K): V}
		for K in ["requests", "limits"] {
			let Upstream = [if upstream[K] != _|_ {upstream[K]}, {}][0]
			let Quantities = {
				for Name, Q in config[K] if Q != null {(Name): Q}
				for Name, Q in Upstream if config[K][Name] == _|_ {(Name): Q}
			}
			if len(Quantities) > 0 {(K): Quantities}
		}
	}
}
