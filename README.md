# compose-preview

Browse and render Jetpack Compose `@Preview` functions from a terminal, without a device, emulator, or running IDE. Uses the **official Android CLI** for compiled preview discovery and host-side PNG rendering.

[![Tests](https://github.com/ignaciotcrespo/compose-preview-cli/actions/workflows/test.yml/badge.svg)](https://github.com/ignaciotcrespo/compose-preview-cli/actions/workflows/test.yml) [![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

[![Watch the compose-preview-cli promo showing Jetpack Compose previews in the terminal](docs/promo/cover.png)](docs/promo/compose-preview-cli.mp4)

[▶ Watch the 40-second demo](docs/promo/compose-preview-cli.mp4) · [Smaller 720p version](docs/promo/compose-preview-cli-720p.mp4)

## Install a published release

Check the [release notes](https://github.com/ignaciotcrespo/compose-preview-cli/releases) for which features a tagged binary includes.

```sh
brew tap ignaciotcrespo/tap
brew install compose-preview-cli

# Or, with the Go version required by the selected release:
go install github.com/ignaciotcrespo/compose-preview-cli/cmd/compose-preview@latest
```

Prebuilt archives are available on [GitHub Releases](https://github.com/ignaciotcrespo/compose-preview-cli/releases). Check `compose-preview --version` and `--help` after installation. In the examples above, replace `./compose-preview` with `compose-preview` for an installed binary.

## Try it

This README describes the current source tree. Published tags may have an older feature set; build this checkout to reproduce the screenshots.

You need:

- The [official Android CLI](https://developer.android.com/tools/agents/android-cli) on `PATH`, with `android preview list --help` and `android preview render --help` available.
- A working Android Gradle project, its required JDK and Android SDK, and access to its build dependencies. A cold build can download dependencies and take considerably longer than a warm render.
- Go **1.26.1 or newer** to build this CLI from source. Release binaries do not require Go.

```sh
git clone https://github.com/ignaciotcrespo/compose-preview-cli.git
cd compose-preview-cli
go build -o compose-preview ./cmd/compose-preview

# The included sample needs JDK 17 and Android SDK platform 35.
# Set JAVA_HOME and ANDROID_HOME for your installation first.
./compose-preview examples/daylight --target :app@debug --web
```

In the TUI, select **DaylightPreview** and press **Enter**. Press **s** to open three screen sizes, then **b** to toggle big fonts. The same controls work in the terminal; `--web` provides original PNGs even when terminal graphics are unavailable.

For your own project:

```sh
./compose-preview /path/to/project --target :app@debug
./compose-preview /path/to/project --target :app@freeDebug --web
```

The default target is `:app@debug`, then `:composeApp@debug`, then a module containing previews. Specify a target for flavors or a different module. A standalone root library uses `@debug`. KMP previews must be available through an Android build target supported by the Android CLI.

The sample includes a standard Gradle wrapper, pinned dependencies, light/dark previews, and a custom multi-preview annotation. See its [README](examples/daylight/README.md) for build and export commands.

## Screen sizes and big fonts

Press **s** once to render the selected function at three layout viewports:

| Viewport | Size |
|---|---|
| Compact | 360 × 800 dp |
| Phone | 412 × 915 dp |
| Tablet | 840 × 1180 dp |

These are layout coverage sizes, not a catalog of verified phone models. The window uses the first underlying preview declaration as its base and overrides width, height, device, and font scale. It does not edit your Kotlin source. Multiple parameter-provider cases are supported in normal rendering but currently cannot be used in the screen-size window.

![Real screen-size view showing the sample adapting to compact, phone and tablet widths](docs/screenshots/screen-sizes.png)

Inside the window, **b** switches all three images between **100% and 200% font scale**, **r** renders again, and **Esc** returns. The web viewer also provides buttons and an **Open original** link for each PNG. It uses the full window for the grid and hides the normal TUI/sidebar split.

![Real screen-size view after toggling big fonts to 200 percent](docs/screenshots/big-fonts.png)

## Terminal and web display

![The web viewer showing the terminal preview browser beside a full-resolution Compose preview](docs/screenshots/web-viewer.png)

The screenshots use the included [Daylight Android sample](examples/daylight). They are captured automatically from the running web viewer, with real Android-rendered images and a real TUI session. [Capture instructions and provenance](docs/screenshots/README.md).

The main TUI preview pane and fullscreen viewer share a managed image presenter. Compatible Kitty-graphics and iTerm2 terminals display native images; other terminals use text thumbnails. Automatic detection is best effort. Terminal version, multiplexers, SSH and terminal settings can affect support. A visible warning recommends **`--web`** when high-quality graphics cannot be confirmed.

```sh
./compose-preview /path/to/project --graphics auto  # default
./compose-preview /path/to/project --graphics iterm2
./compose-preview /path/to/project --graphics kitty
./compose-preview /path/to/project --graphics text
./compose-preview /path/to/project --graphics none
./compose-preview /path/to/project --web --port 9999
```

For native images, use an up-to-date [iTerm2](https://iterm2.com/documentation-images.html) on macOS or a terminal supporting the [Kitty graphics protocol](https://sw.kovidgoyal.net/kitty/graphics-protocol/), such as Kitty or [Ghostty](https://ghostty.org/docs/features). The sample screenshots demonstrate the browser viewer, not native terminal graphics. SIXEL is not implemented. `tmux`/`screen` default to text; `--graphics` can force a protocol when your setup supports its passthrough.

`--web` serves the TUI through a local PTY and displays full-resolution PNGs beside it. The split is resizable. Screen-size mode displays each original separately with immutable image URLs. The web TUI currently loads pinned xterm.js assets from jsDelivr, so its first load needs access to that CDN.

The CLI builds for macOS, Linux and Windows (amd64/arm64). Host rendering also depends on the Android CLI's platform and project support. The sample and screenshots are verified on **macOS arm64**. Full `--web` mode requires a Unix PTY and is currently supported on **macOS/Linux**; Windows full web sessions are not supported by the current PTY implementation. Native terminal input/graphics on every platform has not been visually verified.

## Controls

| Key | Action |
|---|---|
| `j` / `k`, arrows | Navigate the focused panel |
| `Tab`, `1`, `2` | Switch panels / focus Modules / focus Previews |
| `/` | Filter previews; Enter or Tab keeps the filter and leaves search |
| `Esc` in search | Clear the filter and leave search |
| `Enter`, `r` | Render the selected preview |
| `s` | Open screen sizes; `b` inside toggles big fonts |
| `f` | Open the live fullscreen viewer |
| `w` | Toggle a browser viewer attached to this TUI session |
| `R` | Rebuild/refresh the compiled preview catalog |
| `q`, `Ctrl+C` | Quit |

Fullscreen supports **`0` fit**, **`1` source-pixel 1:1**, **`+` / `-` zoom**, arrows or **`h/j/k/l` pan**, **`n/p` next/previous preview**, **`r` render**, and **`Esc` return**. Pixel-accurate inspection needs native graphics and terminal pixel geometry. Resize and live updates use the same presenter as the main pane.

## Discovery, freshness and saved previews

Discovery builds the selected target and reads compiled previews. The source scanner resolves custom multi-preview wrappers recursively, including imports, aliases, nested annotations and wrappers in scanned modules. Compiled discovery is authoritative, including previews from binary dependencies. Each returned annotation/configuration and parameter-provider case has its own identity and cached PNG.

Rendered images **persist across launches**, scoped by project, target, backend and preview case. Matching project inputs reuse the saved image. Changed inputs keep the last successful image visible and mark it **dirty**. After the first render, project input changes automatically render the selected preview. Build failures preserve that last image and show the error. Adding or removing previews requires **R** to refresh the catalog.

One serialized queue replaces pending work with the latest request and prevents obsolete completions from replacing newer images. Freshness checks cover workspace inputs, not every external toolchain or dependency change; explicitly render after changing those.

Cache storage uses the OS user cache directory under `compose-preview` (`~/Library/Caches/compose-preview` on macOS). Set `COMPOSE_PREVIEW_CACHE_DIR` to override it. **`--clear` removes all saved previews in that cache directory and exits**, rather than clearing only the selected project.

## Renderer selection and performance

Interactive TUI, web and JSONL sessions default to **`--renderer auto`**. A compatible persistent adapter keeps a Gradle Tooling API connection and private renderer JVM alive. Unsupported setups automatically fall back to the public **`android preview render --daemon`** command. The UI reports `session` or `cli` and the fallback reason. Compilation/preview errors do not cause a second fallback build.

The private adapter is version-specific: **macOS arm64**, exact **Android CLI 1.1.16717390** bundle, a **Gradle 8.9** wrapper/distribution already cached, and **Java/javac 17+**. Newer Android CLIs use the public fallback until the adapter is updated. The Daylight screenshots use that public fallback with Android CLI 1.1.17205650.

| Option | Behavior |
|---|---|
| `--renderer auto` | Prefer a compatible persistent session, otherwise use public CLI |
| `--renderer cli` | Use the public CLI directly |
| `--renderer session` | Require the pinned private adapter; fail if unsupported |

`--experimental-session` aliases `--renderer session`. Catalog discovery and one-shot exports use the public CLI. Its renderer daemon is reusable, but each public invocation still incurs CLI/build overhead. Build time remains part of source-edit-to-preview latency.

Historical measurements on one small library and an Apple M4 reached a published TUI PNG in **764 ms median / 848 ms P95** over ten source edits with the pinned persistent adapter. These are not Daylight timings or a guarantee for other builds. Browser paint was excluded from the separate web measurements. See the [benchmark report](benchmarks/preview-performance/README.md) and [persistent-session investigation](benchmarks/preview-performance/PERSISTENT_SESSION.md). There is no general claim that this tool outperforms Android Studio Live Edit.

## Export and automation

```sh
# Compiled catalog as JSON (build diagnostics go to stderr)
./compose-preview examples/daylight --target :app@debug --list

# A PNG export needs no terminal, browser, device or emulator
./compose-preview examples/daylight --target :app@debug \
  --screenshot DaylightPreview --output daylight.png

# Export both configurations from a custom multi-preview annotation
./compose-preview examples/daylight --target :app@debug \
  --screenshot DaylightThemesPreview --output themes.png
```

A single image uses the requested filename. Multiple images go into a sibling directory (`themes/` above). `--run NAME` also renders and saves PNGs in host mode. A fully qualified method name or exact source match avoids catalog discovery for one-shot export; the build still compiles the preview.

Editor integrations can keep one process open with `--session-stdio` and send JSON lines using fully qualified preview method names:

```sh
./compose-preview examples/daylight --target :app@debug --session-stdio
```

```json
{"id":1,"fqns":["dev.composepreview.daylight.DaylightScreenKt.DaylightPreview"],"output":"/tmp/daylight-first"}
{"id":2,"fqns":["dev.composepreview.daylight.DaylightScreenKt.DaylightPreview"],"output":"/tmp/daylight-after-edit"}
{"id":3,"op":"close"}
```

Send the next render after saving an edit. Responses include the backend, PNG paths/hashes, input fingerprint, errors and timings. Public CLI build/render phase timings are unavailable; only its total is measured. EOF also closes the session.

## Optional device mode

`--device` retains the separate legacy ADB workflow. It requires ADB, a connected device/emulator, an installable debug app and a `debugImplementation` dependency on `androidx.compose.ui:ui-tooling` matching your Compose version.

```sh
./compose-preview /path/to/project --device
./compose-preview /path/to/project --device --screenshot LoginPreview --delay 2 --output login.png
```

In device mode, **d** selects a device/emulator, **x** opens the emulator kill picker, **i** builds/installs, **Enter** launches/captures, and **s** captures a screenshot. Device operations are not needed for host rendering. Host previews inherit Layoutlib's limitations, so preview-friendly composables should receive sample state instead of requiring network access, device services or a live dependency-injection graph.

## Development and release preparation

```sh
go test ./...
go vet ./...
node --test internal/server/viewer.test.cjs
```

See the [sample instructions](examples/daylight/README.md) and [screenshot capture instructions](docs/screenshots/README.md) to reproduce the documentation. The existing tag-triggered release workflow is unchanged. The Electron wrapper under `electron/` is a separate experimental frontend; the screenshots here show the Go CLI's web viewer.

## License

[MIT](LICENSE). The Daylight sample and its original drawn artwork are included under the same license.
