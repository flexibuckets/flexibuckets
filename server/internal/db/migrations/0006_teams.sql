-- Teams in v2 use v1's tables as they are. These audit actions are new.
ALTER TYPE "AuditAction" ADD VALUE IF NOT EXISTS 'TEAM_UPDATE';
ALTER TYPE "AuditAction" ADD VALUE IF NOT EXISTS 'TEAM_DELETE';

-- Members are listed per team, and a user's teams per user.
CREATE INDEX IF NOT EXISTS "TeamMember_teamId_idx" ON "TeamMember"("teamId");
