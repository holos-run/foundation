// Package shape is the shape of a Holos package: what a site can set on a package, and
// the tasks that write its files. A package imports it as
// "packages.holos.run/package:shape", since package is a keyword in CUE.
package shape

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"list"
	"regexp"
	"strings"
)

// #Component is the package as a function: config goes in, and taskSet comes
// out. It writes one file for each object, named by its keys, such as
// apps_v1_Deployment_kube-system_coredns.yaml. A package embeds it in a #Component of
// its own:
//
//	#Component: {
//		shape.#Component
//		config: #Config
//		parts: {name: "coredns", #Schema: #Config, resources: {...}}
//	}
#Component: {
	// The fields apply in this order: config, constraints, annotations, patches, the
	// caller's tasks, and last the policy that a site adds to the final TaskSet.

	// config has the parameters. The package closes it with its #Config.
	config: {...}

	// annotations go on every object that has no value for them, from the package or from
	// constraints. An Argo CD sync wave is one.
	annotations: [string]: string

	// constraints and patches select objects by two keys: the kind and the name. The kind
	// is <apiVersion>/<kind>, such as apps/v1/Deployment or v1/Service, as in a
	// policy. The name is <namespace>/<name>, or <name> for an object that has no
	// namespace. A pattern selects each object that it matches, and may match none. A key
	// that is not a pattern has to select an object, or the render stops.

	// constraints are unified with the objects that they select, before the patches. So a
	// patch can undo what they check, and a policy has the last word. They add fields and
	// check values. They change no value that the package sets: another one stops the
	// render. They are for a site, and a meta-package sets them only as defaults, such as
	// string | *"-10".
	constraints: [string]: [string]: {...}

	// patches change what no parameter does. They are strategic merge patches. A patch
	// of a container that the package does not have stops the render. A new container
	// needs an image. With a patch, Kustomize writes all objects to one YAML stream, and
	// holos kubectl-slice splits it into the same files again. That needs the
	// buildContext.
	patches: [string]: [string]: {...}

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
			for File, F in _files if len(_patches) == 0 || !(_#LeftOut & {object: F.object, patch: F.patch}).out {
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

		// resources has the objects by the two keys of constraints. A namespaced object
		// has to have its namespace, since the shape cannot know which kinds are
		// namespaced.
		resources: [string]: [string]: {...}
	}

	taskSet: {
		kind:       "TaskSet"
		apiVersion: "v1beta1"
		metadata: name: parts.name
		// spec is open so that a site can add its policy to the final TaskSet, as
		// holos: spec: policy: _policy. Don't declare a field for it here: CUE then marks the
		// policy as closed by a definition, and holos evaluates each component twice.
		spec: {...}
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
							input:  "customized.yaml"
							output: _intermediate
							args: ["--template=" + _fileName, for A in sliceArgs {A}]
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

	// _fileName is the template of kubectl-slice for the names in _files.
	_fileName: #"{{.apiVersion | replace "/" "_"}}_{{.kind}}_{{with .metadata.namespace}}{{.}}_{{end}}{{.metadata.name}}.yaml"#

	// _objects has the objects of the package by their keys, before any setting of the
	// caller.
	_objects: {
		for Key, Objects in parts.resources for Name, O in Objects {
			let Namespace = *(O.metadata.namespace & string) | ""
			let Full = "\(O.apiVersion)/\(O.kind)"
			let FullName = [if Namespace != "" {"\(Namespace)/\(O.metadata.name)"}, O.metadata.name][0]
			"\(Full) \(FullName)": {
				at: "\(Key) \(Name)"
				resource: (Key): (Name): _
				kind: Full
				name: FullName
				// The API server has one object for all versions of a group.
				identity: regexp.ReplaceAll("[^/]*$", O.apiVersion, "") + "\(O.kind) \(FullName)"
				object: O & (_#Rules & {"kind": Full}).object
			}
		}
	}

	// _index has the names of the objects by their kind.
	_index: {for O in _objects {(O.kind): (O.name): true}}

	// _versions has the kinds of each object in the cluster.
	_versions: {for O in _objects {(O.identity): (O.kind): true}}

	// _errors has the keys that do not select what they should.
	_errors: [
		for O in _objects if O.at != "\(O.kind) \(O.name)" {
			"parts.resources: \(O.at) has the object \(O.kind) \(O.name)"
		},
		for O in _objects if len(_versions[O.identity]) > 1 {
			"parts.resources: \(O.name) is one object in \(strings.Join(list.SortStrings([for Kind, _ in _versions[O.identity] {Kind}]), " and "))"
		},
		for Field, Settings in {"constraints": constraints, "patches": patches}
		for E in (_#KeyErrors & {settings: Settings, index: _index}).out {"\(Field): \(E)"},
	]

	// _files has the objects by file name, with the settings of the caller.
	_files: {
		for ID, O in _objects {
			let Constraint = (_#Selected & {settings: constraints, object: O}).out
			let Added = {
				// A constraint that only checks an annotation, such as "1" | "2", has no value
				// to make a string of. CUE sees that in a list, and not in a comparison alone.
				for K, V in annotations if O.object.metadata.annotations[K] == _|_ if [
					if Constraint.metadata.annotations[K] == _|_ {true},
					len([for A in [Constraint.metadata.annotations[K]] if "\(A)" != _|_ {A}]) == 0,
				][0] {(K): V}
			}
			let Annotated = [
				if len(Added) == 0 {O.object},
				// Make the object again, since upstream's annotations can be null.
				{
					for K, V in O.object if K != "metadata" {(K): V}
					metadata: {
						for K, V in O.object.metadata if K != "annotations" {(K): V}
						"annotations": {
							Added
							if O.object.metadata.annotations != _|_ if O.object.metadata.annotations != null {
								for K, V in O.object.metadata.annotations {(K): V}
							}
						}
					}
				},
			][0]
			(strings.Replace("\(O.kind)_\(O.name).yaml", "/", "_", -1)): {
				kind: O.kind
				name: O.name
				// Names such as a-b/c and a/b-c differ only in the hash.
				task: regexp.ReplaceAll("[^a-z0-9]+", strings.ToLower(ID), "-") + "-" +
					strings.SliceRunes(hex.Encode(sha256.Sum256(ID)), 0, 8)
				object: (_#Constrained & {object: Annotated, constraint: Constraint}).out
				resources: {for Kind, Objects in O.resource for Name, _ in Objects {(Kind): (Name): object}}
				patch: (_#Selected & {settings: patches, object: O}).out
			}
		}
	}

	// _dir is the directory of the artifacts. holos evaluates the spec of the
	// taskSet alone, so what has to stop the render is part of every path: a misspelled
	// parameter, and a key that does not select what it should. The parameters come
	// first, since an error in them would show as an object that is not there.
	_dir: [
		if len(json.Marshal(close(parts.#Schema & config))) > 0 for E in _errors {error(E)},
		parts.name,
	][0]

	_patches: [
		if len(_dir) > 0 for F in _files if len(F.patch) > 0 {
			patch: [
				for L in ["initContainers", "containers"]
				for C in (_#Containers & {object: F.patch, list: L}).out if C.image == _|_
				if !list.Contains([for X in (_#Containers & {object: F.object, list: L}).out {X.name}], C.name) {
					error("patches: \(F.kind) \(F.name) has no container \(C.name)")
				},
				json.Marshal(F.patch & (_#Rules & {kind: F.kind}).patch & {
					apiVersion: F.object.apiVersion
					kind:       F.object.kind
					metadata: {
						name: F.object.metadata.name
						if F.object.metadata.namespace != _|_ {namespace: F.object.metadata.namespace}
					}
				}),
			][0]
		},
	]
}

// _#Rules has what an object of a kind has to be, in a package and in a patch.
_#Rules: {
	kind: string
	object: {...}
	patch: {...}

	// Every certificate names an allowed key. An object has to have it, so that one
	// without a key algorithm stops the render too. A patch may leave it out, and may not
	// take it away with $patch. Allow ML-DSA when cert-manager issues it without an alpha gate.
	let Keep = ["a patch cannot take the key away"]
	if kind =~ #"^cert-manager\.io/[^/]+/Certificate$"# {
		object: spec: {privateKey: {algorithm!: "ECDSA", size!: 384, ...}, ...}
		patch: spec?: {
			"$patch"?: Keep
			privateKey?: {"$patch"?: Keep, algorithm?: "ECDSA", size?: 384, ...}
			...
		}
	}
}

// _#KeyErrors finds the keys of settings that do not select an object. It does not see a
// pattern or an optional field.
_#KeyErrors: {
	settings: [string]: [string]: _
	index: [string]: [string]:    true
	out: [
		for Kind, _ in settings if !strings.Contains(Kind, "/") {"\(Kind) is not <apiVersion>/<kind>, such as apps/v1/Deployment"},
		for Kind, Names in settings for Name, _ in Names if index[Kind][Name] == _|_ {"the package has no \(Kind) \(Name)"},
		for Kind, _ in settings if index[Kind] == _|_ {"the package has no \(Kind)"},
	]
}

// _#Selected unifies the settings that select an object of _objects.
_#Selected: {
	settings: [string]: [string]: _
	object: _
	// A new field gets what the patterns have for it.
	let Names = {settings, (object.kind): _}[object.kind]
	out: {Names, (object.name): _}[object.name]
}

// _#Constrained unifies an object with a constraint. Upstream's annotations and labels
// can be null, which counts as absent when the constraint has them.
_#Constrained: {
	object:     _
	constraint: _
	let Absent = [for K in ["annotations", "labels"] if object.metadata[K] != _|_ if object.metadata[K] == null
		if (constraint & {metadata: (K): null}).metadata[K] == _|_ {K}]
	out: constraint
	// The values of an annotation and a label are strings, so 5 stops the render.
	out: metadata: {
		for K in ["annotations", "labels"] if [
			if object.metadata[K] == _|_ {true},
			object.metadata[K] != null || list.Contains(Absent, K),
		][0] {(K)?: [string]: string}
		...
	}
	out: [
		if len(Absent) == 0 {object},
		{
			for K, V in object if K != "metadata" {(K): V}
			metadata: {for K, V in object.metadata if !list.Contains(Absent, K) {(K): V}}
		},
	][0]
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
