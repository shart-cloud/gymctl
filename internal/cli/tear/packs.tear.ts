import { mkdirSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { assert, choice, host, test } from "@anomaly/tear/mbt";
import { open, close, gym } from "./gym";

type Add = { op: "add"; name: string };
const packs = host<string, Add, string, string[]>({
  open() {
    const home = open();
    for (const name of ["red", "blue"]) {
      mkdirSync(join(home, name, "tasks"), { recursive: true });
    }
    // A populated registry widens the read/modify/write overlap without sleeps.
    mkdirSync(join(home, ".gym"));
    const packs = Array.from({ length: 128 }, (_, i) => ({
      name: "existing-" + i, path: join(home, "existing-" + i), kind: "local",
    }));
    writeFileSync(join(home, ".gym", "packs.yaml"), JSON.stringify({ version: 1, packs }));
    return home;
  },
  close,
  async act(home, a) {
    await gym(home, "pack", "add", "./" + a.name);
    return a.name;
  },
  async observe(home) {
    const list = JSON.parse(await gym(home, "pack", "list", "--json"));
    return (list ?? []).map((p: { binding: { name: string } }) => p.binding.name);
  },
});

export default test<Add, string[], { packs: typeof packs }>({
  id: "pack-registration",
  hosts: { packs },
  maxSteps: 8,
  concurrency: 2,
  state: () => [],
  choices: () => ["red", "blue"].map(name => choice<Add>({ op: "add", name })),
  act(w, a) { w.hosts.packs.send(a); },
  reply(w, sent) {
    if (!w.state.includes(sent.action.name)) w.state.push(sent.action.name);
  },
  check(w) {
    for (const name of w.state) {
      assert(w.snapshots.packs.includes(name), "registered-pack-retained", name);
    }
  },
});
