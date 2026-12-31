@extern(embed)

// Package crds has the types of the Holos authenticator, so that a site can deploy them first. The
// files are those of config/crd in holos-run/authenticator at the version that the package runs.
package crds

// #Config has the parameters of the package. The value that a comment names applies when
// nothing sets the parameter.
#Config: {
	// Default: "holos-authenticator-crds". It names the component, and none of the objects.
	name?: string
}

#Component: {
	_name: [if _config.name != _|_ {_config.name}, "holos-authenticator-crds"][0]
	_config: _
	_resources: "apiextensions.k8s.io/v1/CustomResourceDefinition": {
		"backends.authenticator.holos.run":    _ @embed(file="backends.authenticator.holos.run.yaml")
		"groupgrants.authenticator.holos.run": _ @embed(file="groupgrants.authenticator.holos.run.yaml")
	}
}
