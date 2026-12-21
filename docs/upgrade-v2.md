# Upgrading from v1 to v2

The v2 image runs the Go server and the embedded instance UI. Database migrations run automatically on startup. Existing users, bucket connections, API keys and share links are retained.

## Before upgrading

1. Securely back up the current Compose files, `.env`, Traefik configuration and the **exact existing `ENCRYPTION_KEY`** before stopping the app. If the key was supplied by your deployment platform, retain that value. If v1 generated it in memory, recover it from the running instance’s original configuration or logs. A new key cannot decrypt existing bucket credentials.
2. Stop writes to the instance and take a PostgreSQL backup. For the bundled database, run the following from the existing Compose directory, adjusting the Compose file, user and database name if needed.

   ```bash
   docker compose stop app
   docker compose exec -T db pg_dump -U postgres -Fc flexibuckets > flexibuckets-v1.dump
   ```

3. Record the current image tag and database volume. Keep the dump and key outside the instance. Back up or replicate your S3 buckets separately if needed.

## Switch the image

1. Update the Compose files to the v2 versions. Preserve the existing database connection, database volume name, deployment mode and encryption key. The bundled volume names remain `flexibuckets_postgres_data` for server mode and `flexibuckets_local_postgres_data` for local mode.
2. Set `APP_VERSION=2.0.05` to the v2 image tag you intend to deploy. Set `PUBLIC_URL` to the old public URL, previously configured as `NEXT_PUBLIC_APP_URL`. The v2 server no longer needs `NEXTAUTH_SECRET` or `NEXTAUTH_URL`. Keep the old values in your secure rollback copy.
3. Pull and start the new image.

   ```bash
   docker compose pull app
   docker compose up -d --wait --wait-timeout 120
   docker compose logs --tail=100 app
   ```

   Use `-f docker-compose.local.yml` and `--profile fullstack` when appropriate for a local bundled database. External databases must be reachable by the app and backed up separately.

4. Sign in again. Auth.js sessions are replaced by server-side sessions. Verify an existing bucket, an old share link and an existing API key. The old `/shared/...` and `/upload/...` links redirect to their v2 pages. API-key clients can continue using `/api/v1/*`.

## Notes

- Private-network webhook destinations are blocked by default. If you trust those destinations, set `WEBHOOK_ALLOW_PRIVATE=true` and restart the app.
- The app no longer holds the Docker socket. The Docker install adds a separate updater container that installs releases from **Settings › Health**, on request or automatically. On other platforms, pull and recreate the app as above.
- For bundled Traefik, ensure the app’s configured UID/GID can write to `/etc/traefik/dynamic`. The app rewrites the saved domain route on startup. Preserve your certificate storage.
- Server-mode Compose exposes the app through Traefik. If you previously connected directly to port 3000, configure a separate port mapping or use the HTTPS domain.
- Deleted files may be moved to trash in v2. Their bytes remain in the bucket until purged. Restoring v1 after using v2 may expose trashed records again.

## Rollback

Stop the v2 app. Restore the pre-upgrade PostgreSQL dump into a clean database, restore the original Compose and environment configuration, and start the recorded v1 image with the original encryption key. Check the restored instance before reopening access. Do not run `docker compose down -v` against an installation you intend to keep.
