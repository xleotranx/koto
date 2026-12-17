# AGENTS.md — Koto

Koto is a native macOS desktop utility built on `github.com/xleotranx/wada-kit` (`module koto`) that turns text into proactive actions:
1. **Ghost Edit**: streaming AI rewrites with word-level diff.
2. **Living Actions**: 0 ms deterministic transforms (JSON, URLs, JWT/Base64, file paths) and 1-click macOS actions (Calendar events).
3. **Magic Ink**: live sandboxed HTML/SVG/JS interactive widgets (checklists, sortable tables, diagrams, on-demand GenUI).

## Architecture Rules

1. **One main plugin**: `internal/plugins/proactive` is the locked application plugin alongside `wada-kit`'s `inspector` and `settings` plugins.
2. **Contracts stay pure**: `internal/contract/proactive` holds shared types and extension points (`Detectors`) with zero state.
3. **UI thread discipline**: All plugin state belongs to the UI thread. Background work runs via `kernel.Go` or `Scope.Spawn`, never raw `go` statements (enforced by `kittest.PluginsSpawnTheirGoroutines`).
4. **Palette discipline**: Every color comes from `native.PaletteFor` (enforced by `kittest.ColorsStayInThePalette`).
5. **No-CGo testability**: macOS CGo (`AXUIElement`, `NSEvent`, Vision OCR, `NSSpeechSynthesizer`) lives in `internal/platform/*_darwin.{go,m}` with `!darwin || !cgo` stubs so `CGO_ENABLED=0 go test ./...` passes.
6. **AI backend & PiG boundary**: Defaults to OpenCode Go (`https://opencode.ai/zen/go/v1`, model `deepseek-v4.1-flash`), API key stored in `mygo.Secrets.Service("koto")` unless `OPENCODE_API_KEY` is set, which is used instead and leaves the Keychain alone (`make dev` takes it from a git-ignored `.env`). Multi-step proactive agent loops use `github.com/Pi-in-Go/PiG`, whose types stay isolated inside `internal/agent` (enforced by `depguard`).

## Verification

- `GOWORK=off make check` runs `mygo vet`, `golangci-lint`, `go test -race ./...`, `CGO_ENABLED=0 go test ./...`, and `go build ./...`.
- Always use a temporary `KOTO_DATA_DIR` for experiments and screenshots (`KOTO_CAPTURE=/path.png KOTO_APPEARANCE=light|dark go run .`).
