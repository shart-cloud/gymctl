import { fileURLToPath } from "node:url";
import { execFile } from "node:child_process";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { promisify } from "node:util";

const run = promisify(execFile);
const binary = fileURLToPath(new URL("../../../build/gymctl", import.meta.url));

export function open() {
  return mkdtempSync(join(tmpdir(), "gymctl-tear-"));
}

export function close(home: string) {
  rmSync(home, { recursive: true, force: true });
}

export async function gym(home: string, ...args: string[]) {
  const { stdout } = await run(binary, args, {
    cwd: home, env: { HOME: home, PATH: process.env.PATH },
  });
  return stdout;
}
