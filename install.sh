#!/bin/sh
# Install or update vuldeploy: run it again any time to update.
#
#   curl -fsSL https://raw.githubusercontent.com/dover247/vuldeploy/main/install.sh | sh
#   curl -fsSL .../install.sh | sh -s -- --bind 0.0.0.0
#
# It clones the repository (or pulls it), then runs docker compose up -d --build.
#
# Options:
#   --dir DIR      install folder (default: this folder if it is vuldeploy, else ~/vuldeploy)
#   --bind ADDR    address to listen on, saved in .env (default 127.0.0.1)
#   --port PORT    web port, saved in .env (default 5600)
set -eu

REPO=${REPO:-https://github.com/dover247/vuldeploy.git}
DIR=
BIND=
PORT=

say() { printf '\033[1;36m==>\033[0m %s\n' "$*"; }
die() { printf '\033[1;31merror:\033[0m %s\n' "$*" >&2; exit 1; }
is_vuldeploy() { grep -qs 'VULDEPLOY_' "$1/compose.yaml"; }
setenv() { # KEY VALUE: set a key in .env, keeping the rest
    touch .env && chmod 600 .env
    if grep -q "^$1=" .env; then sed -i "s|^$1=.*|$1=$2|" .env; else echo "$1=$2" >>.env; fi
}

while [ $# -gt 0 ]; do
    case $1 in
        --dir) DIR=$2; shift 2 ;;
        --bind) BIND=$2; shift 2 ;;
        --port) PORT=$2; shift 2 ;;
        -h|--help) sed -n '2,13p' "$0" 2>/dev/null | sed 's/^# \{0,1\}//'; exit 0 ;;
        *) die "unknown option: $1 (see --help)" ;;
    esac
done

command -v git >/dev/null || die "git is not installed"
command -v docker >/dev/null || die "Docker is not installed: https://docs.docker.com/engine/install/"
docker compose version >/dev/null 2>&1 || die "the Docker Compose plugin (docker compose) is required"
docker info >/dev/null 2>&1 || die "cannot talk to Docker: run as a user in the docker group, or with sudo"

if [ -z "$DIR" ]; then
    if is_vuldeploy .; then DIR=$PWD; else DIR=$HOME/vuldeploy; fi
fi

if [ -d "$DIR/.git" ]; then
    say "updating $DIR"
    git -C "$DIR" pull --ff-only -q || die "git pull failed: undo your changes in $DIR (git -C $DIR status)"
elif is_vuldeploy "$DIR"; then
    # An install from before vuldeploy was a git checkout: keep its data.
    say "moving the install in $DIR to a git checkout (the old folder stays as $DIR.old)"
    (cd "$DIR" && docker compose stop) || true
    git clone -q "$REPO" "$DIR.new"
    if [ -d "$DIR/data" ]; then mv "$DIR/data" "$DIR.new/data"; fi
    grep -sE '^(BIND_ADDR|PORT|LAB_PORT|PUBLIC_URL|VULHUB_DIR|TZ)=' "$DIR/.env" >"$DIR.new/.env" || true
    mv "$DIR" "$DIR.old" && mv "$DIR.new" "$DIR"
elif [ -e "$DIR" ] && [ -n "$(ls -A "$DIR")" ]; then
    die "$DIR exists and is not vuldeploy: pick another folder with --dir"
else
    say "installing into $DIR"
    git clone -q "$REPO" "$DIR"
fi
cd "$DIR"
if [ -n "$BIND" ]; then setenv BIND_ADDR "$BIND"; fi
if [ -n "$PORT" ]; then setenv PORT "$PORT"; fi

say "building and starting (a few minutes: the build runs the tests)"
docker compose up -d --build
cid=$(docker compose ps -q vuldeploy)
i=0
until [ "$(docker inspect -f '{{.State.Health.Status}}' "$cid")" = healthy ]; do
    i=$((i + 1))
    if [ $i -gt 150 ] || [ "$(docker inspect -f '{{.State.Running}}' "$cid")" != true ]; then
        docker compose logs --tail 30; die "vuldeploy did not start; see the logs above"
    fi
    sleep 2
done

# Print where to go, from what compose actually published.
addr=$(docker compose port vuldeploy 5600)
case $addr in 0.0.0.0:*) addr=$(hostname -I | awk '{print $1}'):${addr#*:} ;; esac
code=$(docker compose logs vuldeploy | sed -n 's/.*setup code \([a-z0-9-]*\).*/\1/p' | tail -1)
echo
say "vuldeploy $(docker compose exec -T vuldeploy vuldeploy --version | awk '{print $NF}') is running: http://$addr"
if [ -n "$code" ]; then echo "    Create your admin account there with the setup code: $code"; fi
case $addr in 127.0.0.1:*) echo "    Local only: add --bind 0.0.0.0 to open it to your network, or use an SSH tunnel" ;; esac
echo "    Update: run this installer again. Check the setup: cd $DIR && docker compose exec vuldeploy vuldeploy doctor"
