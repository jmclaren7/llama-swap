#!/bin/sh
# This script installs this fork of llama-swap on Linux, or updates it.
# It detects the current operating system architecture and installs the appropriate version of llama-swap.
#
# Settings, as environment variables:
#   LLAMA_SWAP_DEFAULT_ADDRESS  address the service listens on (127.0.0.1:8080)
#   LLAMA_SWAP_VERSION          release to install, such as v282-fork.6 (the latest)
#   LLAMA_SWAP_REPO             GitHub repository to install from

set -eu

LLAMA_SWAP_DEFAULT_ADDRESS=${LLAMA_SWAP_DEFAULT_ADDRESS:-"127.0.0.1:8080"}
LLAMA_SWAP_REPO=${LLAMA_SWAP_REPO:-"jmclaren7/llama-swap"}
LLAMA_SWAP_VERSION=${LLAMA_SWAP_VERSION:-"latest"}
DATA_DIR=/usr/share/llama-swap

red="$( (/usr/bin/tput bold || :; /usr/bin/tput setaf 1 || :) 2>&-)"
plain="$( (/usr/bin/tput sgr0 || :) 2>&-)"

status() { echo ">>> $*" >&2; }
error() { echo "${red}ERROR:${plain} $*"; exit 1; }
warning() { echo "${red}WARNING:${plain} $*"; }

available() { command -v "$1" >/dev/null; }
require() {
    _MISSING=''
    for TOOL in "$@"; do
        if ! available "$TOOL"; then
            _MISSING="$_MISSING $TOOL"
        fi
    done

    echo "$_MISSING"
}

SUDO=
if [ "$(id -u)" -ne 0 ]; then
    if ! available sudo; then
        error "This script requires superuser permissions. Please re-run as root."
    fi

    SUDO="sudo"
fi

NEEDS=$(require tee tar python3 mktemp)
if [ -n "$NEEDS" ]; then
    status "ERROR: The following tools are required but missing:"
    for NEED in $NEEDS; do
        echo "  - $NEED"
    done
    exit 1
fi

[ "$(uname -s)" = "Linux" ] || error 'This script is intended to run on Linux only.'

ARCH=$(uname -m)
case "$ARCH" in
    x86_64) ARCH="amd64" ;;
    aarch64|arm64) ARCH="arm64" ;;
    *) error "Unsupported architecture: $ARCH" ;;
esac

IS_WSL2=false

KERN=$(uname -r)
case "$KERN" in
    *icrosoft*WSL2 | *icrosoft*wsl2) IS_WSL2=true;;
    *icrosoft) error "Microsoft WSL1 is not currently supported. Please use WSL2 with 'wsl --set-version <distro> 2'" ;;
    *) ;;
esac

download_binary() {
    ASSET_NAME="linux_$ARCH"

    TMPDIR=$(mktemp -d)
    trap 'rm -rf "${TMPDIR}"' EXIT INT TERM HUP
    PYTHON_SCRIPT=$(cat <<EOF
import hashlib
import json
import os
import sys
import urllib.error
import urllib.request

ASSET_NAME = "${ASSET_NAME}"
REPO = "${LLAMA_SWAP_REPO}"
VERSION = "${LLAMA_SWAP_VERSION}"


def fail(message):
    print("ERROR:", message, file=sys.stderr)
    sys.exit(1)


release = "latest" if VERSION == "latest" else "tags/" + VERSION
try:
    with urllib.request.urlopen(f"https://api.github.com/repos/{REPO}/releases/{release}") as resp:
        data = json.load(resp)
except urllib.error.HTTPError as e:
    fail(f"could not read release {VERSION} of {REPO}: {e}")

urls = {a["name"]: a["browser_download_url"] for a in data.get("assets", [])}
name = next((n for n in urls if n.endswith(f"_{ASSET_NAME}.tar.gz")), None)
if name is None:
    fail(f"release {data['tag_name']} has no build for {ASSET_NAME}, see https://github.com/{REPO}/releases")
sums = next((u for n, u in urls.items() if n.endswith("checksums.txt")), None)
if sums is None:
    fail(f"release {data['tag_name']} has no checksums.txt to check the download against")

print("Downloading:", urls[name], file=sys.stderr)
output_path = os.path.join("${TMPDIR}", "llama-swap.tar.gz")
urllib.request.urlretrieve(urls[name], output_path)

with urllib.request.urlopen(sums) as resp:
    want = dict(reversed(line.split()) for line in resp.read().decode().splitlines() if line.strip())
with open(output_path, "rb") as f:
    got = hashlib.sha256(f.read()).hexdigest()
if want.get(name) != got:
    fail(f"the checksum of {name} does not match checksums.txt; nothing was installed")
print(output_path)
EOF
)

    TARFILE=$(python3 -c "$PYTHON_SCRIPT") || exit 1
    if [ ! -f "$TARFILE" ]; then
        error "Failed to download binary."
    fi

    status "Extracting to /usr/local/bin"
    $SUDO tar -xzf "$TARFILE" -C /usr/local/bin llama-swap
}
download_binary

configure_systemd() {
    if ! id llama-swap >/dev/null 2>&1; then
        status "Creating llama-swap user..."
        $SUDO useradd -r -s /bin/false -U -m -d "$DATA_DIR" llama-swap
    fi
    # The web UI downloads model files here.
    $SUDO install -d -o llama-swap -g llama-swap -m 775 "$DATA_DIR/models"

    # It installs llama.cpp here. Releases up to v282-fork.7 cannot, and would
    # not start with a flag they do not know.
    ENGINES_FLAG=
    if /usr/local/bin/llama-swap --help 2>&1 | grep -q -e '-engines-dir'; then
        $SUDO install -d -o llama-swap -g llama-swap -m 775 "$DATA_DIR/engines"
        ENGINES_FLAG=" --engines-dir $DATA_DIR/engines"
    fi
    if getent group render >/dev/null 2>&1; then
        status "Adding llama-swap user to render group..."
        $SUDO usermod -a -G render llama-swap
    fi
    if getent group video >/dev/null 2>&1; then
        status "Adding llama-swap user to video group..."
        $SUDO usermod -a -G video llama-swap
    fi
    if getent group docker >/dev/null 2>&1; then
        status "Adding llama-swap user to docker group..."
        $SUDO usermod -a -G docker llama-swap
    fi

    status "Adding current user to llama-swap group..."
    $SUDO usermod -a -G llama-swap "$(whoami)"

    if [ ! -f "$DATA_DIR/config.yaml" ]; then
        status "Creating an empty config.yaml..."
        cat <<EOF | $SUDO tee "$DATA_DIR/config.yaml" >/dev/null
# Add models on the Downloads page of the web UI, or write them here.
# https://github.com/mostlygeek/llama-swap/blob/main/docs/config.example.yaml
models: {}
EOF
        $SUDO chown llama-swap:llama-swap "$DATA_DIR/config.yaml"
    fi

    UNIT=/etc/systemd/system/llama-swap.service
    if [ -f "$UNIT" ]; then
        status "Keeping the old service file as $UNIT.old"
        $SUDO cp "$UNIT" "$UNIT.old"
    fi

    status "Creating llama-swap systemd service..."
    cat <<EOF | $SUDO tee "$UNIT" >/dev/null
[Unit]
Description=llama-swap
After=network.target

[Service]
User=llama-swap
Group=llama-swap

# set this to match your environment
#   --edit-config  lets the web UI change the config file
#   --models-dir   lets the web UI download model files there, and delete them
#   --engines-dir  lets the web UI install inference servers there (newer releases)
ExecStart=/usr/local/bin/llama-swap --config $DATA_DIR/config.yaml --watch-config --edit-config --models-dir $DATA_DIR/models$ENGINES_FLAG --listen ${LLAMA_SWAP_DEFAULT_ADDRESS}

Restart=on-failure
RestartSec=3
StartLimitBurst=3
StartLimitInterval=30

[Install]
WantedBy=multi-user.target
EOF
    SYSTEMCTL_RUNNING="$(systemctl is-system-running || true)"
    case $SYSTEMCTL_RUNNING in
        running|degraded)
            status "Enabling and starting llama-swap service..."
            $SUDO systemctl daemon-reload
            $SUDO systemctl enable llama-swap

            start_service() { $SUDO systemctl restart llama-swap; }
            trap start_service EXIT
            ;;
        *)
            warning "systemd is not running"
            if [ "$IS_WSL2" = true ]; then
                warning "see https://learn.microsoft.com/en-us/windows/wsl/systemd#how-to-enable-systemd to enable it"
            fi
            ;;
    esac
}

if available systemctl; then
    configure_systemd
fi

install_success() {
    status "The llama-swap API and web UI are now available at http://${LLAMA_SWAP_DEFAULT_ADDRESS}"
    case "$LLAMA_SWAP_DEFAULT_ADDRESS" in
        127.*|localhost:*) ;;
        *) warning "Anyone who can reach ${LLAMA_SWAP_DEFAULT_ADDRESS} can change the configuration. Set apiKeys in the config file, or limit access with a firewall." ;;
    esac
    if available llama-server; then
        status "Get a first model on the Downloads page."
    elif [ -n "${ENGINES_FLAG:-}" ]; then
        status "Install llama.cpp on the Engines page, then get a first model on the Downloads page."
    else
        warning "llama-server was not found. Install llama.cpp to run models: https://github.com/ggml-org/llama.cpp/releases"
        status "Get a first model on the Downloads page."
    fi
    status "The config file is $DATA_DIR/config.yaml."
    status 'Install complete.'
}

# WSL2 only supports GPUs via nvidia passthrough
# so check for nvidia-smi to determine if GPU is available
if [ "$IS_WSL2" = true ]; then
    if available nvidia-smi && [ -n "$(nvidia-smi | grep -o "CUDA Version: [0-9]*\.[0-9]*")" ]; then
        status "Nvidia GPU detected."
    fi
    exit 0
fi

install_success
