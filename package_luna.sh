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
README.md'
for f in $aks_files
do
    cp "deploy/aks/$f" "$pkg_dir/aks"
done

oke_files='create_resources.sh
debug.sh
deploy.sh
README.md'
for f in $oke_files
do
    cp "deploy/oke/$f" "$pkg_dir/oke"
done

# The tutorials live in public-docs; ship each as POC-TESTING.md without its
# Docusaurus front matter.
for dir in eks gke aks oke
do
	awk 'NR == 1 && /^---$/ { fm = 1; next } fm && /^---$/ { fm = 0; next } !fm' \
		"public-docs/luna/Tutorials/$dir-poc-testing.md" > "$pkg_dir/$dir/POC-TESTING.md"
done

for dir in eks gke aks oke
do
	helm package manifests/luna/ --destination "$pkg_dir/$dir/"
done

tar -czvf "$pkg_dir.tar.gz" "$pkg_dir"
rm -rf "$pkg_dir"
