import { AppState } from "react-native";
import { openDatabaseSync } from "expo-sqlite";
import { File } from "expo-file-system";
import { ApiError, type Client } from "../api/client";
import type { File as RemoteFile } from "../api/types";
import { relativePath, uploadCopy, validFolder, type Source } from "../domain/transfers";
import { StorageRefused, StorageUnreachable, downloadErrorCopy, downloadFile, hasSpaceFor } from "./download";
import { isReadOff, READ_OFF_COPY, isOutdatedServer, OUTDATED_COPY } from "./query-error";
import { phone } from "./phone-files";

export type Mapping = {
  id: string; uri: string; name: string; bucket: string; bucketName: string; folder: string;
  paused: boolean; last?: number; error?: string;
  skipped?: number; // files whose names can't be stored, from the last scan
};
export type Job = {
  id: string; name: string; size: number; type: string; path: string; bucket: string;
  state: "waiting" | "working" | "paused" | "error" | "done"; done: number;
  remote?: string; local?: string; saved?: boolean; error?: string; source?: Source;
  mapping?: string; uploadId?: string;
};

let sequence = 0;
const newId = () => Date.now() + "-" + (++sequence);
export function failure(e: unknown) {
  if (isReadOff(e)) return READ_OFF_COPY;
  if (isOutdatedServer(e)) return OUTDATED_COPY;
  if (e instanceof ApiError) return e.message;
  return "Check your connection and the phone’s access to the selected file or folder.";
}

// Each pairing has its own persistent queue. Never serialize bearer tokens or storage URLs.
export class TransferQueue {
  private db = openDatabaseSync("transfers.db");
  private running = false;
  private active = false;
  private abort?: AbortController;
  private current?: Job;
  private listeners = new Set<() => void>();
  private revision = 0;
  maps: Mapping[] = [];
  scanning = new Set<string>();

  constructor(private owner: string, private client: Client, private guard: (e: unknown) => boolean,
    private refresh: (bucket: string) => void) {
    this.db.execSync(`CREATE TABLE IF NOT EXISTS transfers (
      id TEXT PRIMARY KEY, owner TEXT, state TEXT, mapping TEXT, fingerprint TEXT, data TEXT);
      CREATE INDEX IF NOT EXISTS by_state ON transfers(owner,state);
      CREATE INDEX IF NOT EXISTS by_file ON transfers(owner,mapping,fingerprint);
      CREATE TABLE IF NOT EXISTS mappings (id TEXT PRIMARY KEY, owner TEXT, data TEXT);`);
    this.db.runSync("UPDATE transfers SET state='waiting' WHERE owner=? AND state='working'", owner);
    this.maps = this.db.getAllSync<{data:string}>("SELECT data FROM mappings WHERE owner=? ORDER BY rowid DESC", owner)
      .map(r => JSON.parse(r.data));
  }

  subscribe = (listener: () => void) => {
    this.listeners.add(listener);
    return () => { this.listeners.delete(listener); };
  };
  snapshot = () => this.revision;
  private notify() {
    this.revision++;
    this.listeners.forEach(fn => fn());
  }
  get pending() {
    return this.db.getFirstSync<{n:number}>("SELECT count(*) n FROM transfers WHERE owner=? AND state IN ('working','waiting')", this.owner)?.n ?? 0;
  }
  page(limit: number) {
    return this.db.getAllSync<{data:string;state:Job["state"]}>(`SELECT data,state FROM transfers WHERE owner=?
      ORDER BY CASE state WHEN 'working' THEN 0 WHEN 'error' THEN 1 WHEN 'waiting' THEN 2 WHEN 'paused' THEN 3 ELSE 4 END, rowid DESC LIMIT ?`,
      this.owner, limit).map(row => {
        const job: Job = JSON.parse(row.data);
        job.state = row.state;
        return job.id === this.current?.id ? { ...this.current } : job;
      });
  }
  private save(job: Job, fingerprint = "") {
    this.db.runSync(`INSERT INTO transfers(id,owner,state,mapping,fingerprint,data) VALUES(?,?,?,?,?,?)
      ON CONFLICT(id) DO UPDATE SET state=excluded.state,data=excluded.data`,
      job.id, this.owner, job.state, job.mapping ?? "", fingerprint, JSON.stringify(job));
    this.notify();
  }
  private saveMap(map: Mapping) {
    this.db.runSync("INSERT OR REPLACE INTO mappings VALUES(?,?,?)", map.id, this.owner, JSON.stringify(map));
    this.notify();
  }
  addMapping(map: Omit<Mapping, "id" | "paused">) {
    if (this.maps.some(m => m.uri === map.uri && m.bucket === map.bucket && m.folder === map.folder))
      throw new Error("This folder is already set up.");
    const item = { ...map, id: newId(), paused: false };
    this.maps.unshift(item);
    this.saveMap(item);
    void this.scan(item);
  }
  pauseMap(map: Mapping) {
    map.paused = !map.paused;
    this.saveMap(map);
    if (map.paused && this.current?.mapping === map.id) this.pause(this.current);
    this.db.runSync("UPDATE transfers SET state=? WHERE owner=? AND mapping=? AND state=?",
      map.paused ? "paused" : "waiting", this.owner, map.id, map.paused ? "waiting" : "paused");
    this.notify();
    if (!map.paused) { void this.scan(map); void this.pump(); }
  }
  remove(map: Mapping) {
    if (!map.paused) this.pauseMap(map);
    this.maps = this.maps.filter(m => m.id !== map.id);
    this.db.runSync("DELETE FROM mappings WHERE owner=? AND id=?", this.owner, map.id);
    this.db.runSync("DELETE FROM transfers WHERE owner=? AND mapping=? AND state!='done'", this.owner, map.id);
    this.notify();
  }
  async scan(map: Mapping) {
    if (!this.active || map.paused || this.scanning.has(map.id)) return;
    this.scanning.add(map.id);
    map.error = undefined;
    let skipped = 0;
    this.notify();
    try {
      const dirs = [{ uri: map.uri, path: map.folder }];
      const seen = new Set<string>();
      while (dirs.length) {
        const dir = dirs.pop()!;
        if (seen.has(dir.uri)) continue;
        seen.add(dir.uri);
        const entries = await phone.children(dir.uri);
        for (const [index, entry] of entries.entries()) {
          if (index % 40 === 0) await new Promise(resolve => setTimeout(resolve, 0));
          if (!this.active || map.paused || !this.maps.includes(map)) return;
          // One unusable name must not stop the rest of the folder from backing up.
          if (!entry.name || entry.name.includes("/") || !validFolder(entry.name)) { skipped++; continue; }
          const path = relativePath(dir.path, entry.name);
          if (entry.directory) dirs.push({ uri: entry.uri, path });
          else this.enqueue(entry, map.bucket, path, map.id);
        }
      }
      map.last = Date.now();
      map.skipped = skipped;
    } catch {
      map.error = "Can’t read this folder. Check access or select it again.";
    } finally {
      this.scanning.delete(map.id);
      if (this.maps.includes(map)) this.saveMap(map);
      void this.pump();
    }
  }

  enqueue(source: Source, bucket: string, path: string, mapping?: string) {
    const fingerprint = JSON.stringify([source.uri, path, source.size, source.modified]);
    if (mapping && this.db.getFirstSync("SELECT 1 FROM transfers WHERE owner=? AND mapping=? AND fingerprint=?",
      this.owner, mapping, fingerprint)) return;
    if (mapping) {
      // A newer version supersedes any not-yet-uploaded older one at the same path.
      for (const row of this.db.getAllSync<{ data: string }>(
        "SELECT data FROM transfers WHERE owner=? AND mapping=? AND state IN ('waiting','error','paused')", this.owner, mapping)) {
        const old: Job = JSON.parse(row.data);
        if (old.path === path && old.id !== this.current?.id) {
          if (old.uploadId) void this.client.abort(old.uploadId).catch(() => undefined);
          this.db.runSync("DELETE FROM transfers WHERE id=?", old.id);
        }
      }
    }
    this.save({ id: newId(), source, bucket, mapping, path, name: source.name, type: source.type || "",
      size: source.size, state: "waiting", done: 0 }, fingerprint);
    if (!mapping) void this.pump();
  }

  download(file: RemoteFile) {
    this.save({ id: newId(), name: file.name, type: file.type, remote: file.id, bucket: file.bucketId,
      path: file.name, size: file.size, state: "waiting", done: 0 });
    void this.pump();
  }
  pause(job: Job) {
    if (this.current?.id === job.id) {
      job = this.current;
      this.abort?.abort();
      phone.cancel(job.id);
    }
    job.state = "paused";
    this.save(job);
  }
  retry(job: Job) {
    if (this.maps.some(m => m.id === job.mapping && m.paused)) return;
    this.save({ ...job, state: "waiting", error: undefined });
    void this.pump();
  }
  start() {
    this.active = true;
    const resume = () => {
      if (AppState.currentState !== "active") return;
      void this.pump();
      for (const map of this.maps) void this.scan(map);
    };
    resume();
    const timer = setInterval(resume, 60000);
    const sub = AppState.addEventListener("change", state => { if (state === "active") resume(); });
    return () => {
      this.active = false;
      clearInterval(timer);
      sub.remove();
      this.abort?.abort();
      if (this.current) phone.cancel(this.current.id);
    };
  }
  private async pump() {
    if (!this.active || this.running || AppState.currentState !== "active") return;
    this.running = true;
    try {
      while (this.active && AppState.currentState === "active") {
        const row = this.db.getFirstSync<{data:string}>(
          "SELECT data FROM transfers WHERE owner=? AND state='waiting' ORDER BY rowid LIMIT 1", this.owner);
        if (!row) break;
        const job: Job = JSON.parse(row.data);
        this.current = job;
        const abort = this.abort = new AbortController();
        const check = () => { if (abort.signal.aborted || !this.active) throw new Error("Paused"); };
        const progress = (done: number) => {
          if (!abort.signal.aborted) { job.done = done; this.notify(); }
        };
        job.state = "working";
        job.done = 0;
        this.save(job);
        try {
          if (job.source) {
            const source = job.source;
            const file = await uploadCopy(this.client, { ...job, source, replace: !!job.mapping }, {
              check, progress, stat: uri => phone.stat(uri),
              checkpoint: id => { job.uploadId = id; this.save(job); },
              put: async (url, start, size, base) => {
                const sub = phone.addListener("progress", e => { if (e.id === job.id) progress(base + e.bytes); });
                try { return await phone.put(job.id, source.uri, url, start, size); }
                finally { sub.remove(); }
              },
            });
            job.name = file.name;
            this.refresh(job.bucket);
          } else {
            if (!hasSpaceFor(job.size * 2)) throw new Error("Not enough free space on this phone");
            const { url } = await this.client.download(job.remote!);
            check();
            const { uri } = await downloadFile(url, job.name, progress, { id: job.id, signal: abort.signal });
            check();
            job.local = uri;
            const saved = await phone.saveDownload(uri, new File(uri).name, job.type || "application/octet-stream");
            job.saved = saved !== uri;
          }
          job.state = "done";
          job.done = job.size;
        } catch (e) {
          if (abort.signal.aborted || this.guard(e)) continue;
          job.state = "error";
          job.error = e instanceof StorageRefused || e instanceof StorageUnreachable ? downloadErrorCopy(e, "")
            : e instanceof Error && e.constructor === Error ? e.message : failure(e);
        } finally {
          this.current = undefined;
          if (this.active && !abort.signal.aborted) this.save(job);
        }
      }
    } finally { this.running = false; }
  }
}
