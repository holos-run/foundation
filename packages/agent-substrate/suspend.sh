#!/bin/sh
# Puts every actor to sleep that is awake, again and again, until somebody stops it. The file $done is there
# while each actor sleeps and the bucket has all of it. The Deployment ate-suspender runs this.
set -eu
done=/tmp/asleep

call() {
	TOKEN=$(cat /run/ate/token) grpcurl -cacert /run/ate/ca.crt -connect-timeout 5 -max-time "$1" -expand-headers \
		-H 'authorization: Bearer ${TOKEN}' -d "$3" api.ate-system.svc:443 "substrate.ateapi.v1.Control/$2"
}

# suspend <atespace> <name> returns when the bucket has the actor.
if [ "${1:-}" = suspend ]; then
	echo "$2/$3: suspend"
	call 300 SuspendActor "{\"actor\": {\"atespace\": \"$2\", \"name\": \"$3\"}, \"options\": {\"mode\": \"DURABILITY_MODE_SYNCHRONOUS\"}}" >/dev/null ||
		echo "$2/$3: not suspended, and it tries again"
	exit 0
fi

# list prints the state, the atespace and the name of each actor that does not sleep in the bucket. One
# that crashed has no more than the bucket has already.
list() {
	page=
	while :; do
		call 30 ListActors "{\"options\": {\"pageSize\": 1000, \"pageToken\": \"$page\"}}" >/tmp/page || return
		/jq/jq --raw-output '
			.actors[]? | .status.state as $state
			| (.status.snapshots // [] | last | .durableSnapshot.state // "SNAPSHOT_STORAGE_STATE_COMPLETED") as $saved
			| select($state != "ACTOR_STATE_CRASHED" and $state != "ACTOR_STATE_DELETING")
			| select($state != "ACTOR_STATE_SUSPENDED" or $saved != "SNAPSHOT_STORAGE_STATE_COMPLETED")
			| "\($state) \(.metadata.atespace) \(.metadata.name)"' /tmp/page || return
		page=$(/jq/jq --raw-output '.nextPageToken // ""' /tmp/page)
		[ -n "$page" ] || return 0
	done
}

trap 'exit 0' TERM
while :; do
	if list >/tmp/awake; then
		if [ -s /tmp/awake ]; then
			rm -f "$done"
			sed 's/^/awake: /' /tmp/awake
			awk '$1 == "ACTOR_STATE_RUNNING" || $1 == "ACTOR_STATE_SUSPENDING" { print $2, $3 }' /tmp/awake |
				xargs -r -P 8 -n 2 "$0" suspend
		else
			[ -e "$done" ] || echo "every actor sleeps in the bucket"
			touch "$done"
		fi
	else
		rm -f "$done"
		echo "the API does not answer"
	fi
	sleep 2 &
	wait $!
done
