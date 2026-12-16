# Releasing FlexiBuckets v2

## Publish a version

1. Set [version.txt](../version.txt) to a new version such as `2.0.02` or `2.1.0-rc.1`. Omit the leading `v`. Use the exact patch digits for Docker and GitHub. The updater treats `2.0.01` and `2.0.1` as equal, so the workflow blocks publishing both spellings. Check the [upgrade guide](upgrade-v2.md) and record the desktop soak results before tagging a release.
2. Open a pull request to `main`. **PR Build Check** runs web and Go tests, PostgreSQL and S3 integration tests, the site build, Playwright, the Linux AMD64 image build and the v1 upgrade test. **Desktop backup builds** checks Windows, macOS and Linux. Both workflows can also run manually.
3. Merge when checks pass. **Build and Push Docker Image** reruns both workflows on the merged commit. It loads the tested image, verifies its embedded version and publishes only if that commit is still the tip of `main`.
4. Check the image tags on Docker Hub and the generated GitHub release notes. The server update checker reads the latest stable GitHub release. The three desktop builds remain downloadable Actions artifacts. The macOS bundle is unsigned and unnotarized.

| Push to `main` | Docker Hub tags on `flexibuckets/flexibuckets` | GitHub |
| --- | --- | --- |
| New stable version | First six SHA characters, version and `latest` | Create `v<version>` at the tested SHA and mark it latest |
| New prerelease | First six SHA characters and version | Create a prerelease and keep the previous stable release latest |
| Version tag already exists | First six SHA characters, plus `latest` for stable builds | Preserve the existing tag, versioned image and release |

Pin `APP_VERSION` to the numbered image for reproducible installs. A stable push without a version bump can move `latest` ahead of that image. Bump the version for changes that should reach pinned installations. Let the workflow create the Git tag.

## Other workflows

| Workflow | Trigger and result |
| --- | --- |
| Deploy Docs | Changes to `site/`, `content/docs/` or its workflow on `main`, or manual dispatch. Builds Astro and uploads `site/dist`. Vercel handles the live site through the [site configuration](../site/vercel.json). |
| Deploy to CDN | Changes to `install.sh` or its workflow on `main`, or manual dispatch on `main`. Checks shell syntax and uploads the current installer to the R2 object `install.sh`. |
| Update configured v2 instance | Manual dispatch on `main` only. Pulls the configured v2 app image in `/opt/flexibuckets` and waits for the app to become healthy. It leaves PostgreSQL, Traefik and volumes in place. |

Before the SSH update, back up the database and encryption key, set the desired `APP_VERSION` on the host and ensure its dependencies are running. Use the [migration procedure](upgrade-v2.md) for a v1 server.

## Repository credentials and recovery

- Docker Hub uses `DOCKERHUB_USERNAME` and `DOCKERHUB_TOKEN` with push access to the image repository. The publishing job uses GitHub's built-in token with `contents: write` to create releases.
- R2 uses `CF_ACCOUNT_ID`, `CF_BUCKET_NAME`, `CF_ACCESS_KEY_ID` and `CF_SECRET_ACCESS_KEY`. Use a matching [R2 S3 credential pair](https://developers.cloudflare.com/r2/api/s3/tokens/) with object write permission on the installer bucket. After a credential change, rerun **Deploy to CDN** on `main`.
- SSH uses `SSH_HOST`, `SSH_USERNAME` and `SSH_KEY` on port 22. The remote account needs Docker Compose access.

If publication fails, inspect the Docker tags and GitHub release first. Rerun the failed job for the current `main` tip. If the tested image artifact has expired after two days, rerun all jobs to rebuild and retest it. If a Git tag exists without a release, verify the tag and image before creating the missing release from that tag.

Run `bash scripts/test/release.sh` locally to exercise the release decisions with simulated Git, Docker and GitHub commands. It never publishes anything.
