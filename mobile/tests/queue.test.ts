import { AppState } from "react-native";
import { waitFor } from "@testing-library/react-native";
import type { Client } from "../src/api/client";
import { TransferQueue } from "../src/features/queue";

jest.mock("expo-sqlite", () => {
  const { DatabaseSync } = require("node:sqlite");
  const db = new DatabaseSync(":memory:");
  return {
    openDatabaseSync: () => ({
      execSync: (sql: string) => db.exec(sql),
      getFirstSync: (sql: string, ...args: unknown[]) => db.prepare(sql).get(...args),
      getAllSync: (sql: string, ...args: unknown[]) => db.prepare(sql).all(...args),
      runSync: (sql: string, ...args: unknown[]) => db.prepare(sql).run(...args),
    }),
  };
});
const mockStat = jest.fn();
const mockChildren = jest.fn();
const mockPut = jest.fn();
jest.mock("../src/features/phone-files", () => ({
  phone: {
    stat: (uri: string) => mockStat(uri),
    children: (uri: string) => mockChildren(uri),
    put: () => mockPut(),
    cancel: jest.fn(), addListener: () => ({ remove: jest.fn() }),
  },
}));

const source = { uri: "content://test/doc", name: "notes.txt", type: "text/plain", size: 23, modified: 5, directory: false };
const folder = { uri: "content://test/dir", name: "Work", bucket: "b1", bucketName: "Demo", folder: "Documents" };
const api = {
  startUpload: jest.fn(async () => ({ id: "u", url: "private-url", size: 23, mode: "single", replace: false })),
  complete: jest.fn(async () => ({ name: "notes.txt" })),
};
const open = (id: string) => new TransferQueue(id, api as unknown as Client, () => false, jest.fn());
const cleanup: (() => void)[] = [];
afterEach(() => { cleanup.splice(0).forEach(stop => stop()); });

beforeEach(() => {
  jest.clearAllMocks();
  AppState.currentState = "active";
  mockStat.mockResolvedValue(source);
  mockChildren.mockResolvedValue([source]);
  mockPut.mockResolvedValue(200);
});

test("scans nested folders, skips unchanged files after restart, replaces edits and ignores deletions", async () => {
  mockChildren.mockImplementation(async uri => uri === folder.uri
    ? [{ uri: "content://test/nested", name: "Nested", directory: true }] : [source]);
  const q = open("device1");
  const stop = q.start();
  cleanup.push(stop);
  q.addMapping(folder);
  await waitFor(() => expect(q.page(1)[0]?.state).toBe("done"));
  expect(api.startUpload).toHaveBeenCalledWith("b1", "Documents/Nested/notes.txt", 23, "text/plain");
  expect(JSON.stringify(q.page(1))).not.toContain("private-url");
  stop();
  const resumed = open("device1");
  const finish = resumed.start();
  cleanup.push(finish);
  await waitFor(() => expect(resumed.scanning.size).toBe(0));
  expect(api.startUpload).toHaveBeenCalledTimes(1);
  const changed = { ...source, modified: 6 };
  mockChildren.mockImplementation(async uri => uri === folder.uri
    ? [{ uri: "content://test/nested", name: "Nested", directory: true }] : [changed]);
  mockStat.mockResolvedValue(changed);
  await resumed.scan(resumed.maps[0]);
  await waitFor(() => expect(api.complete).toHaveBeenCalledTimes(2));
  mockChildren.mockResolvedValue([]);
  await resumed.scan(resumed.maps[0]);
  expect(resumed.page(5)).toHaveLength(2);
  expect(open("other-device").page(5)).toEqual([]);
  finish();
});

test("pausing a mapping stops scans, and removal leaves completed copies alone", async () => {
  const q = open("device2");
  const stop = q.start();
  cleanup.push(stop);
  q.addMapping(folder);
  await waitFor(() => expect(q.page(1)[0]?.state).toBe("done"));
  const map = q.maps[0];
  q.pauseMap(map);
  await q.scan(map);
  expect(mockChildren).toHaveBeenCalledTimes(1);
  q.remove(map);
  expect(q.maps).toHaveLength(0);
  expect(q.page(1)[0].state).toBe("done");
  stop();
});

test("a badly named file is skipped and counted, and the rest still back up", async () => {
  const bad = { ...source, uri: "content://test/bad", name: "trailing " };
  mockChildren.mockResolvedValue([bad, source]);
  const q = open("device3");
  cleanup.push(q.start());
  q.addMapping(folder);
  await waitFor(() => expect(q.page(1)[0]?.state).toBe("done"));
  await waitFor(() => expect(q.scanning.size).toBe(0));
  expect(q.maps[0].error).toBeUndefined();
  expect(q.maps[0].skipped).toBe(1);
  expect(api.startUpload).toHaveBeenCalledTimes(1);
  expect(api.startUpload).toHaveBeenCalledWith("b1", "Documents/notes.txt", 23, "text/plain");
});

test("a newer edit replaces a queued older one for the same path", async () => {
  const q = open("device4");
  q.enqueue(source, "b1", "Documents/notes.txt", "m1");
  q.enqueue({ ...source, modified: 9 }, "b1", "Documents/notes.txt", "m1");
  expect(q.page(5)).toHaveLength(1);
  expect(q.page(5)[0].source?.modified).toBe(9);
});
