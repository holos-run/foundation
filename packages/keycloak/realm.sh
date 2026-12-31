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

# This turns a new realm on.
kcadm update "realms/$REALM" -f realm.json
echo "The realm $REALM is as Git says."
