-- Test-only records using the Node-generated v1 compatibility fixtures.
INSERT INTO "User" ("id", "name", "email", "password", "isAdmin", "updatedAt")
VALUES ('upgrade-user', 'Upgrade Admin', 'upgrade@example.test',
  '$2a$10$u0AKWjyrVdl5bpzRBRVXmeP962iRap/Yoz0yvxJZaolfKldTW.pyO', true, now());
INSERT INTO "S3Credential" ("id", "userId", "accessKey", "secretKey", "bucket", "region", "provider", "endpointUrl", "updatedAt")
VALUES ('upgrade-bucket', 'upgrade-user',
  'enc:kFRVWfIMLtSGH1g8TFZQ1w==:5wQUGjmzMcbWO9BkWsLA4w==:cxJjfI1PRpjKqEuezEgv+WRygZE=',
  'enc:7pIDlm3Go+fdPScNXFTL/Q==:oK7x61rmR1yFybJE1kS9BA==:3all9dipHloLLjQIWbeWa9+CA4WO2DJgBh33bhQdjx/zuf8DfyE8eg==',
  'upgrade-bucket', 'us-east-1', 'MINIO', 'http://s3.example.test:9000', now());
INSERT INTO "File" ("id", "name", "type", "size", "s3Key", "userId", "s3CredentialId", "isShared", "updatedAt")
VALUES ('upgrade-file', 'old.txt', 'text/plain', '3', 'old.txt', 'upgrade-user', 'upgrade-bucket', true, now());
INSERT INTO "SharedFile" ("id", "fileId", "sharedById", "downloadUrl", "isSharedInfinitely", "updatedAt")
VALUES ('upgrade-share', 'upgrade-file', 'upgrade-user', 'old123', true, now());
INSERT INTO "ApiKey" ("id", "name", "hashedKey", "userId")
VALUES ('upgrade-key', 'Existing key', '073353a651d6e30d9b7e4e6893494f6ba8fa681a65d1d6371b3638aacf6b563a', 'upgrade-user');
