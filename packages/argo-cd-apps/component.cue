package argo_cd_apps

import "packages.holos.run/package:shape"

#Component: {
	shape.#Component
	config: #Config
	parts: {name: _name, #Schema: #Config, resources: _resources}

	_config: config
	_name:   string
	_resources: [string]: [string]: {...}
}

_#ContainerResources: shape.#ContainerResources
