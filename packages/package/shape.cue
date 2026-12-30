// Package shape is the shape of a Holos package: what a site can set on a package, and
// the tasks that write its files. A package imports it as
// "packages.holos.run/package:shape", since package is a keyword in CUE.
package shape

import (
	"encoding/json"
	"list"
	"regexp"
	"strings"
)

// #Component is the package as a function: config goes in, and taskSet comes
// out. It writes one file for each object, named as kubectl-slice names it, such
// as deployment-coredns.yaml. A package embeds it in a #Component of its own:
//
//	#Component: {
//		shape.#Component
//		config: #Config
//		parts: {name: "coredns", #Schema: #Config, resources: {...}}
//	}
#Component: {
	// config has the parameters. The package closes it with its #Config.
	config: {...}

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
	// image. With a patch, Kustomize writes all objects to one YAML stream, and
	// holos kubectl-slice splits it into the same files again. That needs the
	// buildContext.
	patches: [string]: [string]: {...}
	patches: Certificate?: [string]: spec?: {
		privateKey?: {
			algorithm?: "ECDSA"
			size?:      384
			...
		}
		...
	}

	// noSlice leaves what Kustomize wrote in one file, resources.yaml. It does
	// nothing without patches.
	noSlice: bool | *false

	// sliceArgs are more arguments for kubectl-slice. They do nothing without
	// patches, or with noSlice. They are part of a command that runs on the computer
	// that renders, so trust them as you trust a command, and put nothing in them that
	// comes from outside the site. Every file in artifacts still has to be written, so
	// only a caller that produces the artifacts can change the file names here.
	sliceArgs: [...string]

	// artifactProducer says who fills the artifacts. With "Package" each one is its
	// intermediate file. With "Caller" the package still applies the patches and
	// slices, and stops at the intermediate files. Then the caller adds tasks of its
	// own to taskSet.spec.tasks, and gives inputs to the task of each artifact. An
	// artifact without inputs stops the render. Nothing checks what the caller writes.
	// The shape never names a task caller-, so a caller's names start with that.
	artifactProducer: *"Package" | "Caller"

	// artifacts has each file that the component writes, by its path. The package fills
	// it, and a caller only reads it. task is the name of the Artifact task that writes
	// the file. intermediate is the path of the file before the caller's steps, which is
	// the path of the artifact with intermediate/ in front. A caller that gives the files
	// other names with sliceArgs reads the directory instead.
	artifacts: {
		if len(_patches) > 0 && noSlice {
			(_dir + "/resources.yaml"): {
				task:         "artifact"
				intermediate: _intermediate + "/resources.yaml"
			}
		}
		if len(_patches) == 0 || !noSlice {
			for File, F in _files if len(_patches) == 0 || !(_#LeftOut & {object: F.resources[F.kind][F.name], patch: *patches[F.kind][F.name] | {}}).out {
				(_dir + "/\(File)"): {
					task:         "artifact-\(F.task)"
					intermediate: _intermediate + "/\(File)"
				}
			}
		}
	}

	// buildContext is what holos gives to a component in the tag
	// holos_build_context. Only a component with patches needs it.
	buildContext: _#BuildContext

	// parts is what the package gives to the shape. It is for the package and never
	// for a site. It is visible only because CUE keeps a hidden field inside its
	// module.
	parts: {
		// name is the name of the taskSet and the directory of the files. It is not
		// always the name of the component in a site.
		name: string

		// #Schema is the package's #Config. It is a definition, since a required
		// parameter has no value here, and a regular field without one makes the whole
		// component incomplete for cue vet -c and cue export.
		#Schema: {...}

		// resources has the objects, by kind and then by name, or by namespace/name
		// for an object that has a namespace.
		resources: [string]: [string]: {...}

		// Every certificate names an allowed key. The rule is here and not a
		// default, so that a certificate without a key algorithm stops the render
		// too. It is a pattern and not a field, since a field changes the order of the
		// objects. Allow ML-DSA when cert-manager issues it without an alpha gate.
		resources: ["Certificate"]: [string]: spec: privateKey: {
			algorithm!: "ECDSA"
			size!:      384
			...
		}
	}

	taskSet: {
		kind:       "TaskSet"
		apiVersion: "v1beta1"
		metadata: name: parts.name
		spec: tasks: {
			// Only a caller that produces the artifacts may add tasks.
			if artifactProducer == "Caller" {...}

			for Path, A in artifacts {
				(A.task): {
					kind: "Artifact"
					if artifactProducer == "Package" {inputs: [A.intermediate]}
					if artifactProducer == "Caller" {inputs!: [string]}
					artifact: path: Path
				}
			}

			// Without patches the objects are the intermediate files already.
			let Objects = [if len(_patches) > 0 {"resources"}, _intermediate][0]
			for File, F in _files {
				"resource-\(F.task)": {
					kind:      "Resources"
					output:    Objects + "/\(File)"
					resources: F.resources
				}
			}
			if len(_patches) > 0 {
				let Resources = [for File, _ in _files {"resources/\(File)"}]
				customize: {
					kind:   "Kustomize"
					inputs: Resources
					output: [if noSlice {_intermediate + "/resources.yaml"}, "customized.yaml"][0]
					kustomize: kustomization: {
						resources: Resources
						"patches": _patches
					}
				}
				if !noSlice {
					// The error for a missing buildContext is a required field and not
					// error(), since holos first loads the whole site without its tags. A
					// site that gives the buildContext lacks it there too.
					"slice": [
						if artifactProducer == "Package" for A in sliceArgs if A =~ _pathFlag {
							error("sliceArgs: \(A) can change where the files go, which needs artifactProducer: \"Caller\"")
						},
						if buildContext.tempDir == _|_ {"patches need buildContext, or noSlice: true"!: _},
						(#KubectlSlice & {
							input:          "customized.yaml"
							output:         _intermediate
							args:           sliceArgs
							"buildContext": buildContext
						}).task,
					][0]
				}
			}
		}
	}

	// _intermediate is the directory of the intermediate files.
	_intermediate: "intermediate/" + _dir

	// _pathFlag is a flag of kubectl-slice that changes the files it reads or writes. A
	// template of the file names, an output directory or a config file can lead out of the
	// directory of the render, and -- makes the flags after it no flags. The short forms
	// can follow others in one argument, such as -qt.
	_pathFlag: "^(--(template|config|input-file|input-folder|output-dir)(=|$)|--$|-[hqrsv]*[cdfot])"

	// _files has the objects by file name. Two objects that need the same name
	// conflict in id, and two that need the same task conflict in its output.
	_files: {
		for Kind, Objects in parts.resources for Name, O in Objects {
			let ID = "\(strings.ToLower(Kind))-\(O.metadata.name)"
			let For = [if annotationsFor[Kind][Name] != _|_ {annotationsFor[Kind][Name]}, {}][0]
			let Added = {
				For
				for K, V in annotations if For[K] == _|_ && O.metadata.annotations[K] == _|_ {(K): V}
			}
			"\(ID).yaml": {
				id:   "\(Kind) \(Name)"
				kind: Kind
				name: Name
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
		for Kind, Objects in annotationsFor for Name, _ in Objects if parts.resources[Kind][Name] == _|_ {
			error("annotationsFor: the package has no \(Kind) \(Name)")
		},
		if len(json.Marshal(close(parts.#Schema & config))) > 0 {parts.name},
	][0]

	// _patches waits for _dir, since an error in config would show here as an object
	// that is not there.
	_patches: [
		if len(_dir) > 0 for Kind, Objects in patches for Name, P in Objects {
			let O = parts.resources[Kind][Name]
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

// _#BuildContext is what holos gives to a component in the tag holos_build_context.
_#BuildContext: {
	tempDir!:        string
	holosExecutable: string | *"holos"
	...
}

// #KubectlSlice is the task that splits the YAML stream input into one file for each
// object, in the directory output. A caller can use it in a pipeline of its own.
#KubectlSlice: {
	input:  string
	output: string | *"sliced"

	// args are more arguments for kubectl-slice.
	args: [...string]

	buildContext: _#BuildContext

	task: {
		kind: "Command"
		inputs: [input]
		"output": output
		command: "args": [
			buildContext.holosExecutable, "kubectl-slice", "--quiet",
			for A in args {A},
			"-f", buildContext.tempDir + "/" + input,
			"-o", buildContext.tempDir + "/" + output,
		]
	}
}

// _#LeftOut says if Kustomize leaves an object out: a patch deletes it, or it or its patch
// has the annotation of Kustomize for an object that is not for the cluster.
_#LeftOut: {
	object: _
	patch:  _
	out: list.Contains([
		(*patch["$patch"] | "") == "delete",
		for O in [object, patch]
		let Local = O.metadata.annotations["config.kubernetes.io/local-config"]
		if Local != _|_ {Local != null && Local != "false"},
	], true)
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

// #ContainerResources has the requests and limits of a container: what config
// sets, and upstream's value where it sets none. A null leaves one out.
#ContainerResources: {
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
