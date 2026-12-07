# docs/

The public-facing engineering docs: things a reader outside a single work session needs - the parity
contract and the method behind the spec skills. The **cross-project contracts** other products build
against - the image-translate CLI contract, the OCR overlay mechanism and the overlay's own function
contract - live in the shared contracts catalog, not here (local maintainer checkouts keep contract pointers
in `docs/contracts/`, local planning specs in `DEV/plan/`, engineering logs under `DEV/`, and agent rules in
root `AGENTS.md` / `CLAUDE.md`, outside public Git tracking per `REPO-LAYOUT` 0.12).

| File | What it is | Read it when |
| --- | --- | --- |
| [PARITY.md](PARITY.md) | The cross-edition contract: the Go -> JS port map, the values that must stay identical across the desktop app and the browser extension, and the intentional divergences. | Before adding or changing any user-facing feature. |
| [GLYPH-MAP.md](GLYPH-MAP.md) | Every glyph each surface draws, mapped to the shared icon vocabulary's id, with its status (conforms, dated exception, artwork). | Before adding or changing any icon, glyph or control label. |
| [security-posture.json](security-posture.json) · [SECURITY_POSTURE.md](SECURITY_POSTURE.md) | The permission and network-surface inventories of both editions, and the telemetry claim with the dependency set that proves it. Every privacy text is rendered from these rows; the `.md` is the readable render. | Before adding a permission, a network call, a folder the app writes, or a dependency; then `scripts/security-posture.ps1 -Render`. |
| [settings-inventory.json](settings-inventory.json) | Every setting of the GUI launcher: its control, page, caption, default, help region and command-line flags, generated from `cmd/doc-html-ui/ui.html` and held equal to the window, the help map, the help copy deck and the README flag tables (APP-SETTINGS rule 11). | Before adding, renaming or moving a setting; then `go run ./tools/settingsinv -render`. |
| [CLI.md](CLI.md) · [cli-commands.json](cli-commands.json) | The product's command line for scripts and agents: the manifest of every command (aliases, options, risk, exit codes, examples) and the reference rendered from it (APP-COMMANDS rules 18 and 20); the executable prints the same manifest with `commands --json`. | Before adding, renaming or changing a command or a frozen spelling; then `go run ./tools/clidoc -render`. |
| [SPEC_LIFECYCLE.md](SPEC_LIFECYCLE.md) | The tooling-agnostic methodology behind the `/spec*` skills. | Writing or auditing a ticket. |
| [how-i-posted-this-project-to-winget.md](how-i-posted-this-project-to-winget.md) | A walkthrough of the winget submission, with every blocker and fix. | Repeating or debugging a winget release. |
