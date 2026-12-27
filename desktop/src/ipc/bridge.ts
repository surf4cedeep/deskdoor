import { invoke } from "@tauri-apps/api/core";
import { listen, type UnlistenFn } from "@tauri-apps/api/event";
import type { CoreCommand, CoreEvent } from "./types";

let seq = 0;

type Pending = {
  resolve: (data: unknown) => void;
  reject: (err: Error) => void;
};

const pending = new Map<string, Pending>();
const subscribers = new Set<(ev: CoreEvent) => void>();
let initialized = false;

export async function initCoreBridge(): Promise<UnlistenFn> {
  if (!initialized) {
    initialized = true;
    const unlisten = await listen<string>("core-event", (event) => {
      try {
        const parsed = JSON.parse(event.payload) as CoreEvent;
        if (parsed.type === "cmd.result") {
          const p = pending.get(parsed.payload.reply_to);
          if (p) {
            pending.delete(parsed.payload.reply_to);
            if (parsed.payload.ok) p.resolve(parsed.payload.data);
            else p.reject(new Error(parsed.payload.error || "erro desconhecido"));
          }
        }
        subscribers.forEach((fn) => fn(parsed));
      } catch (err) {
        console.error("[bridge] NDJSON inválido:", err);
      }
    });

    // Sincroniza estado inicial caso o Go já tenha emitido core.ready antes do mount.
    await sendCommand("core.sync");
    return unlisten;
  }
  return () => {};
}

export function onCoreEvent(fn: (ev: CoreEvent) => void): () => void {
  subscribers.add(fn);
  return () => subscribers.delete(fn);
}

export async function sendCommand<T = unknown>(
  type: CoreCommand["type"],
  payload?: unknown
): Promise<T> {
  const id = `cmd_${++seq}`;
  const frame = payload !== undefined ? { id, type, payload } : { id, type };

  const promise = new Promise<T>((resolve, reject) => {
    pending.set(id, {
      resolve: resolve as (data: unknown) => void,
      reject,
    });
  });

  await invoke("send_core_command", { line: JSON.stringify(frame) });
  return promise;
}
