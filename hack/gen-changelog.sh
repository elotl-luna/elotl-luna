#!/bin/sh
# Copyright The Luna Authors
# SPDX-License-Identifier: Apache-2.0

# Prints CHANGELOG.md, generated from the docs site's release notes so there
# is one source of truth. Run `make changelog` after editing the release notes.

set -eu

src=public-docs/luna/release-notes.md

cat <<'EOF'
# Changelog

<!-- Generated from public-docs/luna/release-notes.md by `make changelog`. Edit that file, not this one. -->

All notable changes to Luna, newest release first. The same notes are
published on the documentation site.

EOF

# Drop the docs-site front matter and the blank lines after it, then point
# the docs-relative links at the files in this repository:
#   ](./Configuration/gke.md#x)       -> ](public-docs/luna/Configuration/gke.md#x)
#   ](../Configuration/architecture)  -> ](public-docs/luna/Configuration/architecture.md)
awk '
	NR == 1 && $0 == "---" { in_front_matter = 1; next }
	in_front_matter { if ($0 == "---") in_front_matter = 0; next }
	!started && $0 == "" { next }
	{ started = 1; print }
' "$src" |
	sed -e 's#](\./#](public-docs/luna/#g' \
	    -e 's#](\.\./\([^)\#]*\))#](public-docs/luna/\1.md)#g'
