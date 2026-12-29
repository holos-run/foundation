// This is convert/component.cue with another package name. A test compares the two.

package argo_cd_apps

import (
	"encoding/json"
	"list"
	"regexp"
	"strings"
)

// #Component is the package as a function: config goes in, and taskSet comes
// out. It writes one file for each object, named as kubectl-slice names it, such
// as deployment-coredns.yaml.
#Component: {
	config: #Config

	// annotations go on every object that does not set them itself, such as an
	// Argo CD sync wave.
	annotations: [string]: string

	// annotationsFor go on one object and win over all others. They are by kind
	// and then by name, or by namespace/name for an object that has a namespace.
	// An object that the package does not have stops the render.
	annotationsFor: [string]: [string]: [string]: string

	// patches change what no parameter does. They are strategic merge patches,
	// by kind and name as in annotationsFor. A patch of an object or a container
	// that the package does not have stops the render. A new container needs an
	// image. With a patch, Kustomize writes all objects to one file,
	// resources.yaml.
	patches: [string]: [string]: {...}
	patches: Certificate?: [string]: spec?: {
		privateKey?: {
			algorithm?: "ECDSA"
			size?:      384
			...
		}
		...
	}

	// slice splits what Kustomize wrote into one file for each object again. It
	// does nothing without patches, and it needs the buildContext.
	slice: bool | *false

	// buildContext is what holos gives to a component in the tag
	// holos_build_context.
	buildContext: {
		tempDir!:        string
		holosExecutable: string | *"holos"
		...
	}

	taskSet: {
		kind:       "TaskSet"
		apiVersion: "v1beta1"
		metadata: name: _name
		spec: tasks: {
			for File, F in _files {
				"resource-\(F.task)": {
					kind:      "Resources"
					output:    "resources/\(File)"
					resources: F.resources
				}
				if len(_patches) == 0 {
					"artifact-\(F.task)": {
						kind: "Artifact"
						inputs: ["resources/\(File)"]
						artifact: path: _dir + "/\(File)"
					}
				}
			}
			if len(_patches) > 0 {
				let Resources = [for File, _ in _files {"resources/\(File)"}]
				customize: {
					kind:   "Kustomize"
					inputs: Resources
					output: "customized.yaml"
					kustomize: kustomization: {
						resources: Resources
						"patches": _patches
					}
				}
				if !slice {
					artifact: {
						kind: "Artifact"
						inputs: ["customized.yaml"]
						artifact: path: _dir + "/resources.yaml"
					}
				}
				if slice {
					"slice": {
						kind: "Command"
						inputs: ["customized.yaml"]
						output: "sliced"
						command: args: [
							buildContext.holosExecutable, "kubectl-slice", "--quiet",
							"-f", buildContext.tempDir + "/customized.yaml",
							"-o", buildContext.tempDir + "/sliced",
						]
					}
					artifact: {
						kind: "Artifact"
						inputs: ["sliced"]
						artifact: path: _dir
					}
				}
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

	// _files has the objects by file name. Two objects that need the same name
	// conflict in id, and two that need the same task conflict in its output.
	_files: {
		for Kind, Objects in _resources for Name, O in Objects {
			let ID = "\(strings.ToLower(Kind))-\(O.metadata.name)"
			let For = [if annotationsFor[Kind][Name] != _|_ {annotationsFor[Kind][Name]}, {}][0]
			let Added = {
				For
				for K, V in annotations if For[K] == _|_ && O.metadata.annotations[K] == _|_ {(K): V}
			}
			"\(ID).yaml": {
				id:   "\(Kind) \(Name)"
				task: regexp.ReplaceAll("[^a-z0-9]+", strings.ToLower(ID), "-")
				resources: (Kind): (Name): [
					if len(Added) == 0 {O},
					// Make the object again, since upstream's annotations can be null.
					{
						for K, V in O if K != "metadata" {(K): V}
						metadata: {
							for K, V in O.metadata if K != "annotations" {(K): V}
							"annotations": {
								Added
								if O.metadata.annotations != _|_ if O.metadata.annotations != null {
									for K, V in O.metadata.annotations if Added[K] == _|_ {(K): V}
								}
							}
						}
					},
				][0]
			}
		}
	}

	// _dir is the directory of the artifacts. holos evaluates the spec of the
	// taskSet alone, so what has to stop the render is part of every path:
	// a misspelled parameter, and annotations for an object that is not there.
	_dir: [
		for Kind, Objects in annotationsFor for Name, _ in Objects if _resources[Kind][Name] == _|_ {
			error("annotationsFor: the package has no \(Kind) \(Name)")
		},
		if len(json.Marshal(close(#Config & config))) > 0 {_name},
	][0]

	_patches: [
		for Kind, Objects in patches for Name, P in Objects {
			let O = _resources[Kind][Name]
			patch: [
				if O == _|_ {error("patches: the package has no \(Kind) \(Name)")},
				for L in ["initContainers", "containers"]
				for C in (_#Containers & {object: P, list: L}).out if C.image == _|_
				if !list.Contains([for X in (_#Containers & {object: O, list: L}).out {X.name}], C.name) {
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

// _#Containers has the containers, or the init containers, of a workload.
_#Containers: {
	object: _
	list:   string
	out: [
		if object.spec.template.spec[list] != _|_ for C in object.spec.template.spec[list] {C},
		if object.spec.jobTemplate.spec.template.spec[list] != _|_ for C in object.spec.jobTemplate.spec.template.spec[list] {C},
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
			if len(Quantities) > 0 || upstream[K] != _|_ {(K): Quantities}
		}
	}
}
