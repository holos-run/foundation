// Package argo_cd_apps has the Applications of Argo CD: one for each layer of a cluster,
// and the Application root, which has the others and itself. A person applies root and the
// AppProject once.
//
// Nothing here deletes what it holds: deleting an Application leaves its objects.
//
// It needs the package argo-cd.
package argo_cd_apps

import "strings"

// #Config has the parameters of the package. The value that a comment names
// applies when nothing sets the parameter.
#Config: {
	// Default: "argo-cd-apps". It names the component, and so the directory that the
	// Application root reads.
	name?: string

	// repoURL is the Git repository of the site, such as git@github.com:example/site.git. For
	// a private one, Argo CD needs a Secret with a key, which the site does not commit.
	repoURL!: string
	// Default: "main"
	targetRevision?: string
	// path is the directory in the repository that has one directory for each component.
	// Default: "deploy"
	path?: string

	// applications has the layers, by name. Give the components that a sync has to put in
	// order to one Application, since a sync wave does not reach into another one.
	applications: [=~"^[a-z0-9]([-a-z0-9]*[a-z0-9])?$" & !="root"]: {
		// components has the names of the components, which are their directories.
		components: [_#Name, ..._#Name]
		// prune deletes an object that Git no longer has, unless the object has the sync
		// option Prune=false. Without it, Argo CD shows such an object and leaves it.
		// Default: false
		prune?: bool
		// ignoreDifferences has the fields that Argo CD leaves alone, as in the spec of an
		// Application. A sync does not change them either.
		ignoreDifferences?: [...{kind!: string, ...}]
	}
}

// _#Name has no character that means something in a pattern.
_#Name: =~"^[a-z0-9]([-.a-z0-9]*[a-z0-9])?$"

#Component: {
	_name: [if _config.name != _|_ {_config.name}, "argo-cd-apps"][0]
	_config: _

	let Path = [if _config.path != _|_ {_config.path}, "deploy"][0]
	let Revision = [if _config.targetRevision != _|_ {_config.targetRevision}, "main"][0]
	let Applications = {
		_config.applications
		root: components: [_name]
	}

	_resources: {
		// A project of its own, so that these Applications read this repository alone.
		"argoproj.io/v1alpha1/AppProject": "argocd/platform": {
			apiVersion: "argoproj.io/v1alpha1"
			kind:       "AppProject"
			metadata: {
				name:      "platform"
				namespace: "argocd"
			}
			spec: {
				description: "The layers of the cluster"
				sourceRepos: [_config.repoURL]
				destinations: [{server: _server, namespace: "*"}]
				clusterResourceWhitelist: [{group: "*", kind: "*"}]
			}
		}
		"argoproj.io/v1alpha1/Application": {
			for Name, A in Applications {
				"argocd/\(Name)": {
					apiVersion: "argoproj.io/v1alpha1"
					kind:       "Application"
					// No finalizer, which would delete the objects with the Application.
					metadata: {
						name:      Name
						namespace: "argocd"
					}
					spec: {
						project: "platform"
						destination: server: _server
						source: {
							repoURL:        _config.repoURL
							targetRevision: Revision
							path:           Path
							// One source for all components, so that a sync has one commit.
							directory: {
								recurse: true
								include: "{\(strings.Join([for C in A.components {"\(C)/*"}], ","))}"
							}
						}
						if A.ignoreDifferences != _|_ {ignoreDifferences: A.ignoreDifferences}
						syncPolicy: {
							automated: {
								if A.prune != _|_ if A.prune {prune: true}
								selfHeal: true
							}
							syncOptions: [
								"ServerSideApply=true",
								"RespectIgnoreDifferences=true",
								// Holds also when a person asks to delete the objects with the
								// Application.
								"Delete=false",
							]
							// A sync that is trying again takes a newer commit, so that a fix does
							// not wait for the last try of what it fixes.
							retry: {
								limit:   10
								refresh: true
								backoff: {duration: "10s", factor: 2, maxDuration: "3m"}
							}
						}
					}
				}
			}
		}
	}
}

// _server is the cluster that Argo CD runs on.
_server: "https://kubernetes.default.svc"

// #Example is a config that renders, for the checks of this repository.
#Example: #Config & {
	repoURL: "https://git.example.com/site.git"
	applications: {
		networking: components: ["cilium", "coredns"]
		management: {
			components: ["argo-cd-crds", "argo-cd"]
			prune: true
			ignoreDifferences: [{kind: "Secret", name: "token", jsonPointers: ["/data"]}]
		}
	}
}
