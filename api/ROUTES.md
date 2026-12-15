# v1 API route inventory

Every v1 route the Go server must cover in Phase 1. Generated from `src/app/api/**/route.ts`. Tick a row when its v2 handler and test land.

Auth column: **session** = calls `auth()`; **api key / session** = `getRequestUser` (Bearer key or session); **none found** = no auth call in the route file. Review each of those before porting: some are meant to be public (share links, public upload, health), others may be gaps.

> **v1 security gaps found while building this list (Dec 2026).** `src/middleware.ts` excludes `/api`, so these routes have no auth at all:
> - `POST /api/settings/domain` lets anyone change the instance domain and, in server mode, rewrite the Traefik config.
> - `POST /api/upload-file` takes `userId` and `s3CredentialId` from form fields, so anyone can write to another user's bucket and quota.
> - `POST /api/update-folder-size`, `POST /api/get-parent-key` and `POST /api/buckets/check-limit` are unauthenticated too.
> - `DELETE /api/buckets/[id]` checks the session but not ownership, so any signed-in user can delete any bucket by id. Audit every `[id]` route for this.
>
> These will not be patched in v1, because v2 replaces it. v2 handlers must require a session (admin for settings) and check ownership or team permission on every id they touch.

| Done | Methods | v1 path | Auth |
|---|---|---|---|
| [ ] | POST | `/api/api-keys/[id]/regenerate` | session |
| [ ] | DELETE | `/api/api-keys/[id]` | session |
| [ ] | GET POST | `/api/api-keys` | session |
| [ ] | GET | `/api/audit-logs` | session |
| [x] | GET POST | `/api/auth/[...nextauth]` | replaced by v2 sessions (Auth.js removed) |
| [x] | POST | `/api/auth/register` → `/api/v2/auth/register` | public (first user is admin, then needs allowSignups) |
| [x] | POST | `/api/auth/signin` → `/api/v2/auth/login` (+ `logout`, `me`, `setup`) | public, rate-limited |
| [ ] | POST | `/api/backup/export` | session |
| [ ] | POST | `/api/backup/import` | session |
| [x] | DELETE | `/api/buckets/[id]` → `DELETE /api/v2/buckets/{id}` | owner only; disconnects, never deletes objects |
| [x] | POST | `/api/buckets/check-limit` → limit enforced in `POST /api/v2/buckets` (`MAX_BUCKETS_PER_USER`) | session or API key |
| [x] | POST | `/api/buckets/cors` → `POST /api/v2/buckets/{id}/cors` | owner only |
| [ ] | GET POST | `/api/buckets/import-objects` | session |
| [ ] | GET | `/api/check-updates` | session |
| [ ] | POST | `/api/delete-file` | session |
| [ ] | POST | `/api/delete-shared-file` | session |
| [ ] | GET | `/api/dns/check` | **none found** |
| [ ] | GET | `/api/download-folder/[folderId]` | session |
| [ ] | POST | `/api/download-shared-items` | **none found** |
| [ ] | GET | `/api/download/[shortUrl]` | **none found** |
| [ ] | GET | `/api/download/user-file/[fileid]` | session |
| [ ] | POST | `/api/execute-update` | session |
| [ ] | GET | `/api/files/[id]` | session |
| [ ] | POST | `/api/files/team` | session |
| [ ] | POST | `/api/get-parent-key` | **none found** |
| [ ] | GET | `/api/health` | **none found** |
| [ ] | DELETE | `/api/public-upload-links/[linkId]` | session |
| [ ] | GET POST | `/api/public-upload-links` | session |
| [ ] | GET | `/api/public-upload/info/[token]` | **none found** |
| [ ] | POST | `/api/public-upload/submit/[token]` | **none found** |
| [ ] | POST | `/api/refresh-expiring-shares` | session |
| [ ] | GET | `/api/session` | session |
| [ ] | GET POST | `/api/settings/domain` | **none found** |
| [ ] | POST | `/api/settings/domain/validate` | **none found** |
| [ ] | GET POST | `/api/settings/email` | session |
| [ ] | POST | `/api/settings/email/test` | session |
| [ ] | POST | `/api/share-folder` | session |
| [ ] | GET | `/api/shared-folder-structure/[sharedFolderId]` | **none found** |
| [ ] | GET | `/api/shared/preview/[shortUrl]` | **none found** |
| [ ] | GET | `/api/teams/[teamId]/access` | session |
| [ ] | DELETE GET POST | `/api/teams/[teamId]/buckets` | session |
| [ ] | DELETE PUT | `/api/teams/[teamId]/members/[userId]` | session |
| [ ] | POST | `/api/teams/[teamId]/members` | session |
| [ ] | DELETE PUT | `/api/teams/[teamId]` | session |
| [ ] | GET POST | `/api/teams` | session |
| [ ] | POST | `/api/update-folder-size` | **none found** |
| [ ] | GET | `/api/update-status` | session |
| [ ] | POST | `/api/upload-file/get-presigned-url` | session |
| [ ] | POST | `/api/upload-file` | **none found** |
| [ ] | POST | `/api/upload-file/team-presigned-url` | session |
| [ ] | GET | `/api/v1/buckets/[id]/files` | api key / session |
| [x] | GET | `/api/v1/buckets/[id]` | api key / session (same path and shape) |
| [x] | GET | `/api/v1/buckets` | api key / session (same path and shape) |
| [ ] | GET | `/api/v1/files/[id]/download` | api key / session |
| [ ] | DELETE PATCH | `/api/v1/files/[id]` | api key / session |
| [ ] | POST | `/api/v1/files/[id]/share` | api key / session |
| [ ] | POST | `/api/v1/files/upload-complete` | api key / session |
| [ ] | POST | `/api/v1/files/upload-request` | api key / session |
| [ ] | DELETE PATCH | `/api/v1/folders/[id]` | api key / session |
| [ ] | POST | `/api/v1/folders/[id]/share` | api key / session |
| [ ] | POST | `/api/v1/folders` | api key / session |
| [ ] | GET | `/api/v1/shared/[shortUrl]` | **none found** |
| [ ] | DELETE PATCH | `/api/webhooks/[webhookId]` | session |
| [ ] | POST | `/api/webhooks/[webhookId]/test` | session |
| [ ] | GET POST | `/api/webhooks` | session |

## v1 server actions now covered by v2 endpoints

v1 did much of its work in Next.js server actions (`src/lib/s3.ts`, `src/lib/dboperations.ts`) instead of routes:

| v1 action | v2 endpoint |
|---|---|
| `getAllBuckets`, `getTeamBuckets` | `GET /api/v2/buckets` (owned and team buckets, each with `access`) |
| `verifyS3Credentials` | `POST /api/v2/buckets/verify` |
| `addS3Credentials` | `POST /api/v2/buckets` (verifies first) |
| `verifyBucketUser` | `GET /api/v2/buckets/{id}` |
| `deleteCompleteBucket` | `DELETE /api/v2/buckets/{id}` |
| `getBucketDetails` (live size/count) | `GET /api/v2/buckets/{id}/usage` (capped, not on every list) |
| (new) edit endpoint/region/keys | `PATCH /api/v2/buckets/{id}` |
