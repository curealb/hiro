# Terminal UI

PiG provides a Go-native terminal interface that follows the observable behavior of upstream Pi. The interactive application includes the startup header, transcript, editor, overlays, and footer.

This page describes the PiG user and extension boundary. It does not expose PiG's internal TUI packages as a stable application SDK.

An extension draws in the terminal and in a web page with views: [Extension views](ui-views.md) (D614).

## Start the TUI

Run `pig` without print or RPC mode:

```bash
pig
```

The TUI uses the current working directory, settings, model selection, trusted Resources, and active Piglet.

## Main areas

| Area | Purpose |
|---|---|
| Header | Show startup identity and operational information. |
| Transcript | Show user messages, assistant output, tools, results, notices, and extension content. |
| Editor | Accept prompts, commands, paths, and file references. |
| Footer | Show working directory, model, context, usage, and status. |
| Overlay | Own focus for selectors, settings, tree navigation, or extension UI. |

## Core interaction

- Type `/` to open command completion.
- Type `@` to search for project files.
- Press Tab to complete paths and commands.
- Press Enter to submit.
- Press Shift+Enter or Ctrl+J to insert a newline.
- Press Escape to cancel the active dialog, compaction, Bash command, or model turn.
- Press Ctrl+C to clear the editor. Press it again within 500 ms to exit.
- Press Ctrl+D on an empty editor to exit.

See [Keybindings](keybindings.md) for the complete binding list.

## Modes

PiG supports regular and fullscreen terminal modes. Configure `tuiMode` in settings or use the corresponding interactive setting.

The TUI responds to terminal resize. It calculates width in terminal cells and preserves Unicode and ANSI rendering boundaries.

## Choose an integration point

An extension author picks the smallest UI mechanism that fits. The [Extension API](extension-api.md) lists the calls for each one.

| Need | Use |
|---|---|
| Select, confirm, input, or multi-line editor | `ui.select`, `ui.confirm`, `ui.input`, `ui.editor` ([UI bridge](extension-api.md#ui-bridge)) |
| Non-blocking feedback | `ui.notify` or `ui.setStatus` ([UI bridge](extension-api.md#ui-bridge)) |
| Persistent content above the editor, or a custom header or footer | `setWidget`, `setHeader`, `setFooter` ([Widgets, headers, footers](extension-api.md#widgets-headers-footers)) |
| Own rendering, keyboard input, and focus | `ui.custom` ([Focused custom components](extension-api.md#focused-custom-components)) |
| Custom sign-in in the header | `ui.setLogin` ([Native login](extension-api.md#native-login)) |
| Completion or terminal input handling | [Autocomplete, terminal input, editor component](extension-api.md#autocomplete-terminal-input-editor-component) |

## Extension UI

Extensions can contribute:

- notifications;
- status entries;
- widgets;
- headers and typed login identity;
- message and entry renderers;
- focused custom components;
- terminal input handlers;
- theme changes.

Source extensions send bounded serializable state through the extension host. PiG keeps socket and JSON work off the TUI render loop and renders from local cached state.

## Focused custom components

A focused component owns keyboard input until it completes or is cancelled.

For subprocess extensions:

1. the extension builds and renders the component locally;
2. PiG waits for exclusive terminal focus without blocking the TUI loop;
3. PiG opens a native focus-owning shell;
4. the extension sends replaceable line snapshots;
5. PiG sends ordered input to the extension;
6. the host rejects stale-width, out-of-order, or late frames;
7. close, cancellation, reload, disconnect, or shutdown stops the worker;
8. the SDK detaches invalidation before it disposes the component.

PiG suppresses identical frames. The host render path reads only the latest completed local frame.

A custom component does not report PiG as waiting for the user, because `ui.custom` also hosts loaders and other non-blocking UI. When an inline component waits for an answer, pass `blocked: { kind: "question", message: "Pick a color" }` (Go SDK `RemoteOverlayOptions.Blocked`; the options object of the Rust and Python SDKs) so terminals that support OSC 7501 program status show PiG as blocked while the component is visible. `kind` is `"question"`, `"permission"`, or `"auth"`. Overlays ignore this option.

## Timer-driven components

Go, Rust, Python, and Node custom components can request a new frame after timer-owned state changes. PiG coalesces requests, limits timer frames to the 16 ms TUI interval, and preserves immediate input frames.

PiG Standard uses this public contract for PiG Runner. The Runner is an ordinary fused Go extension. Stock PiG has no Runner-specific callback or launcher.

## Login and header identity

The interactive startup header shows the selected Hiro sprite. On supported terminals it uses the built-in PNG. Otherwise, it draws the 16-by-14 pixel grid in seven lines of half blocks with the version and key hints alongside. Narrow panes, 256-color terminals and Apple Terminal use a four-cell `Hiro` text mark. Set `quietStartup` to `true` to hide the header.

Open `/sprite` to choose a sprite. The nine built-in IDs are `hiro` (default), `hiro-blink`, `hiro-walk`, `hiro-run`, `hiro-wave`, `hiro-cheer`, `hiro-tired`, `hiro-sleepy` and `hiro-greet`.

| Command | Action |
| --- | --- |
| `/sprite list` | List built-in and registered sprites. |
| `/sprite set <id>` | Save the selection and redraw the header. |
| `/sprite preview [id]` | Show the artwork, name and tagline. Press any key to close. |
| `/sprite create` | Ask the current model to help design a sprite extension. |

The selection lives in `state/pig-standard/login.json` under the configuration root (`HIRO_HOME`, then `PIG_HOME`, then `$XDG_CONFIG_HOME/hiro`, otherwise `~/.hiro`). Disabling the built-in `pig-login` extension with `-builtin:pig-login` or `--no-extensions` removes the command while preserving the saved selection. The web sidebar and browser tab use the selected built-in PNG, falling back to `hiro` when no image is available.

In fullscreen mode, click the header sprite or its clickable text mark to play the animation. The selected sprite spins and takes a few steps in place. Escape or Ctrl+C returns it to the header. Press again to skip the return. The `/arminsayshi` and `/pigsayhi` commands show the sprite as a 3D puzzle in fullscreen mode and use a compact rendering elsewhere.

Extensions can call `ctx.ui.registerSprite({ id, name, tagline, mascot, palette })`. Supply a unique lowercase slug of at most 32 characters, 14 rows of 16 symbols each and a `#RRGGBB` color for every used symbol except transparent `.`. Registered sprites appear after the built-in ones. When a saved sprite is unavailable, Hiro displays `hiro` and keeps the saved ID so the sprite can return when its extension loads.

Use `ctx.ui.setHeader` to replace the header and `setHeader(undefined)` or `/reload` to restore it. An extension or Piglet can also supply a validated native login with `ctx.ui.setLogin`. PiG Standard's `piglogin` extension uses this API and provides its own `/sprite` command.

Preview a login extension without starting a model session by running

```bash
hiro extension preview-login ./my-login-extension
```

## Themes

Use `/settings` to select the active theme. PiG can load additional theme Resources from trusted user, project, Package, and Piglet sources.

See [Themes](themes.md).

## Rendering failures

A renderer generation has a bounded inactivity contract. If it stalls, PiG cancels that generation and keeps the last valid frame.

A failed extension must not perform blocking IPC on the TUI render loop. Connection failure closes state owned by that extension and leaves unrelated UI available where possible.

## Accessibility and terminal behavior

PiG supports keyboard operation for its interactive surfaces. Theme and extension authors must preserve readable contrast, focus indication, terminal-cell width, and reduced-motion expectations.

Use a supported terminal and verify behavior at narrow and wide widths. See [Terminal setup](terminal-setup.md).

## Upstream distinction

The package `@earendil-works/pi-tui` is the TypeScript TUI package for upstream Pi. It is not PiG's Go API.

Use the [upstream TUI documentation](https://pi.dev/docs/latest/tui) when you are writing an in-process TypeScript extension for Pi itself.

## Related documentation

- [Using PiG](usage.md)
- [Extensions](extensions.md)
- [Keybindings](keybindings.md)
- [Terminal setup](terminal-setup.md)
