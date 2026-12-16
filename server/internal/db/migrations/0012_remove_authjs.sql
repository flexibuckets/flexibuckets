-- v2 uses auth_sessions. Existing password hashes remain on "User".
DROP TABLE IF EXISTS "Authenticator";
DROP TABLE IF EXISTS "Session";
DROP TABLE IF EXISTS "VerificationToken";
DROP TABLE IF EXISTS "Account";
