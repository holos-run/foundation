#!/bin/bash
# Brings the realm to what Git says. It runs each time Argo CD syncs, and changes nothing the second
# time. It reads the files of the ConfigMap keycloak-realm.
set -euo pipefail

kcadm() {
	/opt/keycloak/bin/kcadm.sh "$@" --config /tmp/kcadm.config
}

# ids <type> <query>... prints the ID of what the query finds, or nothing.
ids() {
	kcadm get "$1" -r "$REALM" --fields id --format csv --noquotes "${@:2}"
}

# The secret of the client comes from the environment. The server can still start, or wait for its database.
until kcadm config credentials --server "$SERVER" --realm master --client "$CLIENT_ID"; do
	sleep 5
done

# A new realm is off until the end, so that nobody reaches it before it is protected.
realms=$(kcadm get realms --fields realm --format csv --noquotes)
if ! grep -qxF "$REALM" <<<"$realms"; then
	kcadm create realms -s realm="$REALM" -s enabled=false
fi

# Every realm has this client, and it takes the password of a person for a token.
kcadm update "clients/$(ids clients -q clientId=admin-cli)" -r "$REALM" -s directAccessGrantsEnabled=false

# scope prints the ID of a client scope, or nothing. The server can't search them by name.
scope() {
	kcadm get client-scopes -r "$REALM" --fields id,name --format csv --noquotes | sed -n "s/,$1\$//p"
}

# Each token has the groups of the person in the claim groups. Clients take the default scopes of the
# realm when they are made.
if [[ -z $(scope groups) ]]; then
	kcadm create client-scopes -r "$REALM" -f groups-scope.json
fi
# The server refuses to add a default a second time.
if ! kcadm get default-default-client-scopes -r "$REALM" --fields name --format csv --noquotes | grep -qx groups; then
	kcadm update "default-default-client-scopes/$(scope groups)" -r "$REALM" -b '{}'
fi

kcadm update users/profile -r "$REALM" -f user-profile.json

for file in person.*.json; do
	[[ -e $file ]] || continue
	username=${file#person.}
	username=${username%.json}
	id=$(ids users -q username="$username" -q exact=true)
	if [[ -z $id ]]; then
		kcadm create users -r "$REALM" -f "$file"
		id=$(ids users -q username="$username" -q exact=true)
	else
		kcadm update "users/$id" -r "$REALM" -f "$file"
	fi
	change=remove-roles
	if grep -qxF "$username" admins; then
		change=add-roles
	fi
	kcadm "$change" -r "$REALM" --uid "$id" --cclientid realm-management --rolename realm-admin
done

# The client of the Holos controller. Its roles are for the clients, the groups and the people of the
# realm, and not for the settings of the realm.
if [[ -n ${CONTROLLER_SECRET-} ]]; then
	client() {
		printf '{
			"clientId": "holos-controller",
			"secret": "%s",
			"publicClient": false,
			"standardFlowEnabled": false,
			"directAccessGrantsEnabled": false,
			"serviceAccountsEnabled": true
		}' "$CONTROLLER_SECRET"
	}
	id=$(ids clients -q clientId=holos-controller)
	if [[ -z $id ]]; then
		client | kcadm create clients -r "$REALM" -f -
		id=$(ids clients -q clientId=holos-controller)
	else
		client | kcadm update "clients/$id" -r "$REALM" -f -
	fi
	# Without this scope, the server takes no token for its administration.
	kcadm update "clients/$id/default-client-scopes/$(scope kc-admin-api)" -r "$REALM" -b '{}'
	kcadm add-roles -r "$REALM" --uusername service-account-holos-controller --cclientid realm-management \
		--rolename manage-clients --rolename query-clients --rolename manage-users --rolename query-groups
fi

# This turns a new realm on.
kcadm update "realms/$REALM" -f realm.json

if [[ -n ${CONTROLLER_SECRET-} ]]; then
	# Only these mappers can the controller give to a client. Without the list, it can give none.
	mappers=oidc-usermodel-client-role-mapper,oidc-audience-mapper,oidc-usermodel-attribute-mapper
	kcadm update "realms/$REALM" -s "attributes.allowedProtocolMapperTypesForClientAdministrators=$mappers"
fi
echo "The realm $REALM is as Git says."
