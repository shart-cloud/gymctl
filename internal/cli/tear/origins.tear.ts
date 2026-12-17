import { execFileSync } from "node:child_process";
import { mkdirSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { pathToFileURL } from "node:url";
import { assert, choice, host, test } from "@anomaly/tear/mbt";
import { open, close, gym } from "./gym";

type Add = { op: "add"; owner: string };
const owners = ["red", "blue"];
const packs = host<string, Add, string | null, null>({
  open() {
    const home = open();
    // Git rewrites both URLs to local repositories. No network is needed.
    writeFileSync(join(home, ".gitconfig"),
      `[url "${pathToFileURL(home)}/"]\n  insteadOf = https://packs.invalid/\n`);
    for (const owner of owners) {
      const cwd = join(home, owner, "labs");
      mkdirSync(join(cwd, "tasks"), { recursive: true });
      writeFileSync(join(cwd, "tasks", "marker"), owner);
      writeFileSync(join(cwd, "pack.yaml"),
        `apiVersion: gym.jerry.io/v1\nkind: Pack\nmetadata:\n  name: ${owner}\nspec:\n  tasksDir: tasks\n`);
      const git = (...args: string[]) => execFileSync("git", args, {
        cwd, env: { HOME: home, PATH: process.env.PATH },
      });
      git("init", "-q");
      git("add", ".");
      git("-c", "user.name=Tear", "-c", "user.email=test@example.invalid", "commit", "-qm", owner);
    }
    return home;
  },
  close,
  async act(home, a) {
    try {
      const result = await gym(home, "pack", "add", `https://packs.invalid/${a.owner}/labs`, "--json");
      return JSON.parse(result).manifest.metadata.name;
    } catch (err) {
      // Refusing a conflicting destination is valid. A successful add must match.
      if (err instanceof Error && err.message.includes("has a different origin")) return null;
      throw err;
    }
  },
  observe: () => null,
});

export default test<Add, undefined, { packs: typeof packs }>({
  id: "pack-origin",
  hosts: { packs },
  maxSteps: 6,
  choices: () => owners.map(owner => choice<Add>({ op: "add", owner })),
  act(w, a) { w.hosts.packs.send(a); },
  reply(_w, sent, name) {
    assert(name === null || name === sent.action.owner, "requested-pack-loaded",
      `requested ${sent.action.owner}, got ${name}`);
  },
});
