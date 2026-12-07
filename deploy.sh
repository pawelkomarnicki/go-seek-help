#!/usr/bin/env bash
set -Eeuo pipefail

usage() {
    printf 'Usage: ./deploy.sh [--IP=[user@]SERVER] [--domain=DOMAIN]\n'
    printf 'Example: ./deploy.sh --IP=root@203.0.113.10 --domain=help.example.com\n'
    printf 'The script prompts for any omitted values.\n'
}

die() {
    printf 'Deployment failed: %s\n' "$*" >&2
    exit 1
}

target=
domain=
for option in "$@"; do
    case "$option" in
        --IP=*) target=${option#*=} ;;
        --domain=*) domain=${option#*=} ;;
        --help|-h) usage; exit 0 ;;
        *) die "Unknown argument '$option'. Run with --help." ;;
    esac
done

if [[ -z $target ]]; then
    printf 'Server IP (or user@IP): ' >&2
    IFS= read -r target || die "Provide the server with --IP=..."
fi
if [[ -z $domain ]]; then
    printf 'Domain: ' >&2
    IFS= read -r domain || die "Provide the domain with --domain=..."
fi

[[ $target =~ ^([A-Za-z0-9_][A-Za-z0-9_.-]*@)?[A-Za-z0-9:][A-Za-z0-9_.:%-]*$ ]] ||
    die "Use an SSH destination such as root@203.0.113.10."
label='[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?'
[[ ${#domain} -le 253 && $domain =~ ^(${label}\.)+[A-Za-z]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$ ]] ||
    die "Use a public hostname such as help.example.com."

cd -- "$(dirname -- "${BASH_SOURCE[0]}")"
archive=$(mktemp)
trap 'rm -f -- "$archive"' EXIT
# Include working-tree source and the initial document corpus without local settings or history.
COPYFILE_DISABLE=1 tar -czf "$archive" -- .dockerignore Dockerfile go.mod *.go ui \
    compose.yaml compose.llm.yaml deploy/Caddyfile install.sh docs

remote_script=$(cat <<'REMOTE'
set -Eeuo pipefail
domain=$1
app_dir=/srv/go-seek-help
umask 022
install -d -m 0755 "$app_dir"
cd -- "$app_dir"
exec 9>.deploy.lock
flock -x 9

staging=$(mktemp -d .deploy.XXXXXXXX)
trap 'rm -rf -- "$staging"' EXIT
tar --no-same-owner --no-same-permissions -xzf - -C "$staging"

# Keep the stable Compose project directory and the live document mount.
if [[ ! -e docs && ! -L docs ]]; then
    mv -- "$staging/docs" docs
fi
shopt -s nullglob
for source in *.go; do
    if [[ ! -e $staging/$source ]]; then
        rm -- "$source"
    fi
done
rm -rf -- ui
mv -- "$staging/ui" ui
install -d deploy
cp -- "$staging/deploy/Caddyfile" deploy/Caddyfile
cp -- "$staging"/{.dockerignore,Dockerfile,go.mod,*.go,compose.yaml,compose.llm.yaml,install.sh} .

bash install.sh --domain "$domain"
# Reload the bind-mounted config when deploying to an already-running Caddy.
docker compose --env-file .env -f compose.yaml -f compose.llm.yaml --profile https \
    exec -T https caddy reload --config /etc/caddy/Caddyfile --adapter caddyfile
REMOTE
)
# SSH passes a command string to the login shell. Quote the script as one argument.
quoted_script="'${remote_script//\'/\'\\\'\'}'"
printf 'Deploying to %s for %s.\n' "$target" "$domain"
ssh -T "$target" \
    "if [ \"\$(id -u)\" -eq 0 ]; then exec bash -c $quoted_script deploy $domain; else exec sudo -n bash -c $quoted_script deploy $domain; fi" \
    < "$archive"

printf 'Checking https://%s/readyz.\n' "$domain"
for attempt in {1..12}; do
    if status=$(curl --fail --silent --max-time 10 --output /dev/null \
        --write-out '%{http_code}' "https://$domain/readyz") && [[ $status == 200 ]]; then
        printf 'Deployment verified at https://%s.\n' "$domain"
        exit 0
    fi
    if (( attempt < 12 )); then
        sleep 5
    fi
done
die "The app started on the server, but public HTTPS could not be verified. Check DNS, inbound ports 80/443, and Caddy logs."
