#!/usr/bin/env bash
# Keep Docker tags, the embedded server version and GitHub tags in sync.
set -euo pipefail
version=$(cat version.txt)
version=${version%$'\r'}
if [[ ! $version =~ ^2\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)*)?$ || ${#version} -gt 128 ]]; then
  echo "Expected a v2 version such as 2.0.0 or 2.0.1-rc.1 in version.txt" >&2
  exit 1
fi
echo "$version"
