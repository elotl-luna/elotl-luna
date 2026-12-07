#!/bin/sh
# Copyright The Luna Authors
# SPDX-License-Identifier: Apache-2.0


set -ex

readonly version=$1

pkg_dir="luna-$version"

rm -rf "$pkg_dir"
mkdir -p "$pkg_dir/eks" "$pkg_dir/gke" "$pkg_dir/aks" "$pkg_dir/oke"
cp LICENSE NOTICE "$pkg_dir/"

eks_files='create_resources.sh
POC-TESTING.md
README.md
deploy.sh
uninstall.sh
debug.sh
role_policy.json'
for f in $eks_files
do
    cp "deploy/eks/$f" "$pkg_dir/eks/"
done

gke_files='create_resources.sh
POC-TESTING.md
README.md
deploy.sh
debug.sh
role_policy.json'
for f in $gke_files
do
	cp "deploy/gke/$f" "$pkg_dir/gke/"
done

aks_files='create_resources.sh
debug.sh
deploy.sh
POC-TESTING.md
README.md'
for f in $aks_files
do
    cp "deploy/aks/$f" "$pkg_dir/aks"
done

oke_files='create_resources.sh
debug.sh
deploy.sh
POC-TESTING.md
README.md'
for f in $oke_files
do
    cp "deploy/oke/$f" "$pkg_dir/oke"
done

# Fill in the default image pull credentials for customers. Without them the
# placeholders stay, and create_resources.sh requires DOCKER_USERNAME and
# DOCKER_PASSWORD from the environment.
sed_escape() { printf '%s\n' "$1" | sed -e 's/[\\|&]/\\&/g'; }
set +x # keep the credentials out of the build log
if [ -n "$DOCKER_PULL_USERNAME" ] && [ -n "$DOCKER_PULL_PASSWORD" ]
then
	pull_username=$(sed_escape "$DOCKER_PULL_USERNAME")
	pull_password=$(sed_escape "$DOCKER_PULL_PASSWORD")
	for dir in eks gke aks oke
	do
		f="$pkg_dir/$dir/create_resources.sh"
		sed -e "s|@@DOCKER_PULL_USERNAME@@|$pull_username|g" \
		    -e "s|@@DOCKER_PULL_PASSWORD@@|$pull_password|g" "$f" > "$f.tmp"
		cat "$f.tmp" > "$f" # keeps the file mode
		rm "$f.tmp"
	done
else
	echo "WARNING: DOCKER_PULL_USERNAME/DOCKER_PULL_PASSWORD not set; package has no default pull credentials" >&2
fi
set -x

for dir in eks gke aks oke
do
	helm package manifests/luna/ --destination "$pkg_dir/$dir/"
done

tar -czvf "$pkg_dir.tar.gz" "$pkg_dir"
rm -rf "$pkg_dir"
