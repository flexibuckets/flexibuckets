#!/usr/bin/env bash
# The caller serializes main pushes and checks out the full tag history.
set -euo pipefail
[[ $GITHUB_REF == refs/heads/main && $GITHUB_EVENT_NAME == push ]] || exit 1
version=$(bash scripts/release/version.sh)
tag="v$version"
repo=flexibuckets/flexibuckets
image="flexibuckets-v2:$GITHUB_SHA"
# The workflow pushes the arm64 build untagged; every tag below points at both images.
arm64="$repo@${ARM64_DIGEST:-}"
if [[ ! ${ARM64_DIGEST:-} =~ ^sha256:[0-9a-f]{64}$ ]]; then
  echo "ARM64_DIGEST must name the pushed arm64 image." >&2
  exit 1
fi
if [[ $(git rev-parse HEAD) != "$GITHUB_SHA" || $(docker run --rm "$image" version) != "$version" ]]; then
  echo "The checkout or tested image does not match this release." >&2
  exit 1
fi
if [[ $(docker run --rm --platform linux/arm64 "$arm64" version) != "$version" ]]; then
  echo "The arm64 image does not match this release." >&2
  exit 1
fi
tip=$(gh api "repos/$GITHUB_REPOSITORY/git/ref/heads/main" --jq .object.sha)
if [[ $tip != "$GITHUB_SHA" ]]; then
  echo "A newer main commit exists. Skipping publication."
  exit 0
fi

# The tested amd64 image is pushed once, under the short SHA tag. Each published
# tag is then a manifest list of that exact image and the arm64 build, so Docker
# pulls the one that matches the host.
amd64=
push_amd64() {
  docker tag "$image" "$repo:$1"
  docker push "$repo:$1"
  amd64=$(docker image inspect --format '{{range .RepoDigests}}{{println .}}{{end}}' "$repo:$1" | grep -m1 "^$repo@sha256:")
}
publish_image() {
  docker buildx imagetools create --tag "$repo:$1" "$amd64" "$arm64"
}

# The updater compares numeric patches, so 2.0.01 and 2.0.1 are the same update.
if [[ $version =~ ^(2\.[0-9]+\.)(0?)([1-9])(-.*)?$ ]]; then
  prefix=${BASH_REMATCH[1]}
  padding=${BASH_REMATCH[2]}
  suffix=${BASH_REMATCH[3]}${BASH_REMATCH[4]}
  if [[ -z $padding ]]; then alternate="${prefix}0$suffix"; else alternate="$prefix$suffix"; fi
  if git show-ref --verify --quiet "refs/tags/v$alternate"; then
    echo "v$alternate already represents this update. Choose a new patch number." >&2
    exit 1
  fi
fi

# Each release carries the signed Android app, which Obtainium installs and updates.
apk="${ANDROID_APK_DIR:-}/flexibuckets-android-$version.apk"
if ! git show-ref --verify --quiet "refs/tags/$tag" && [[ ! -f $apk ]]; then
  echo "The signed Android app $apk is missing." >&2
  exit 1
fi

# Keep the six-character tag used by the v1 installer.
push_amd64 "${GITHUB_SHA:0:6}"
publish_image "${GITHUB_SHA:0:6}"
if git show-ref --verify --quiet "refs/tags/$tag"; then
  echo "$tag already exists. Keeping its versioned image and release unchanged."
else
  publish_image "$version"
  flags=(--latest)
  if [[ $version == *-* ]]; then
    flags=(--prerelease --latest=false)
  fi
  gh release create "$tag" "$apk" --target "$GITHUB_SHA" --title "$tag" \
    --generate-notes "${flags[@]}" \
    --notes "Docker Hub image: \`$repo:$version\`. For a pinned installation, back up PostgreSQL and the encryption key, set \`APP_VERSION=$version\` and redeploy. [Upgrade from v1]($GITHUB_SERVER_URL/$GITHUB_REPOSITORY/blob/$tag/docs/upgrade-v2.md).

Android app: \`$(basename "$apk")\`. Install it, or add this repository to [Obtainium](https://obtainium.imranr.dev) to get updates. [Mobile app guide](https://flexibuckets.com/docs/guides/mobile-app)."
fi
if [[ $version != *-* ]]; then
  publish_image latest
fi
