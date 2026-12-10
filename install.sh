#!/bin/sh
# Install vuldeploy with Docker Compose.
#
#   ./install.sh                     # from a checkout
#   curl -fsSL https://raw.githubusercontent.com/dover247/vuldeploy/main/install.sh | sh
#
# Options (or environment variables of the same name):
#   --dir DIR          where compose.yaml, .env and data/ go   (INSTALL_DIR, default ./vuldeploy or this checkout)
#   --vulhub-dir DIR   Vulhub checkout, absolute path          (VULHUB_DIR, default /opt/vuldeploy/vulhub)
#   --bind ADDR        address to listen on                    (BIND_ADDR, default 127.0.0.1)
#   --port PORT        port to listen on                       (PORT, default 5600)
#   --source SRC       build from SRC: a git URL with #branch or #tag, or a
#                      checkout path   (VULDEPLOY_SOURCE, default: this checkout,
#                      else https://github.com/dover247/vuldeploy.git#main)
#   --admin NAME       first admin account                     (ADMIN, default admin)
#   --no-admin         do not create the first admin
set -eu

REPO_RAW=${REPO_RAW:-https://raw.githubusercontent.com/dover247/vuldeploy/main}
here=$(cd "$(dirname "$0")" 2>/dev/null && pwd) || here=$PWD
INSTALL_DIR=${INSTALL_DIR:-}
VULHUB_DIR=${VULHUB_DIR:-/opt/vuldeploy/vulhub}
BIND_ADDR=${BIND_ADDR:-127.0.0.1}
PORT=${PORT:-5600}
ADMIN=${ADMIN:-admin}
VULDEPLOY_SOURCE=${VULDEPLOY_SOURCE:-}

say() { printf '\033[1;36m==>\033[0m %s\n' "$*"; }
die() { printf '\033[1;31merror:\033[0m %s\n' "$*" >&2; exit 1; }

while [ $# -gt 0 ]; do
    case $1 in
        --dir) INSTALL_DIR=$2; shift 2 ;;
        --vulhub-dir) VULHUB_DIR=$2; shift 2 ;;
        --bind) BIND_ADDR=$2; shift 2 ;;
        --port) PORT=$2; shift 2 ;;
        --source) VULDEPLOY_SOURCE=$2; shift 2 ;;
        --admin) ADMIN=$2; shift 2 ;;
        --no-admin) ADMIN=; shift ;;
        -h|--help) sed -n '2,16p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
        *) die "unknown option: $1 (see --help)" ;;
    esac
done

# Prerequisites ---------------------------------------------------------------
command -v docker >/dev/null || die "Docker is not installed: https://docs.docker.com/engine/install/"
docker compose version >/dev/null 2>&1 || die "the Docker Compose plugin (docker compose) is required"
docker info >/dev/null 2>&1 || die "cannot talk to Docker: run as a user in the docker group, or with sudo"
[ -S /var/run/docker.sock ] || die "/var/run/docker.sock not found (rootless Docker is not supported)"
case $VULHUB_DIR in /*) ;; *) die "--vulhub-dir must be an absolute path" ;; esac

DOCKER_GID=$(stat -c %g /var/run/docker.sock)
PUID=${PUID:-$(id -u)}
PGID=${PGID:-$(id -g)}
[ "$PUID" = 0 ] && { PUID=1000; PGID=1000; }   # never run the container as root

# Files -----------------------------------------------------------------------
if [ -z "$INSTALL_DIR" ]; then
    if [ -f "$here/compose.yaml" ]; then INSTALL_DIR=$here; else INSTALL_DIR=$PWD/vuldeploy; fi
fi
mkdir -p "$INSTALL_DIR"
cd "$INSTALL_DIR"
for f in compose.yaml .env.example; do
    if [ ! -f "$f" ]; then
        say "downloading $f"
        curl -fsSL "$REPO_RAW/$f" -o "$f" || die "cannot download $f"
    fi
done
if [ -z "$VULDEPLOY_SOURCE" ] && [ -f Dockerfile ]; then VULDEPLOY_SOURCE=.; fi

if [ -f .env ]; then
    say "keeping the existing .env"
else
    say "writing .env"
    sed -e "s|^DOCKER_GID=.*|DOCKER_GID=$DOCKER_GID|" \
        -e "s|^PUID=.*|PUID=$PUID|" -e "s|^PGID=.*|PGID=$PGID|" \
        -e "s|^VULHUB_DIR=.*|VULHUB_DIR=$VULHUB_DIR|" \
        -e "s|^BIND_ADDR=.*|BIND_ADDR=$BIND_ADDR|" -e "s|^PORT=.*|PORT=$PORT|" \
        -e "s|^VULDEPLOY_SOURCE=.*|VULDEPLOY_SOURCE=${VULDEPLOY_SOURCE:-https://github.com/dover247/vuldeploy.git#main}|" \
        .env.example > .env
    chmod 600 .env
fi
# Read back what .env says, in case it was kept.
VULHUB_DIR=$(sed -n 's/^VULHUB_DIR=//p' .env)
DATA_DIR=$(sed -n 's/^DATA_DIR=//p' .env); DATA_DIR=${DATA_DIR:-./data}
PUID=$(sed -n 's/^PUID=//p' .env); PGID=$(sed -n 's/^PGID=//p' .env)
BIND_ADDR=$(sed -n 's/^BIND_ADDR=//p' .env); PORT=$(sed -n 's/^PORT=//p' .env)

# The container user must own both directories; create them now so Docker
# does not create them as root.
for d in "$VULHUB_DIR" "$DATA_DIR"; do
    if [ ! -d "$d" ]; then
        say "creating $d"
        mkdir -p "$d" 2>/dev/null || sudo mkdir -p "$d"
    fi
    if [ "$(stat -c %u "$d")" != "$PUID" ]; then
        chown "$PUID:$PGID" "$d" 2>/dev/null || sudo chown "$PUID:$PGID" "$d"
    fi
done

# Start -----------------------------------------------------------------------
say "building the image from $(sed -n 's/^VULDEPLOY_SOURCE=//p' .env) (a few minutes; it runs the tests)"
docker compose build
say "starting vuldeploy (the first start clones Vulhub, about a minute)"
docker compose up -d

i=0
cid=$(docker compose ps -q vuldeploy)
until [ "$(docker inspect -f '{{.State.Health.Status}}' "$cid" 2>/dev/null)" = healthy ]; do
    i=$((i + 1))
    [ $i -gt 150 ] && { docker compose logs --tail 30; die "vuldeploy did not become healthy; see the logs above"; }
    if [ "$(docker inspect -f '{{.State.Running}}' "$cid" 2>/dev/null)" != true ]; then
        docker compose logs --tail 30; die "vuldeploy stopped; see the logs above"
    fi
    sleep 2
done

if [ -n "$ADMIN" ]; then
    users=$(docker compose exec -T vuldeploy vuldeploy -q user list --json 2>/dev/null | grep -c '"username"' || true)
    if [ "${users:-0}" = 0 ]; then
        if (: </dev/tty) 2>/dev/null; then
            say "create the first admin, \"$ADMIN\""
            docker compose exec vuldeploy vuldeploy user add "$ADMIN" --admin </dev/tty
        else
            say "no terminal: create the first admin with"
            echo "    cd $INSTALL_DIR && docker compose exec vuldeploy vuldeploy user add $ADMIN --admin"
        fi
    fi
fi

host=$BIND_ADDR
[ "$host" = 0.0.0.0 ] && host=$(hostname -I 2>/dev/null | awk '{print $1}')
say "done: open http://${host:-localhost}:$PORT"
[ "$BIND_ADDR" = 127.0.0.1 ] && echo "    (local only; from another machine: ssh -L $PORT:127.0.0.1:$PORT this-host)"
echo "    from $INSTALL_DIR: docker compose logs -f (logs), docker compose build && docker compose up -d (update)"
