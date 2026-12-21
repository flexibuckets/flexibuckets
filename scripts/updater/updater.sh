#!/bin/sh
# FlexiBuckets updater: the only container with the Docker socket.
#
# The app can't touch Docker. To upgrade, it writes a version number to
# $UPDATER_DIR/request on a volume the two containers share. This loop reads
# it as plain data, accepts only a version newer than the running one, then:
#   1. pulls flexibuckets/flexibuckets:<version> (an unknown tag fails here),
#   2. dumps the database to $INSTALL_DIR/backups,
#   3. sets APP_VERSION in .env and recreates the app container,
#   4. waits for the app's health check, and puts the old version back if it
#      never turns healthy.
# Progress goes to $UPDATER_DIR/status.json, which the app shows to admins.
# The updater has no network of its own and runs nothing the app sends.
set -u

UPDATER_DIR=${UPDATER_DIR:-/updater}
INSTALL_DIR=${INSTALL_DIR:-/flexibuckets}
APP_SERVICE=${APP_SERVICE:-app}
DB_SERVICE=${DB_SERVICE:-db}
APP_UID=${APP_UID:-65532}
APP_GID=${APP_GID:-65532}
HEALTH_TIMEOUT=${HEALTH_TIMEOUT:-180}
POLL_SECONDS=${POLL_SECONDS:-5}
KEEP_BACKUPS=${KEEP_BACKUPS:-5}
UPDATER_ONCE=${UPDATER_ONCE:-}

STATE=idle TARGET='' FROM='' MESSAGE='' BACKUP='' CHANGED=''

log() { echo "[updater] $*" >&2; }
now() { date -u +%Y-%m-%dT%H:%M:%SZ; }

# json_str escapes a value for a JSON string. Values are versions, file names
# and messages written here, but escape anyway.
json_str() { printf '%s' "$1" | sed -e 's/\\/\\\\/g' -e 's/"/\\"/g' | tr -d '\000-\037'; }

write_status() {
    [ -n "$CHANGED" ] || CHANGED=$(now)
    tmp="$UPDATER_DIR/.status.tmp"
    printf '{"state":"%s","version":"%s","fromVersion":"%s","message":"%s","backup":"%s","changedAt":"%s","heartbeat":"%s"}\n' \
        "$STATE" "$(json_str "$TARGET")" "$(json_str "$FROM")" "$(json_str "$MESSAGE")" "$(json_str "$BACKUP")" "$CHANGED" "$(now)" >"$tmp" &&
        chmod 0644 "$tmp" && mv -f "$tmp" "$UPDATER_DIR/status.json"
}

set_state() {
    STATE=$1 MESSAGE=$2 CHANGED=$(now)
    log "$STATE: $MESSAGE"
    write_status
}

# valid_version accepts 2.0.02 or 2.1.0-rc.1, nothing else.
valid_version() {
    [ "${#1}" -le 40 ] && printf '%s\n' "$1" | grep -Eq '^[0-9]{1,4}\.[0-9]{1,4}\.[0-9]{1,4}(-[0-9A-Za-z.]{1,24})?$'
}

# newer A B succeeds when version A is newer than B: numbers compare as numbers
# (2.0.10 > 2.0.9, 2.0.01 = 2.0.1) and a release beats its pre-releases.
newer() {
    awk -v a="$1" -v b="$2" 'BEGIN {
        split(a, ap, "-"); split(b, bp, "-")
        split(ap[1], an, "."); split(bp[1], bn, ".")
        for (i = 1; i <= 3; i++) { if (an[i] + 0 > bn[i] + 0) exit 0; if (an[i] + 0 < bn[i] + 0) exit 1 }
        pa = substr(a, length(ap[1]) + 2); pb = substr(b, length(bp[1]) + 2)
        if (pa == pb) exit 1
        if (pa == "") exit 0
        if (pb == "") exit 1
        exit !(pa > pb)
    }'
}

compose() { docker compose -p "$PROJECT" "$@"; }

app_container() { compose ps -q "$APP_SERVICE" 2>/dev/null | head -n 1; }

# running_version is the tag of the app container's image (2.0.02), or empty.
running_version() {
    id=$(app_container)
    [ -n "$id" ] || return 0
    image=$(docker inspect -f '{{.Config.Image}}' "$id" 2>/dev/null) || return 0
    printf '%s\n' "${image##*:}"
}

env_version() { sed -n 's/^APP_VERSION=//p' "$INSTALL_DIR/.env" | tail -n 1 | tr -d '[:space:]"'"'"; }

# set_env_version rewrites APP_VERSION in place, keeping the file's owner and mode.
set_env_version() {
    tmp="$INSTALL_DIR/.env.updater.tmp"
    if grep -q '^APP_VERSION=' "$INSTALL_DIR/.env"; then
        sed "s/^APP_VERSION=.*/APP_VERSION=$1/" "$INSTALL_DIR/.env" >"$tmp" || return 1
    else
        { cat "$INSTALL_DIR/.env"; printf 'APP_VERSION=%s\n' "$1"; } >"$tmp" || return 1
    fi
    cat "$tmp" >"$INSTALL_DIR/.env" && rm -f "$tmp"
}

wait_healthy() {
    deadline=$(($(date +%s) + HEALTH_TIMEOUT))
    while [ "$(date +%s)" -lt "$deadline" ]; do
        id=$(app_container)
        if [ -n "$id" ]; then
            health=$(docker inspect -f '{{if .State.Health}}{{.State.Health.Status}}{{else}}{{.State.Status}}{{end}}' "$id" 2>/dev/null)
            case "$health" in healthy) return 0 ;; esac
        fi
        sleep 3
    done
    return 1
}

backup_db() {
    mkdir -p "$INSTALL_DIR/backups" && chmod 0700 "$INSTALL_DIR/backups" || return 1
    BACKUP="backups/pre-$1-$(date -u +%Y%m%d-%H%M%S).sql.gz"
    umask 077
    # The database container has its own POSTGRES_USER and POSTGRES_DB.
    if ! compose exec -T "$DB_SERVICE" sh -c 'pg_dump -U "${POSTGRES_USER:-postgres}" -d "${POSTGRES_DB:-flexibuckets}"' |
        gzip >"$INSTALL_DIR/$BACKUP.tmp"; then
        rm -f "$INSTALL_DIR/$BACKUP.tmp"
        return 1
    fi
    mv "$INSTALL_DIR/$BACKUP.tmp" "$INSTALL_DIR/$BACKUP"
    # Keep the newest few.
    ls -1t "$INSTALL_DIR"/backups/pre-*.sql.gz 2>/dev/null | tail -n +$((KEEP_BACKUPS + 1)) | while read -r old; do rm -f "$old"; done
    return 0
}

upgrade() {
    target=$1
    current=$(running_version)
    [ -n "$current" ] || current=$(env_version)
    TARGET=$target FROM=$current BACKUP=
    if ! valid_version "$target"; then
        TARGET=
        set_state failed "Ignored a request that is not a version number"
        return
    fi
    if valid_version "$current" && ! newer "$target" "$current"; then
        set_state failed "Version $target is not newer than the running $current"
        return
    fi
    set_state pulling "Downloading version $target"
    if ! APP_VERSION=$target compose pull -q "$APP_SERVICE" >&2; then
        set_state failed "Could not download version $target"
        return
    fi
    set_state backing-up "Backing up the database"
    if ! backup_db "${current:-unknown}"; then
        BACKUP=
        set_state failed "The database backup failed, so nothing was changed"
        return
    fi
    old_env=$(env_version)
    if ! set_env_version "$target"; then
        set_state failed "Could not write APP_VERSION to .env"
        return
    fi
    set_state restarting "Restarting on version $target"
    if APP_VERSION=$target compose up -d --no-deps "$APP_SERVICE" >&2 && wait_healthy; then
        set_state 'done' "Upgraded from ${current:-unknown} to $target"
        return
    fi
    log "version $target did not become healthy; rolling back"
    compose logs --tail 50 "$APP_SERVICE" >&2 2>&1 || true
    rollback=${old_env:-$current}
    if [ -n "$rollback" ] && set_env_version "$rollback" && APP_VERSION=$rollback compose up -d --no-deps "$APP_SERVICE" >&2 && wait_healthy; then
        set_state failed "Version $target did not start, so version $rollback was put back. Database backup: $BACKUP"
    else
        set_state failed "Version $target did not start and the rollback failed. Restore $BACKUP and set APP_VERSION in .env."
    fi
}

main() {
    mkdir -p "$UPDATER_DIR"
    # The app writes requests here as its own user; only it and root can.
    chown "$APP_UID:$APP_GID" "$UPDATER_DIR" && chmod 0770 "$UPDATER_DIR"
    cd "$INSTALL_DIR" || { log "missing $INSTALL_DIR"; exit 1; }
    PROJECT=${COMPOSE_PROJECT:-}
    if [ -z "$PROJECT" ]; then
        PROJECT=$(docker inspect -f '{{index .Config.Labels "com.docker.compose.project"}}' "$(hostname)" 2>/dev/null)
    fi
    [ -n "$PROJECT" ] || PROJECT=flexibuckets
    log "watching $UPDATER_DIR for compose project $PROJECT"
    # A restart during an upgrade leaves a stale busy state; say so.
    if [ -f "$UPDATER_DIR/status.json" ] && grep -Eq '"state":"(pulling|backing-up|restarting)"' "$UPDATER_DIR/status.json"; then
        set_state failed "The updater restarted during an upgrade. Check the app version and logs."
    else
        write_status
    fi
    while :; do
        if [ -f "$UPDATER_DIR/request" ]; then
            target=$(head -c 64 "$UPDATER_DIR/request" | head -n 1 | tr -d '[:space:]')
            rm -f "$UPDATER_DIR/request"
            upgrade "$target"
            [ -n "$UPDATER_ONCE" ] && exit 0
        fi
        write_status
        sleep "$POLL_SECONDS"
    done
}

[ "${UPDATER_SOURCE_ONLY:-}" = 1 ] || main
