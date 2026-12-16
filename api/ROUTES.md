# v1 API route inventory

## Phase 4 device backup API

All paths below are relative to `/api/v2`. Management routes require a web session. Device routes accept only the device token issued during pairing, except for the public, rate-limited pairing exchange.

| Method and path | Purpose |
|---|---|
| `POST /devices/pairings` | Create a one-use code, valid for ten minutes. |
| `POST /device/pair` | Exchange `code`, `name` and `platform` for a device token. |
| `GET /devices` | List the user's devices, or all devices for an instance admin. |
| `DELETE /devices/{id}` | Revoke a device owned by the user or managed by an instance admin. |
| `PATCH /devices/{id}` | Instance admin sets `scope` to `null` for the user's writable buckets or an array of `{bucketId, prefixes}` entries. An empty array denies all writes. |
| `GET /devices/policies` | List bucket policies the user can manage. |
| `PUT /devices/policies/{id}` | Set `prefixes` to `null` for unrestricted folders, `[]` to deny writes, or an array of relative folder paths. Shared bucket policies require team owner or admin access, or instance admin access. |
| `GET /device/buckets` | List writable buckets and effective approved folders. |
| `POST /device/uploads` | Start an upload with `bucketId`, `path`, `size` and optional `type`. |
| `GET /device/uploads/{id}` | Read the device's upload checkpoint and uploaded parts. |
| `POST /device/uploads/{id}/sign` | Request fresh URLs with a `parts` array. An empty array signs a single upload. |
| `POST /device/uploads/{id}/complete` | Finish the upload and return its ETag. |
| `DELETE /device/uploads/{id}` | Abort the device's upload. |

Device writes are checked against current bucket permissions, the bucket policy and the device scope at each API call. The client uploads bytes directly to the signed storage URLs. Issued URLs remain valid until their expiry.

Every v1 route the Go server must cover in Phase 1. Generated from `src/app/api/**/route.ts`. Tick a row when its v2 handler and test land.

Auth column: **session** = calls `auth()`; **api key / session** = `getRequestUser` (Bearer key or session); **none found** = no auth call in the route file. Review each of those before porting: some are meant to be public (share links, public upload, health), others may be gaps.

> **v1 security gaps found while building this list (Dec 2026).** `src/middleware.ts` excludes `/api`, so these routes have no auth at all:
> - `POST /api/settings/domain` lets anyone change the instance domain and, in server mode, rewrite the Traefik config.
> - `POST /api/upload-file` takes `userId` and `s3CredentialId` from form fields, so anyone can write to another user's bucket and quota.
> - `POST /api/update-folder-size`, `POST /api/get-parent-key` and `POST /api/buckets/check-limit` are unauthenticated too.
> - `DELETE /api/buckets/[id]` checks the session but not ownership, so any signed-in user can delete any bucket by id. Audit every `[id]` route for this.
>
> - `POST /api/download-shared-items` takes any `subFolderId`/`selectedItems` without checking they are inside the shared folder, so any folder link can download any folder (v2 checks every id against the shared tree).
> - `POST /api/teams/[teamId]/buckets` lets any team admin attach any bucket by id, including other people's (v2: only the bucket's owner can share it).
> - `DELETE /api/teams/[teamId]` fails, because `TeamMember` rows don't cascade (v2 removes them first).
> - `POST /api/public-upload/submit/[token]` writes `folder/<original name>`, so an uploader can overwrite any file of that name there, and it checks only the size the browser declares (v2: never overwrites, and checks the size that arrived in S3).
> - v1 API keys had full access and never expired, and regenerating one wrote no audit row. v2 keys can be read-only or expire, every change is audited, and a key can't manage keys.
> - Webhooks: `GET /api/webhooks` returned every signing secret despite the UI saying it is shown once; secrets were stored in plain text; a webhook could target any address, including cloud metadata and the server's own network; a failed delivery was dropped with no retry or log. v2: secrets encrypted and shown only on create/rotate, link-local always blocked and private addresses only with `WEBHOOK_ALLOW_PRIVATE=true`, six attempts over ~9 hours, a 30-day delivery log, and the webhook turns itself off after 5 deliveries fail in a row. Headers and body stay v1-compatible.
> - `GET /api/settings/email` sent the decrypted SMTP password and Resend API key to the browser. v2 reports only whether one is saved. v1 had no password reset at all; v2 adds `POST /api/v2/auth/password/forgot`, `.../reset` and `PUT /api/v2/auth/password`, plus `flexibuckets reset-password <email>` for installs without email.
> - Share tokens are 6 characters from `Math.random()` (v2: 22 random characters; old tokens keep working, and unknown-token lookups are rate-limited per IP).
>
> These will not be patched in v1, because v2 replaces it. v2 handlers must require a session (admin for settings) and check ownership or team permission on every id they touch.

| Done | Methods | v1 path | Auth |
|---|---|---|---|
| [x] | POST | `/api/api-keys/[id]/regenerate` → `POST /api/v2/api-keys/{id}/regenerate` | session only (API keys get 403) |
| [x] | DELETE | `/api/api-keys/[id]` → `DELETE /api/v2/api-keys/{id}` (`PATCH` renames or sets `expiresAt`) | session only |
| [x] | GET POST | `/api/api-keys` → `GET POST /api/v2/api-keys` (`readOnly`, `expiresAt`; 50 keys at most) | session only |
| [x] | GET | `/api/audit-logs` → `GET /api/v2/audit-logs` (yours; team owners and admins see their team's with `teamId`; instance admins `all=1`; others' IPs hidden) | session or key |
| [x] | GET POST | `/api/auth/[...nextauth]` | replaced by v2 sessions (Auth.js removed) |
| [x] | POST | `/api/auth/register` → `/api/v2/auth/register` | public (first user is admin, then needs allowSignups) |
| [x] | POST | `/api/auth/signin` → `/api/v2/auth/login` (+ `logout`, `me`, `setup`) | public, rate-limited |
| [x] | POST | `/api/backup/export` → `POST /api/v2/admin/backup/export` (same file format; adds file, folder and share records; keyword ≥ 12 chars) | admin session |
| [x] | POST | `/api/backup/import` → `POST /api/v2/admin/backup/import` (reads v1 backups; one transaction; secrets re-encrypted with this server's key) | admin session |
| [x] | DELETE | `/api/buckets/[id]` → `DELETE /api/v2/buckets/{id}` | owner only; disconnects, never deletes objects |
| [x] | POST | `/api/buckets/check-limit` → limit enforced in `POST /api/v2/buckets` (`MAX_BUCKETS_PER_USER`) | session or API key |
| [x] | POST | `/api/buckets/cors` → `POST /api/v2/buckets/{id}/cors` | owner only |
| [x] | GET POST | `/api/buckets/import-objects` → `POST /api/v2/buckets/{id}/import` | full access; skips known keys, so it can be re-run |
| [x] | GET | `/api/check-updates` → `GET /api/v2/admin/updates?force=1` | admin |
| [x] | POST | `/api/delete-file` → `DELETE /api/v2/files/{id}` (to the trash; `?permanent=1` for good) | full access, or read-write on your own upload |
| [x] | POST | `/api/delete-shared-file` → `DELETE /api/v2/{files,folders}/{id}/share` | the link's maker, or full access |
| [x] | GET | `/api/dns/check` → `POST /api/v2/settings/domain/check` (DNS, `SERVER_IP`, and whether the domain really reaches this server) | admin session |
| [x] | GET | `/api/download-folder/[folderId]` → `GET /api/v2/folders/{id}/zip` | read access; streamed, not built in memory |
| [x] | POST | `/api/download-shared-items` → `GET /api/v2/public/shares/{token}/download?fileId=` and `/zip?folderId=` | token; items must be inside the shared folder |
| [x] | GET | `/api/download/[shortUrl]` | token (same path; redirects to S3 instead of streaming) |
| [x] | GET | `/api/download/user-file/[fileid]` → `GET /api/v2/files/{id}/download` (`?redirect=1`, `?inline=1`) | read access |
| [x] | POST | `/api/execute-update` → not ported: it needed the Docker socket in the app (root on the host). `GET /api/v2/admin/updates` says how to update | — |
| [x] | GET | `/api/files/[id]` → `GET /api/v2/files/{id}` | read access |
| [x] | POST | `/api/files/team` → `POST /api/v2/buckets/{id}/uploads` (team buckets use the same endpoint) | read-write |
| [x] | POST | `/api/get-parent-key` → not needed: the server builds object keys | — |
| [x] | GET | `/api/health` → same path and `GET /api/v2/health` (status, database, version only); details at `GET /api/v2/admin/health` | public / admin |
| [x] | DELETE | `/api/public-upload-links/[linkId]` → `DELETE /api/v2/upload-links/{id}` (`PATCH` edits limits, expiry, `disabled`) | the link's maker, or full access to the bucket |
| [x] | GET POST | `/api/public-upload-links` → `GET /api/v2/upload-links`, `POST /api/v2/buckets/{id}/upload-links` | read-write on the bucket |
| [x] | GET | `/api/public-upload/info/[token]` | token (same path and shape); v2: `GET /api/v2/public/upload-links/{token}` |
| [x] | POST | `/api/public-upload/submit/[token]` → `POST /api/v2/public/upload-links/{token}/uploads` → PUT to S3 → `.../uploads/{id}/complete` (also `GET`, `sign`, `DELETE` to resume or cancel) | token |
| [x] | POST | `/api/refresh-expiring-shares` → not needed: links without an expiry never expire in v2 | — |
| [x] | GET | `/api/session` → `GET /api/v2/auth/me` | session or key |
| [x] | GET POST | `/api/settings/domain` → `GET PUT DELETE /api/v2/settings/domain` (overrides `PUBLIC_URL`; writes the bundled Traefik's route when `TRAEFIK_DYNAMIC_DIR` is set; adds the new origin to every bucket's CORS rule, keeping old ones; `POST /api/v2/settings/domain/cors-sync` reruns it) | admin session |
| [x] | POST | `/api/settings/domain/validate` → `PUT` validates; `POST /api/v2/settings/domain/check` tests it first | admin session |
| [x] | GET POST | `/api/settings/email` → `GET PUT DELETE /api/v2/settings/email` | admin session; secrets never returned |
| [x] | POST | `/api/settings/email/test` → `POST /api/v2/settings/email/test` (`to` defaults to the admin) | admin session |
| [x] | POST | `/api/share-folder` → `PUT /api/v2/folders/{id}/share` | read-write |
| [x] | GET | `/api/shared-folder-structure/[sharedFolderId]` → `GET /api/v2/public/shares/{token}/items?folderId=` (paged, one level) | token |
| [x] | GET | `/api/shared/preview/[shortUrl]` → `GET /api/v2/public/shares/{token}/download?inline=1` | token |
| [x] | GET | `/api/teams/[teamId]/access` → `GET /api/v2/teams/{id}` (`myRole`; non-members get 404) | member |
| [x] | DELETE GET POST | `/api/teams/[teamId]/buckets` → `PUT`/`DELETE /api/v2/teams/{id}/buckets/{bucketId}`; list in `GET /api/v2/teams/{id}` | share: the bucket's owner, who manages the team; remove: bucket owner or team admin |
| [x] | DELETE PUT | `/api/teams/[teamId]/members/[userId]` → `PATCH`/`DELETE /api/v2/teams/{id}/members/{userId}`, `POST /api/v2/teams/{id}/leave` | admin (only the owner demotes or removes admins; `OWNER` hands the team over) |
| [x] | POST | `/api/teams/[teamId]/members` → `POST /api/v2/teams/{id}/members` (`email`, `role`) | admin |
| [x] | DELETE PUT | `/api/teams/[teamId]` → `PATCH`/`DELETE /api/v2/teams/{id}` | edit: admin; delete: owner |
| [x] | GET POST | `/api/teams` → `GET`/`POST /api/v2/teams` | signed in |
| [x] | POST | `/api/update-folder-size` → not needed: sizes are kept by the server in the same transaction | — |
| [x] | GET | `/api/update-status` → `GET /api/v2/admin/updates` (cached an hour; `UPDATE_CHECK=false` turns it off) | admin |
| [x] | POST | `/api/upload-file/get-presigned-url` → `POST /api/v2/buckets/{id}/uploads` | read-write; keys never reach the browser |
| [x] | POST | `/api/upload-file` → `POST /api/v2/buckets/{id}/uploads` (bytes go to S3, not through the server) | read-write |
| [x] | POST | `/api/upload-file/team-presigned-url` → `POST /api/v2/buckets/{id}/uploads` | read-write |
| [x] | GET | `/api/v1/buckets/[id]/files` | api key / session (same path and shape) |
| [x] | GET | `/api/v1/buckets/[id]` | api key / session (same path and shape) |
| [x] | GET | `/api/v1/buckets` | api key / session (same path and shape) |
| [x] | GET | `/api/v1/files/[id]/download` | api key / session (same path and shape) |
| [x] | DELETE PATCH | `/api/v1/files/[id]` | api key / session (same path and shape) |
| [x] | POST | `/api/v1/files/[id]/share` | api key / session (same shape; `isInfinite` now means no expiry) |
| [x] | POST | `/api/v1/files/upload-complete` | api key / session (same path and shape) |
| [x] | POST | `/api/v1/files/upload-request` | api key / session (same shape; single PUT up to 5 GiB) |
| [x] | DELETE PATCH | `/api/v1/folders/[id]` | api key / session (same path and shape) |
| [x] | POST | `/api/v1/folders/[id]/share` | api key / session (same shape) |
| [x] | POST | `/api/v1/folders` | api key / session (find-or-create, as v1) |
| [x] | GET | `/api/v1/shared/[shortUrl]` | token (same shape; unknown or expired links are 404, not 200 `null`) |
| [x] | DELETE PATCH | `/api/webhooks/[webhookId]` → `DELETE PATCH /api/v2/webhooks/{id}` (PATCH: url, events, description, enabled) | session only |
| [x] | POST | `/api/webhooks/[webhookId]/test` → `POST /api/v2/webhooks/{id}/test` | session only |
| [x] | GET POST | `/api/webhooks` → `GET POST /api/v2/webhooks`; new: `rotate-secret`, `deliveries`, `deliveries/{id}/redeliver`, `GET /api/v2/webhooks/events` | session only (API keys get 403) |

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
| `getBucketFiles`, `getTeamBucketFiles`, `getFolderContents`, `getBreadcrumbsLinks` | `GET /api/v2/buckets/{id}/items?folderId=` (paged, with `path`) |
| (search box) | `GET /api/v2/buckets/{id}/search?q=` (whole bucket) |
| `createFolder` | `POST /api/v2/buckets/{id}/folders` (`name`, or `path` to create `a/b/c` as needed) |
| `updateFolderName`, (new) move folder | `PATCH /api/v2/folders/{id}` (`name`, `parentId`) |
| `deleteFolder` | `DELETE /api/v2/folders/{id}`: moves it to the trash; `?permanent=1` deletes for good (207 lists files whose objects could not be deleted; they stay in the trash) |
| `renameFile`, `moveFile` | `PATCH /api/v2/files/{id}` (`name`, `folderId`); the object key stays the same |
| `deleteFile`, `deleteTeamFile` | `DELETE /api/v2/files/{id}` (trash, or `?permanent=1`) |
| (new) trash | `GET /api/v2/buckets/{id}/trash` (yours, or everything with full access), `POST /api/v2/trash/{files,folders}/{id}/restore`, `DELETE /api/v2/trash/{files,folders}/{id}`, `DELETE /api/v2/buckets/{id}/trash` (empty, full access). Items are purged after `TRASH_RETENTION` (default 30d; `0` turns the trash off). v1 `DELETE /api/v1/files/{id}` and `/api/v1/folders/{id}` also go to the trash. |
| `createManyFiles`, `uploadFile`, `handleTeamFileUpload` | `POST /api/v2/buckets/{id}/uploads` → PUT to S3 → `POST /api/v2/uploads/{id}/complete` |
| (new) resumable large uploads | `GET /api/v2/uploads/{id}` (parts already uploaded), `POST /api/v2/uploads/{id}/sign`, `DELETE /api/v2/uploads/{id}` |
| `importExistingBucketObjects` | `POST /api/v2/buckets/{id}/import` |
| `shareFile`, `shareFolder` | `PUT /api/v2/{files,folders}/{id}/share` (`expiresAt`, or `null` for never) |
| `getSharedFiles` | `GET /api/v2/shares` |
| `getSharedFileInfo`, `getSharedFolderInfo` | `GET /api/v2/public/shares/{token}` |
| join a team by invite code (`joinTeamByInviteCode`, `handleTeamJoinRequest`) | `GET /api/v2/invites/{code}`, `POST /api/v2/invites/{code}/join`; admins `POST /api/v2/teams/{id}/requests/{requestId}/{accept,decline}` |
| `generateTeamInviteLink` | `POST /api/v2/teams/{id}/invite-code` (new code), `DELETE` (turn joining by code off) |
| `removeTeamMemberFiles` | not ported: removing someone keeps their uploads in the team's buckets |
| team member limits (`maxMembers`, `teamMaxMembers`) | not enforced: a self-hosted instance has no plan limits |
| `getUserUsage`, `getUserBucketCount`, `getUserFileCount`, `getUserFolderCount` | `GET /api/v2/stats` (counted from rows; per-bucket breakdown) and, for admins, `GET /api/v2/admin/stats` |
| `toggleSignupAccess`, `getSignupStatus` | `GET PATCH /api/v2/settings` (`allowSignups`; admin session) |
| (new) edit your name | `PATCH /api/v2/auth/me` |
| upload link page `/upload/[token]` | web UI page `/u/{token}` (Phase 2); the old path must redirect there. Limits: `maxFileSize` is per file in v2 (v1: per submission), 0 for none |
| share pages `/shared/[shorturl]`, `/shared/folder/[shorturl]` | web UI page `/s/{token}` (Phase 2); the old page paths must redirect there |
