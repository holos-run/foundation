@extern(embed)

// Package crds has the types of Agent Substrate, so that a site can deploy them first. upstream.sh, in
// the directory above, takes the files from the version that the package runs.
package crds

// #Config has the parameters of the package. The value that a comment names applies when
// nothing sets the parameter.
#Config: {
	// Default: "agent-substrate-crds". It names the component, and none of the objects.
	name?: string
}

#Component: {
	_name: [if _config.name != _|_ {_config.name}, "agent-substrate-crds"][0]
	_config: _
	_resources: "apiextensions.k8s.io/v1/CustomResourceDefinition": {
		"sandboxconfigs.ate.dev": _ @embed(file="sandboxconfigs.ate.dev.yaml")
		"workerpools.ate.dev":    _ @embed(file="workerpools.ate.dev.yaml")
	}
}
