#!/bin/sh
# This script uninstalls llama-swap on Linux.
# It removes the binary, systemd service, config.yaml (optional), and llama-swap user and group.

set -eu

red="$( (/usr/bin/tput bold || :; /usr/bin/tput setaf 1 || :) 2>&-)"
plain="$( (/usr/bin/tput sgr0 || :) 2>&-)"

status() { echo ">>> $*" >&2; }
error() { echo "${red}ERROR:${plain} $*"; exit 1; }
warning() { echo "${red}WARNING:${plain} $*"; }

available() { command -v $1 >/dev/null; }

SUDO=
if [ "$(id -u)" -ne 0 ]; then
    if ! available sudo; then
        error "This script requires superuser permissions. Please re-run as root."
    fi

    SUDO="sudo"
fi

configure_systemd() {
    status "Stopping llama-swap service..."
    $SUDO systemctl stop llama-swap

    status "Disabling llama-swap service..."
    $SUDO systemctl disable llama-swap
}
if available systemctl; then
    configure_systemd
fi

if available llama-swap; then
    status "Removing llama-swap binary..."
    $SUDO rm $(which llama-swap)
fi

confirm() {
    while true; do
        printf "%s [y/N] " "$1" >&2
        read -r answer || return 1
        case "$answer" in
            [Yy]* ) return 0 ;;
            [Nn]* | "" ) return 1 ;;
            * ) echo "Invalid input. Please enter y or n." ;;
        esac
    done
}

if [ -f /usr/share/llama-swap/config.yaml ] && confirm "Delete config.yaml (/usr/share/llama-swap/config.yaml)?"; then
    $SUDO rm /usr/share/llama-swap/config.yaml
fi

# Asked for separately: these can be many gigabytes of downloads.
if [ -d /usr/share/llama-swap/models ] && [ -n "$($SUDO ls -A /usr/share/llama-swap/models)" ]; then
    size="$($SUDO du -sh /usr/share/llama-swap/models | cut -f1)"
    if confirm "Delete the downloaded models (/usr/share/llama-swap/models, $size)?"; then
        $SUDO rm -r /usr/share/llama-swap/models
    fi
fi

if [ -d /usr/share/llama-swap/engines ] && [ -n "$($SUDO ls -A /usr/share/llama-swap/engines)" ]; then
    size="$($SUDO du -sh /usr/share/llama-swap/engines | cut -f1)"
    if confirm "Delete the inference servers llama-swap installed (/usr/share/llama-swap/engines, $size)?"; then
        $SUDO rm -r /usr/share/llama-swap/engines
    fi
fi

# rmdir leaves a directory alone when anything is still in it.
$SUDO rmdir /usr/share/llama-swap/engines 2>/dev/null || :
$SUDO rmdir /usr/share/llama-swap/models 2>/dev/null || :
$SUDO rmdir /usr/share/llama-swap 2>/dev/null || status "Kept /usr/share/llama-swap, which still has files in it."

if id llama-swap >/dev/null 2>&1; then
    status "Removing llama-swap user..."
    $SUDO userdel llama-swap
fi

if getent group llama-swap >/dev/null 2>&1; then
    status "Removing llama-swap group..."
    $SUDO groupdel llama-swap
fi
