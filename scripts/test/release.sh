#!/usr/bin/env bash
# Exercise the publish decisions offline. All external commands are local stubs.
set -euo pipefail
cd "$(dirname "$0")/../.."
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir -p "$tmp/scripts"
cp -R scripts/release "$tmp/scripts/"
cd "$tmp"

GITHUB_SHA=abc123456789
GITHUB_REF=refs/heads/main
GITHUB_EVENT_NAME=push
GITHUB_REPOSITORY=flexibuckets/flexibuckets
GITHUB_SERVER_URL=https://github.com
tip=$GITHUB_SHA
existing=false
other_tag=
ANDROID_APK_DIR=$tmp/android
mkdir -p "$ANDROID_APK_DIR"
apk() { touch "$ANDROID_APK_DIR/flexibuckets-android-$1.apk"; }
git() {
  case "$1" in
    rev-parse) echo "$GITHUB_SHA" ;;
    show-ref) [[ $4 == "refs/tags/$other_tag" || ( $4 == "refs/tags/v$expected" && $existing == true ) ]] ;;
    *) exit 2 ;;
  esac
}
docker() {
  case "$1" in
    run) echo "$expected" ;;
    tag) [[ $2 == "flexibuckets-v2:$GITHUB_SHA" ]] ;;
    push) echo "$2" ;;
    *) exit 2 ;;
  esac
}
gh() {
  case "$1" in
    api) echo "$tip" ;;
    release) echo "$*" ;;
    *) exit 2 ;;
  esac
}
publish() ( source scripts/release/publish.sh )
assert_output() {
  if ! grep -Fqx "$1" output; then
    echo "Missing expected output: $1" >&2
    cat output >&2
    exit 1
  fi
}
for bad in '' '1.1.7' '2.01.0' '2.0.00' '2.0.001' '2.1' '2.0.0-' '2.0.0:latest' $'2.0.0\nextra=1'; do
  echo "$bad" > version.txt
  if bash scripts/release/version.sh 2>/dev/null; then exit 1; fi
done
expected=2.0.01
echo "$expected" > version.txt
# A new release needs the signed APK for Obtainium. Without it, nothing is published.
if publish > output 2>&1; then exit 1; fi
if grep -Eq 'release create|flexibuckets/flexibuckets:' output; then exit 1; fi
apk 2.0.01
publish > output
assert_output "$GITHUB_REPOSITORY:2.0.01"
assert_output "$GITHUB_REPOSITORY:latest"
grep -Fq "release create v2.0.01 $ANDROID_APK_DIR/flexibuckets-android-2.0.01.apk --target $GITHUB_SHA --title v2.0.01 --generate-notes --latest " output

expected=2.0.1
echo "$expected" > version.txt
apk 2.0.1
publish > output
assert_output "$GITHUB_REPOSITORY:abc123"
assert_output "$GITHUB_REPOSITORY:2.0.1"
assert_output "$GITHUB_REPOSITORY:latest"
grep -Fq "release create v2.0.1 $ANDROID_APK_DIR/flexibuckets-android-2.0.1.apk --target $GITHUB_SHA --title v2.0.1 --generate-notes --latest " output

other_tag=v2.0.01
if publish > output 2>&1; then exit 1; fi
if grep -Eq 'release create|flexibuckets/flexibuckets:' output; then exit 1; fi
other_tag=
existing=true
publish > output
assert_output "$GITHUB_REPOSITORY:abc123"
assert_output "$GITHUB_REPOSITORY:latest"
if grep -Eq 'release create|:2\.0\.1$' output; then exit 1; fi

existing=false
expected=2.1.0-rc.1
echo "$expected" > version.txt
apk 2.1.0-rc.1
publish > output
assert_output "$GITHUB_REPOSITORY:2.1.0-rc.1"
grep -Fq -- '--prerelease --latest=false' output
if grep -q ':latest$' output; then exit 1; fi

tip=bbbbbb
publish > output
if grep -Eq 'release create|flexibuckets/flexibuckets:' output; then exit 1; fi
tip=$GITHUB_SHA
expected=2.1.0
if publish > output 2>&1; then exit 1; fi
GITHUB_REF=refs/heads/pr-test
expected=2.1.0-rc.1
if publish > output 2>&1; then exit 1; fi
echo "Release checks passed"
