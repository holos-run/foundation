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
	// config has the parameters. The package closes it with its #Config.
	config: {...}

	// annotations go on every object that does not set them itself, such as an
	// Argo CD sync wave.
	annotations: [string]: string

	// annotationsFor, patches and constraints select objects by two keys: the kind and
	// the name. The kind is <apiVersion>/<kind>, such as apps/v1/Deployment or
	// v1/Service. The name is <namespace>/<name>, or <name> for an object that has no
	// namespace. A pattern selects each object that it matches, and may match none. A key
	// that is not a pattern has to select an object, or the render stops.
	//
	// In annotationsFor and patches the kind alone, such as Deployment, selects that kind
	// in every group and version. Such a key stops the render when it fits two objects
	// with one name.

	// annotationsFor go on the objects that they select and win over all others.
	annotationsFor: [string]: [string]: [string]: string

	// constraints are unified with the objects that they select, after the annotations
	// and before the patches. They add fields and check values. They change no value that
	// the package sets: another one stops the render. The kind is always
	// <apiVersion>/<kind>, as in a platform policy. They are for a site alone.
	constraints: [string]: [string]: {...}

	// patches change what no parameter does. They are strategic merge patches. A patch
	// of a container that the package does not have stops the render. A new container
	// needs an image. With a patch, Kustomize writes all objects to one YAML stream, and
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

		// resources has the objects by kind and name, as annotationsFor does. The kind
		// alone is enough. A package that has one kind from two groups needs
		// <apiVersion>/<kind>. A namespaced object has to have its namespace, since the
		// shape cannot know which kinds are namespaced.
		resources: [string]: [string]: {...}

		// Every certificate names an allowed key. The rule is here and not a
		// default, so that a certificate without a key algorithm stops the render
		// too. It is a pattern and not a field, since a field changes the order of the
		// objects. Allow ML-DSA when cert-manager issues it without an alpha gate.
		// _objects has the rule for the other keys.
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

	// _objects has the objects of the package by their full keys, before any setting of
	// the caller. An object that the package has twice, under the full kind and the kind
	// alone, conflicts in at.
	_objects: {
		for Key, Objects in parts.resources for Name, O in Objects {
			let Namespace = *(O.metadata.namespace & string) | ""
			let Full = "\(O.apiVersion)/\(O.kind)"
			let FullName = [if Namespace != "" {"\(Namespace)/\(O.metadata.name)"}, O.metadata.name][0]
			"\(Full) \(FullName)": {
				at: "\(Key) \(Name)"
				resource: (Key): (Name): _
				kind:  Full
				short: O.kind
				name:  FullName
				// The API server has one object for all versions of a group.
				identity: regexp.ReplaceAll("[^/]*$", O.apiVersion, "") + "\(O.kind) \(FullName)"
				// The rule of parts.resources, for every key and version.
				object: [
					if Full =~ #"^cert-manager\.io/[^/]+/Certificate$"# {
						O & {spec: privateKey: {algorithm!: "ECDSA", size!: 384, ...}}
					},
					O,
				][0]
			}
		}
	}

	// _index has the full kinds that a kind and a name select.
	_index: {for O in _objects for Kind in [O.kind, O.short] {(Kind): (O.name): (O.kind): true}}

	// _versions has the full kinds of each object in the cluster.
	_versions: {for O in _objects {(O.identity): (O.kind): true}}

	// _errors has the keys that do not select what they should.
	_errors: [
		for O in _objects if O.at != "\(O.kind) \(O.name)" && O.at != "\(O.short) \(O.name)" {
			"parts.resources: \(O.at) has the object \(O.kind) \(O.name)"
		},
		for O in _objects if len(_versions[O.identity]) > 1 {
			"parts.resources: \(O.name) is one object in \(strings.Join(list.SortStrings([for Kind, _ in _versions[O.identity] {Kind}]), " and "))"
		},
		for Kind, _ in constraints if !strings.Contains(Kind, "/") {
			"constraints: \(Kind) is not <apiVersion>/<kind>, such as apps/v1/Deployment"
		},
		for Field, Settings in {"annotationsFor": annotationsFor, "constraints": constraints, "patches": patches}
		for E in (_#KeyErrors & {settings: Settings, index: _index}).out {"\(Field): \(E)"},
	]

	// _files has the objects by file name, with the settings of the caller.
	_files: {
		for ID, O in _objects {
			let For = (_#Selected & {settings: annotationsFor, object: O}).out
			let Added = {
				For
				for K, V in annotations if For[K] == _|_ && O.object.metadata.annotations[K] == _|_ {(K): V}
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
								for K, V in O.object.metadata.annotations if Added[K] == _|_ {(K): V}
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
				object: (_#Constrained & {object: Annotated, constraint: (_#Selected & {settings: constraints, object: O}).out}).out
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
				json.Marshal(F.patch & {
					apiVersion: F.object.apiVersion
					kind:       F.object.kind
					metadata: {
						name: F.object.metadata.name
						if F.object.metadata.namespace != _|_ {namespace: F.object.metadata.namespace}
					}
					if F.kind =~ #"^cert-manager\.io/[^/]+/Certificate$"# {
						spec?: privateKey?: {algorithm?: "ECDSA", size?: 384, ...}
					}
				}),
			][0]
		},
	]
}

// _#KeyErrors finds the keys of settings that do not select one object. It does not see
// a pattern or an optional field.
_#KeyErrors: {
	settings: [string]: [string]: _
	index: [string]: [string]: [string]: true
	out: [
		for Kind, Names in settings for Name, _ in Names if index[Kind][Name] == _|_ {"the package has no \(Kind) \(Name)"},
		for Kind, _ in settings if index[Kind] == _|_ {"the package has no \(Kind)"},
		for Kind, Names in settings for Name, _ in Names if index[Kind][Name] != _|_ if len(index[Kind][Name]) > 1 {
			"the package has more than one \(Kind) \(Name): use one of \(strings.Join(list.SortStrings([for K, _ in index[Kind][Name] {K}]), ", "))"
		},
	]
}

// _#Selected unifies the settings that select an object of _objects.
_#Selected: {
	settings: [string]: [string]: _
	object: _
	out: {
		for Kind in [object.kind, object.short] {
			// A new field gets what the patterns have for it.
			let Names = {settings, (Kind): _}[Kind]
			{Names, (object.name): _}[object.name]
		}
	}
}

// _#Constrained unifies an object with a constraint. Upstream's annotations and labels
// can be null, which counts as absent when the constraint has them.
_#Constrained: {
	object:     _
	constraint: _
	let Absent = [for K in ["annotations", "labels"] if object.metadata[K] != _|_ if object.metadata[K] == null
		if (constraint & {metadata: (K): null}).metadata[K] == _|_ {K}]
	out: constraint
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
