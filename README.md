# Koto

**Select text. Koto does the rest.**

Koto is a native desktop utility that turns the text you select into action — rewrite it, clean it, format it, schedule it, or turn it into a live checklist without switching apps.

![Koto's floating panel](docs/assets/koto-light.png)

## Download

[Download Koto 0.2.0 for Windows](https://github.com/xleotranx/koto/releases/download/v0.2.0/koto-setup-0.2.0-amd64.exe) — Windows 10/11 (64-bit)

Bring your own AI key (OpenCode Go, OpenAI, OpenRouter, or a local Ollama model — auto-detected when no key is set). Your key stays in Windows Credential Manager. Deterministic actions and inline pill answers run locally.

macOS build is coming soon.

This build is unsigned, so Windows SmartScreen may ask you to confirm it (`More info → Run anyway`).

## Policies

- [Privacy policy](https://xleotranx.github.io/koto/privacy.html)

## What it does

- **Ghost Edit** — rewrite, shorten, or translate in place. Watch changes stream in with a word-level diff, then Replace safely.
- **Living Actions (0 ms)** — inline floating-pill answers (Unix timestamps, timezones, units/temperatures, hex colors, arithmetic) with 1-click copy, plus JSON, clean URLs, JWT/Base64, file paths, and 1-click Calendar events.
- **Magic Ink 2.0** — live-streaming native desktop micro-apps (checklists, sortable tables, trackers, charts, and diagrams) powered by [Hako](https://github.com/xleotranx/hako). Pin widgets to your desktop, feed new selections from any app via **Add to Widget**, use native OS tools (Calendar, Open File, Speak, Clipboard), and bind/watch local folders or CSV/TSV/JSON/Markdown files.

Select text anywhere to summon Koto's floating pill, or press `Ctrl+Shift+K` (`⌘⇧K` on macOS). Press `Ctrl+Shift+O` to scan the screen with OCR.

### Replace a selection in a Windows editor

Select part of a draft, choose **Rewrite**, review the result, and click **Replace**. Koto supports native Windows text fields and browser or chat editors that expose an editable selection through Windows UI Automation. Leave the selection in place while reviewing the result.

For UI Automation editors, Koto returns focus to the editor, checks the selection and surrounding text, and pastes the replacement as plain text. If the editor does not expose a writable selection, use **Copy** and paste manually. If Koto cannot confirm a replacement, check the draft before pasting again.

### Keep a task list offline

Select text and choose **Pin as task** to create a desktop checklist. Choose **Add to Tasks** on later selections to add one item at a time. The checklist stays in Koto’s local database and works without a model or API key.

For other supported list widgets, **Add to Widget** uses the configured model to extract items. If extraction fails, Koto leaves the widget unchanged. Widgets bound to files or folders are excluded from this menu.

## Build from source

Requires Go 1.27+ and the project's `mygo` toolchain:

```sh
GOWORK=off go build ./...
GOWORK=off go test ./...
CGO_ENABLED=1 GOWORK=off go tool mygo build
```

For live development:

```sh
make dev   # put OPENCODE_API_KEY=... in .env to skip repeated key prompts
```

Set `KOTO_DATA_DIR` to a temporary folder when experimenting, and `KOTO_CAPTURE=/path.png KOTO_APPEARANCE=light|dark` to capture the panel.

## Landing page

The site is a static page in [`docs/`](docs/index.html), published with GitHub Pages at [xleotranx.github.io/koto](https://xleotranx.github.io/koto/).

## License

[MIT](LICENSE) © 2026 Leo Tran
