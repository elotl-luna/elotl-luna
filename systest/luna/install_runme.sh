#!/bin/sh
# Copyright The Luna Authors
# SPDX-License-Identifier: Apache-2.0

#
# Ensure the pinned version of runme (https://runme.dev) is available.
#
# If a runme binary of the pinned version is already on PATH, nothing is
# downloaded. Otherwise, on Linux x86_64, the release is downloaded, checked
# against the pinned SHA-256, and installed into the directory given as the
# first argument. Add that directory to PATH before running runme.
#
# 	$ ./systest/luna/install_runme.sh <install dir>
#

set -e

readonly RUNME_VERSION=3.17.6
readonly RUNME_LINUX_X86_64_SHA256=7f0add22316a749f59ec28fd13a7594e4e202f212fe640213f6ef7068403307d
readonly INSTALL_DIR=$1

die() {
    printf '%s\n' "$@" > /dev/stderr
    exit 1
}

[ -z "$INSTALL_DIR" ] && die "usage: $0 <install dir>"

if command -v runme > /dev/null 2>&1 && runme --version | grep -q "version $RUNME_VERSION "
then
    echo "Using $(command -v runme): $(runme --version)"
    exit 0
fi

if [ "$(uname -s)" != Linux ] || [ "$(uname -m)" != x86_64 ]
then
    die "runme $RUNME_VERSION not found on PATH." \
        "Install it from https://github.com/runmedev/runme/releases/tag/v$RUNME_VERSION"
fi

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

tarball=runme_linux_x86_64.tar.gz
curl -fsSL -o "$tmp/$tarball" \
    "https://github.com/runmedev/runme/releases/download/v$RUNME_VERSION/$tarball"
echo "$RUNME_LINUX_X86_64_SHA256  $tmp/$tarball" | sha256sum -c -

mkdir -p "$INSTALL_DIR"
tar -xzf "$tmp/$tarball" -C "$INSTALL_DIR" runme
echo "Installed $("$INSTALL_DIR/runme" --version)"
