// The store package is a staged copy of the source tree, not the tree itself: Chrome's store has no
// "pt" listing language, only pt_BR and pt_PT, so the package carries both beside "pt" (D2HTML-0289).
import { cp, mkdir, rm } from "node:fs/promises";
import { join } from "node:path";

// Source locale folder -> extra folders of the package that carry the same messages. "pt" stays:
// the interface-language override reads _locales/pt at run time, and it is the only source file.
export const LOCALE_ALIASES = { pt: ["pt_BR", "pt_PT"] };

export async function stagePackage(root, stage, entries) {
  await rm(stage, { recursive: true, force: true });
  await mkdir(stage, { recursive: true });
  for (const entry of entries) await cp(join(root, entry), join(stage, entry), { recursive: true });
  for (const [source, aliases] of Object.entries(LOCALE_ALIASES)) {
    for (const alias of aliases) {
      await cp(join(root, "_locales", source), join(stage, "_locales", alias), { recursive: true });
    }
  }
}
