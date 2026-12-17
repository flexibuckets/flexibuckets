export type DeviceInfo = {
  id: string;
  name: string;
  platform: string;
  canRead: boolean;
  userEmail: string;
};

export type BrowseBucket = { id: string; name: string; permission: string };

export type WriteBucket = { id: string; name: string; prefixes: string[] | null };

export type Upload = {
  id: string;
  name: string;
  replace: boolean;
  size: number;
  mode: "single" | "multipart";
  partSize?: number;
  partCount?: number;
  url?: string;
  parts?: { number: number; url: string }[];
  uploaded?: { number: number; size: number }[];
};

export type Share = { token: string; expiresAt: string | null };

export type File = {
  id: string;
  bucketId: string;
  folderId: string | null;
  name: string;
  type: string;
  size: number;
  key: string;
  uploadedById: string;
  uploadedBy: string;
  share: Share | null;
  createdAt: string;
  updatedAt: string;
};

export type Folder = {
  id: string;
  bucketId: string;
  parentId: string | null;
  name: string;
  size: number;
  items: number;
  createdById: string;
  share: Share | null;
  createdAt: string;
  updatedAt: string;
};

export type Crumb = { id: string; name: string };

export type Listing = {
  bucket: { id: string; name: string; access: { role: string; permission: string } };
  folder: Folder | null;
  path: Crumb[];
  folders: Folder[];
  files: File[];
  /** Cursor for the next page of files; empty on the last page. */
  next: string;
};
