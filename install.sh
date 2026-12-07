#!/usr/bin/env bash
set -Eeuo pipefail

usage() {
    printf 'Usage: sudo bash install.sh [--domain help.example.com]\n'
}

die() {
    printf 'Installation failed: %s\n' "$*" >&2
    exit 1
}

domain=""
case "${1:-}" in
    --help|-h)
        usage
        exit 0
        ;;
    --domain)
        [[ $# == 2 && -n $2 ]] || die "--domain requires a hostname."
        domain=$2
        ;;
    "")
        [[ $# == 0 ]] || die "Unexpected arguments. Run with --help."
        ;;
    *)
        die "Unknown option: $1. Run with --help."
        ;;
esac

valid_domain() {
    local label='[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?'
    [[ ${#1} -le 253 && $1 =~ ^(${label}\.)+[A-Za-z]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$ ]]
}

if [[ -n $domain ]] && ! valid_domain "$domain"; then
    die "Use a public hostname such as help.example.com, without a scheme, port, or path."
fi

[[ $(uname -s) == Linux ]] || die "Run this installer on your Linux server."
[[ $EUID == 0 ]] || die "Run sudo bash install.sh from the repository checkout."
cd -- "$(dirname -- "${BASH_SOURCE[0]}")"
[[ -f compose.yaml && -f compose.llm.yaml && -d docs ]] || die "Copy the complete app repository to the server first."

trap 'printf "Installation stopped at line %s. You can rerun the installer after addressing the error above.\n" "$LINENO" >&2' ERR

install_docker_components() {
    local -a packages=()
    if ! command -v docker >/dev/null || ! systemctl cat docker.service >/dev/null 2>&1; then
        packages=(docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin)
    else
        if ! docker compose version >/dev/null 2>&1; then
            packages+=(docker-compose-plugin)
        fi
        if ! docker buildx version >/dev/null 2>&1; then
            packages+=(docker-buildx-plugin)
        fi
    fi

    if (( ${#packages[@]} == 0 )); then
        return
    fi

    [[ -r /etc/os-release ]] || die "Cannot determine the Linux distribution."
    # shellcheck source=/dev/null
    . /etc/os-release
    case "${ID:-}" in
        ubuntu|debian) ;;
        *) die "Automatic Docker installation supports Ubuntu and Debian. Install Docker Engine, Buildx, and Compose for this distribution first." ;;
    esac
    local suite="${UBUNTU_CODENAME:-${VERSION_CODENAME:-}}"
    [[ -n $suite ]] || die "Cannot determine the apt release codename."

    printf 'Installing missing Docker components.\n'
    export DEBIAN_FRONTEND=noninteractive
    apt-get update
    apt-get install -y --no-remove ca-certificates curl
    install -d -m 0755 /etc/apt/keyrings
    local repo="https://download.docker.com/linux/$ID" arch
    arch=$(dpkg --print-architecture)
    if [[ ! -e /etc/apt/sources.list.d/docker.sources && ! -e /etc/apt/sources.list.d/docker.list ]]; then
        curl --fail --silent --show-error --location "$repo/gpg" -o /etc/apt/keyrings/docker.asc
        chmod 0644 /etc/apt/keyrings/docker.asc
        cat > /etc/apt/sources.list.d/docker.sources <<DOCKER_APT
Types: deb
URIs: $repo
Suites: $suite
Components: stable
Architectures: $arch
Signed-By: /etc/apt/keyrings/docker.asc
DOCKER_APT
    fi
    apt-get update
    apt-get install -y --no-remove "${packages[@]}"
}

install_docker_components
systemctl enable --now docker
docker info >/dev/null

if ! command -v setfacl >/dev/null; then
    apt-get update
    DEBIAN_FRONTEND=noninteractive apt-get install -y --no-remove acl
fi
# Both containers run as UID 10001. The editor needs directory access to save atomically.
find docs -type d -exec setfacl -m u:10001:rwx,d:u:10001:rwx {} +
find docs -type f -iname '*.md' -exec setfacl -m u:10001:r {} +

if [[ ! -e .env && ! -L .env ]]; then
    (umask 077; set -o noclobber; : > .env)
fi
[[ -f .env ]] || die ".env must be a readable configuration file."

set_env_value() {
    local key=$1 value=$2 tmp
    [[ ! -L .env ]] || die "Set $key in the target of your .env symlink and rerun the installer."
    tmp=$(mktemp .env.install.XXXXXXXX)
    if ! { sed -E "/^[[:space:]]*(export[[:space:]]+)?${key}[[:space:]]*=/d" .env &&
        printf '\n%s=%s\n' "$key" "$value"; } > "$tmp" ||
        ! mv -f -- "$tmp" .env; then
        rm -f -- "$tmp"
        die "Could not update $key in .env."
    fi
}

compose=(docker compose --env-file .env -f compose.yaml -f compose.llm.yaml)
admin_configured=$("${compose[@]}" config --environment | awk '/^ADMIN_PASSWORD=./ {configured=1} END {print configured+0}')
if [[ $admin_configured == 0 ]]; then
    password=$(od -An -N24 -tx1 /dev/urandom | tr -d ' \n')
    set_env_value ADMIN_PASSWORD "$password"
    unset password ADMIN_PASSWORD
    printf 'Generated an admin password in .env.\n'
fi

if [[ -n $domain ]]; then
    set_env_value SITE_DOMAIN "$domain"
    export SITE_DOMAIN="$domain"
fi

site_domain=$("${compose[@]}" config --environment | sed -n 's/^SITE_DOMAIN=//p')
if [[ -n $site_domain && $site_domain != localhost ]]; then
    valid_domain "$site_domain" || die "SITE_DOMAIN must be a public hostname, without a scheme, port, or path."
    compose+=(--profile https)
fi

printf 'Starting Ollama and checking the configured model.\n'
"${compose[@]}" up -d --wait --wait-timeout 120 ollama
"${compose[@]}" exec -T ollama sh -ec 'ollama show "$OLLAMA_MODEL" >/dev/null 2>&1 || ollama pull "$OLLAMA_MODEL"'

printf 'Building and starting Go Seek Help.\n'
if ! "${compose[@]}" up --build -d --wait --wait-timeout 120; then
    "${compose[@]}" ps >&2
    die "A service failed to start. Inspect the Compose logs and rerun the installer."
fi

if [[ -n $site_domain && $site_domain != localhost ]]; then
    printf 'App is running. Public URL: https://%s (Caddy issues the certificate once DNS and ports 80/443 are reachable).\n' "$site_domain"
else
    "${compose[@]}" port web 8080
    printf 'App is running on the server loopback address. See README.md for SSH access or rerun with --domain to enable public HTTPS.\n'
fi
printf 'Admin settings are in %s/.env.\n' "$PWD"
