#!/usr/bin/env bash
# Release APKs carry native code for ARM phones only (armeabi-v7a and arm64-v8a), which halves
# the native build. Fail if the APK has any other ABI, or misses one of the two.
set -euo pipefail
apk=$1
abis=$(unzip -Z1 "$apk" | { grep '^lib/' || true; } | cut -d/ -f2 | sort -u | tr '\n' ' ')
echo "Native ABIs in $(basename "$apk"): $abis"
if [[ $abis != "arm64-v8a armeabi-v7a " ]]; then
  echo "Expected only arm64-v8a and armeabi-v7a." >&2
  exit 1
fi
