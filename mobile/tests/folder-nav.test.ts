import { folderNav } from "../src/domain/folder-nav";

const path = [
  { id: "f1", name: "Photos" },
  { id: "f2", name: "2026" },
];

test("stays put on the folder already open", () => {
  expect(folderNav(undefined, undefined, [])).toEqual({ kind: "stay" });
  expect(folderNav("f2", "f2", path)).toEqual({ kind: "stay" });
});

test("pushes a subfolder so Back goes up one level", () => {
  expect(folderNav(undefined, "f1", [])).toEqual({ kind: "push" });
  expect(folderNav("f2", "f3", path)).toEqual({ kind: "push" });
});

test("goes back the right number of levels to a parent or the bucket root", () => {
  expect(folderNav("f2", "f1", path)).toEqual({ kind: "back", levels: 1 });
  expect(folderNav("f2", undefined, path)).toEqual({ kind: "back", levels: 2 });
  expect(folderNav("f1", undefined, [path[0]])).toEqual({ kind: "back", levels: 1 });
});
