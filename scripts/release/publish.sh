#!/usr/bin/env bash
# The caller serializes main pushes and checks out the full tag history.
set -euo pipefail
[[ $GITHUB_REF == refs/heads/main && $GITHUB_EVENT_NAME == push ]] || exit 1
version=$(bash scripts/release/version.sh)
tag="v$version"
repo=flexibuckets/flexibuckets
image="flexibuckets-v2:$GITHUB_SHA"
if [[ $(git rev-parse HEAD) != "$GITHUB_SHA" || $(docker run --rm "$image" version) != "$version" ]]; then
  echo "The checkout or tested image does not match this release." >&2
  exit 1
fi
tip=$(gh api "repos/$GITHUB_REPOSITORY/git/ref/heads/main" --jq .object.sha)
if [[ $tip != "$GITHUB_SHA" ]]; then
  echo "A newer main commit exists. Skipping publication."
  exit 0
fi

publish_image() {
  docker tag "$image" "$repo:$1"
  docker push "$repo:$1"
}

# Keep the six-character tag used by the v1 installer.
publish_image "${GITHUB_SHA:0:6}"
if git show-ref --verify --quiet "refs/tags/$tag"; then
  echo "$tag already exists. Keeping its versioned image and release unchanged."
else
  publish_image "$version"
  flags=(--latest)
  if [[ $version == *-* ]]; then
    flags=(--prerelease --latest=false)
  fi
  gh release create "$tag" --target "$GITHUB_SHA" --title "$tag" \
    --generate-notes "${flags[@]}" \
    --notes "Docker Hub image: \`$repo:$version\`. [Upgrade from v1]($GITHUB_SERVER_URL/$GITHUB_REPOSITORY/blob/$tag/docs/upgrade-v2.md)."
fi
if [[ $version != *-* ]]; then
  publish_image latest
fi
