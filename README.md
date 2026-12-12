# compose-preview

A terminal UI for browsing and rendering Jetpack Compose `@Preview` composables — without a device, emulator, or IDE.

![Go](https://img.shields.io/badge/Go-1.26+-00ADD8?logo=go&logoColor=white)
![License](https://img.shields.io/badge/license-MIT-blue)
![Platforms](https://img.shields.io/badge/platforms-macOS%20%7C%20Linux%20%7C%20Windows-lightgrey)

## The problem

You want to check a Compose preview. You open Android Studio. You wait 2 minutes for it to index. You navigate to the file. You wait for the preview to render. All that just to see a button in dark mode.

**compose-preview** uses the official Android CLI to discover compiled previews and render PNGs on your computer. Interactive sessions automatically keep the build connection and renderer warm on compatible setups, with a public CLI fallback. The terminal UI, fullscreen graphics, and HD web viewer use the same renderer selection.

## Host rendering (default)

Install the [official Android CLI](https://developer.android.com/tools/agents/android-cli) and ensure `android preview render --help` works. Your project still needs its normal JDK, Android SDK, dependencies, and a working Gradle build. No APK installation, ADB, device, emulator, or running IDE is needed.

```sh
compose-preview --target :app@debug
compose-preview /path/to/project --target :app@freeDebug
compose-preview --web --target :app@debug
compose-preview --list --target :app@debug
compose-preview --screenshot LoginPreview --target :app@debug --output login.png
```

The target defaults to `:app@debug`, then `:composeApp@debug`, then the first module with previews. Specify a target explicitly for product flavors or another module. Previews in workspace dependencies are included. The source scanner recursively expands custom multi-preview annotations such as `@ThemePreviews`, including wrappers defined in other scanned modules. It resolves packages, imports, import aliases, and nested wrappers, and keeps each underlying `@Preview` name and configuration as a separate entry. Source locations point to the wrapper usage on the function. Compiled discovery remains authoritative for the selected target, including annotations supplied by binary dependencies whose source is outside the scanned project.

For a standalone library whose `build.gradle.kts` is in the project root, the target is `@debug`, not `:app@debug`. Root libraries are detected automatically, so you can omit `--target`:

```sh
compose-preview /path/to/standalone-library
compose-preview /path/to/standalone-library --target @debug
```

If discovery or rendering fails, the error includes the selected target, workspace, Gradle diagnostic, and the Android CLI's build-log path when provided.

Press **Enter** to render the selected function. Every returned annotation/configuration and parameter-provider case becomes a separate row and cached image. Press **s** to see three screen sizes together; inside that window, **b** toggles big fonts. Press **f** for fullscreen or **w** for the HD browser viewer. The TUI’s initial discovery builds the target. One-shot rendering skips catalog discovery for fully qualified names and exact source matches, with compiled discovery as a fallback. Root variants are passed explicitly to avoid a separate Gradle project-resolution invocation. Subsequent renders reuse the official renderer daemon, which exits after ten idle minutes. Gradle remains responsible for compilation and build freshness.

After the first render, project input changes trigger an automatic render of the selected preview. Requests use one serialized render queue: pending requests are replaced by the latest request, and obsolete completions cannot replace newer images. Automatic/session mode uses a 25 ms debounce and checks project inputs about every 50 ms; after fallback, input polling is 200 ms. Explicit CLI mode uses a 100 ms debounce and 200 ms input polling. Generated build directories are excluded. Use **R** to refresh the compiled preview catalog after adding or removing previews.

Previews persist across CLI launches, isolated by project, target/variant, backend, canonical preview ID, and parameter case. Startup restores the last rendered configurations and images without rendering them again. Each snapshot records the project input fingerprint: matching inputs show a cached image; changed inputs show the last image marked **dirty**. The image remains visible while refreshing or after a failed render, alongside progress or diagnostics. Freshness is relative to workspace inputs; external dependencies are checked by the build when you explicitly render. Each web viewer still uses its TUI's own session state.

Snapshots live in the OS user cache directory under `compose-preview` (`~/Library/Caches/compose-preview` on macOS). Set `COMPOSE_PREVIEW_CACHE_DIR` to override storage, or use `--clear` to remove saved previews. Only the latest snapshot for each canonical case is retained; input edits do not create a new cache directory.

For CLI output, a single image uses the requested PNG filename. Multiple images are saved individually in a sibling directory (`--output login.png` produces `login/`). `--run` also renders and saves PNGs in host mode. Build time still contributes to edit-to-image latency. Reproducible cold/warm/edit measurements and limitations are in [the preview benchmark report](benchmarks/preview-performance/README.md).

## Persistent sessions and automatic fallback

The TUI, `--web`, and `--session-stdio` default to `--renderer auto`: a compatible persistent session keeps its Gradle Tooling API connection, JVM helper, and private Android renderer alive across renders. No additional flag is needed:

```sh
compose-preview /path/to/standalone-library --target @debug
compose-preview /path/to/standalone-library --target @debug --web
```

On `sample-library` on an Apple M4, ten source edits reached the TUI's published PNG in **764 ms median / 848 ms P95**, including watching, debounce, compilation, rendering, and publication. Five web edits reached a fetched PNG in **750 ms median / 949 ms P95**, including SSE delivery. Browser paint is excluded. Session startup took 7.5 s with cached dependencies and warm Gradle/Kotlin daemons. These are small samples of one component; larger builds, resource changes, and cache repairs can exceed a second. See [the persistent-session investigation](benchmarks/preview-performance/PERSISTENT_SESSION.md) for raw results, freshness checks, and reproduction.

The persistent adapter currently requires **macOS arm64, Android CLI 1.1.16717390 (an exact pinned JVM bundle), Gradle wrapper 8.9 already cached, and a JDK with Java/javac 17+**. The bridge calls a version-specific internal Android CLI API. Other platforms, CLI/Gradle versions, missing packs/tools, helper startup failures, or an incompatible wrapper change automatically switch to `android preview render --daemon`. The private worker is closed first; the choice is retained for the rest of that frontend's lifetime. The TUI header shows `session` or `cli`, and the first successful fallback includes its reason in the status bar. Normal compile/preview errors and source-change races do not trigger a duplicate fallback build.

Use `--renderer cli` to skip the compatibility probe and force the public command, or `--renderer session` to require persistence and report unsupported setups as errors. `--experimental-session` remains an alias for `--renderer session`. Compiled catalog discovery and one-shot `--run`/`--screenshot` exports continue using the public CLI; a one-shot export cannot amortize session startup. `--device` retains its separate ADB workflow.

Persistent requests execute the official runfiles build and reload its resulting manifest. Content checks invalidate changed paths, force a rebuild for edits that preserve size and timestamp, and reject generations changed during rendering. Public CLI fallback also checks input contents before and after rendering. A failed build returns diagnostics and no new image; interactive viewers retain their last-good image marked dirty. Automatic/session web notification polling is 50 ms. Quitting releases this session's private renderer. Gradle daemons remain shared. Adding/removing previews still requires **R** to refresh the catalog.

For editor integrations or automation, keep one process open and exchange JSON lines on stdin/stdout. `--session-stdio` uses automatic selection and skips catalog discovery; use fully qualified preview method names. It also accepts `--renderer cli` and `--renderer session`:

```sh
compose-preview /path/to/standalone-library --target @debug --session-stdio
```

```json
{"id":1,"fqns":["com.example.LoginPreviewKt.LoginPreview"],"output":"/tmp/previews/first"}
{"id":2,"fqns":["com.example.LoginPreviewKt.LoginPreview"],"output":"/tmp/previews/second"}
{"id":3,"op":"close"}
```

Send the second request after saving an edit. Successful responses include the selected `backend` (`session` or `cli`), image paths, SHA-256 hashes, a source fingerprint, and timings. The public CLI provides total time; its separate build/render phase timings are unavailable and remain zero. Failed responses include an error and no images; corrected source can render in the same process. EOF also closes the frontend. Cancellation closes the worker; restart the frontend afterward.

## Device rendering (optional)

Pass `--device` to retain the ADB workflow, including device/emulator selection, installation, launch, delayed capture, and crash detection:

```sh
compose-preview --device
compose-preview --device --web
compose-preview --device --run LoginPreview
compose-preview --device --screenshot LoginPreview --delay 3
```

Device-specific controls and behavior below apply to `--device` mode.

## Screenshot

```
 Compose Preview Browser — SampleApp · Pixel_6a
 / Filter: login
╭ 1 Modules ──────────╮╭ 2 Previews (8) ──────────────────────╮╭ 3 Preview ─────────╮
│ ▸ :composeApp (0)    ││ ▸ LoginScreenEmptyDarkPreview        ││                     │
│   :feature:auth (8)  ││   LoginScreenEmptyLightPreview       ││   ┌───────────┐     │
│   :feature:booking   ││   LoginScreenFilledDarkPreview       ││   │           │     │
│     (0)              ││   LoginScreenLoadingDarkPreview      ││   │  preview  │     │
│   :feature:home (0)  ││   LoginScreenErrorDarkPreview        ││   │  image    │     │
│   :feature:map (0)   ││   LoginFormContentEmptyDarkPreview   ││   │           │     │
│   :feature:settings  ││   LoginFormContentFilledDarkPreview  ││   └───────────┘     │
│     (0)              ││   LoginFormContentLoadingDarkPreview ││                     │
│                      ││                                      ││ --web for HQ        │
│                      ││                                      ││   in browser        │
╰──────────────────────╯╰──────────────────────────────────────╯╰─────────────────────╯
╭ Details ────────────────────────────────────────────────────────────────────────────╮
│ FQN: com.example.feature.auth.LoginScreenPreviewKt.LoginScreenEmptyDarkPreview     │
│ File: feature/auth/src/androidMain/.../preview/LoginScreenPreview.kt:42            │
│ Params: showBackground=true, backgroundColor=0xFF111111                            │
╰─────────────────────────────────────────────────────────────────────────────────────╯
 ● Launched: LoginScreenEmptyDarkPreview (com.example.app.dev)
 enter run · s screenshot · f fullscreen · w web · i install · / filter · d device · x kill emu · q quit
```

## What it does

- **Discover** — Uses compiled Android CLI discovery, including custom MultiPreview annotations
- **Browse** — Navigate modules and previews in a three-panel TUI with keyboard and mouse
- **Search** — Live filter bar (`/`) matches preview names across all modules, counts update in real time
- **Render** — Render previews on the host with `Enter` or `s`; use `--device` for ADB launching
- **PNG previews** — Display rendered images directly in the terminal; preserve all configurations and provider cases
- **Native previews** — The main pane fits high-quality images on supported terminals and refreshes after source edits; press `f` for fullscreen, 1:1 inspection, and zoom/pan
- **Crash detection** — Automatically detects when a preview crashes and shows the root cause error in the preview panel
- **HD Web Preview** — Press `w` to open a local web viewer in your browser with full-quality preview rendering
- **Install** — Trigger Gradle install tasks (`i`) with automatic variant detection (dev, qa, accept, production)
- **Device / Emulator picker** — Press `d` to select a connected device or launch an AVD emulator, with optional fast mode (headless + Quick Boot)
- **Kill emulator** — Press `x` to list running emulators and kill one (useful for headless emulators)
- **Details** — See fully qualified name, file path, line number, and `@Preview` parameters
- **Composable count** — Shows total `@Composable` functions per module, helping identify preview coverage gaps
- **Stale detection** — Warns when source files are newer than the installed APK

## Install

### Homebrew (macOS & Linux)

```bash
brew tap ignaciotcrespo/tap
brew install compose-preview-cli
```

### Go

```bash
go install github.com/ignaciotcrespo/compose-preview-cli/cmd/compose-preview@latest
```

### Binary download

Grab the latest release from [GitHub Releases](https://github.com/ignaciotcrespo/compose-preview-cli/releases).

## Usage

```bash
# From your Android/KMP project directory:
compose-preview

# Or specify a path:
compose-preview /path/to/android/project

# Open HD web preview in browser:
compose-preview --web

# Web preview on a custom port (default: 9999):
compose-preview --web --port 8080

# List all previews as JSON (for scripting/CI):
compose-preview --list

# Render a specific preview on the host:
compose-preview --run SplashScreenPreview

# Take a screenshot of a preview (saves to preview.png):
compose-preview --screenshot SplashScreenPreview

# Custom output file:
compose-preview --screenshot SplashScreenPreview --output splash.png

# Device screenshot with a capture delay:
compose-preview --device --screenshot SplashScreenPreview --output splash.png --delay 3

# Clear cached screenshots:
compose-preview --clear

# Dismiss "built for older Android" dialog automatically:
compose-preview --device --dismiss-dialog
```

### Layout

```
┌──────────────────────────────────────────────────────────────────────────────┐
│ Compose Preview Browser — <project> · <device> (d to change)                │  header
├──────────────────────────────────────────────────────────────────────────────┤
│ / Press / to filter previews                                                │  search bar
├──────────────┬──────────────────────────┬────────────────────────────────────┤
│ 1 Modules    │ 2 Previews (88)          │ 3 Preview                         │
│              │                          │                                   │
│ ▸ :app (2)   │ ▸ AppAndroidPreview      │   ┌────────────┐                  │
│   :feature:  │   AppPreview             │   │  preview   │                  │
│     auth (30)│                          │   │  screenshot│  screenshot panel│
│   :feature:  │                          │   └────────────┘                  │
│     home (11)│                          │                                   │
│   ...        │                          │ --web for HQ previews in browser  │
├──────────────┴──────────────────────────┴────────────────────────────────────┤
│ Details                                                                      │
│ FQN: com.example.MainActivityKt.AppAndroidPreview                           │  details
│ File: composeApp/src/androidMain/.../MainActivity.kt:41                     │
├──────────────────────────────────────────────────────────────────────────────┤
│ ⚠ sources changed since last build — press 'i' to install                  │  status
├──────────────────────────────────────────────────────────────────────────────┤
│ enter run · s screenshot · f fullscreen · w web · i install · / filter · d device · x kill emu · q quit │  help
└──────────────────────────────────────────────────────────────────────────────┘
```

### Key bindings

| Key | Action |
|-----|--------|
| `/` | Focus search bar — type to filter previews live |
| `Tab` | Exit search / switch between Modules and Previews panels |
| `Enter` | Render selected preview (launch + capture with `--device`) |
| `Esc` | Clear filter and exit search |
| `j/k` or `↑/↓` | Navigate items in focused panel |
| `s` | Open screen sizes together; `b` inside toggles 200% fonts (`--device` retains screenshot capture) |
| `f` | Live fullscreen preview — `0` fit, `1` 1:1, `+`/`-` zoom, arrows pan, `n`/`p` switch previews, `Esc` returns |
| `w` | Toggle HD web preview viewer in browser |
| `i` | Render selected preview; install APK via Gradle in `--device` mode |
| `d` | Device mode: open device / emulator picker |
| `x` | Device mode: open kill emulator picker |
| `R` | Refresh project scan |
| `1` / `2` | Focus Modules / Previews panel directly |
| `q` | Quit |
| Mouse click | Select item in any panel |
| Mouse wheel | Scroll within panels |

### Search / Filter

Press `/` to activate the search bar. As you type, previews are filtered across **all modules** in real time:

```
 / Filter: dark█
╭ 1 Modules ─────────────╮╭ 2 Previews (23) ─────────────────────────────────╮
│ ▸ :feature:auth (12)    ││ ▸ LoginScreenEmptyDarkPreview (Login - Dark)     │
│   :feature:home (5)     ││   LoginScreenFilledDarkPreview (Login - Filled)  │
│   :feature:map (4)      ││   LoginScreenLoadingDarkPreview (Login - Loading)│
│   :feature:settings (2) ││   LoginScreenErrorDarkPreview (Login - Error)    │
│   :composeApp (0)       ││   ...                                            │
╰─────────────────────────╯╰──────────────────────────────────────────────────╯
 type to filter · tab panels · esc clear · enter confirm
```

Module counts update to show only matching previews. Press `Tab` to move to the panels with the filter active, or `Esc` to clear it.

### Screenshots

Press `s` to render the selected preview, or capture its device screen in `--device` mode. The main TUI preview pane displays native graphics on supported terminals, fitting the original PNG within its borders. Source edits refresh the image automatically; the saved image stays visible with a dirty badge until refreshed. Unsupported terminals keep the text thumbnail. A dot marker (`◉`) next to a preview name indicates an available cached image; the preview pane labels outdated images dirty.

Pressing `Enter` also renders the preview. Only device mode uses a capture delay.

Press `f` to enter the **managed live fullscreen viewer**. The pane and fullscreen share one presenter, render queue, generation checks, and cached PNG. Switching views reuses the image and its Kitty upload. Opening an uncached preview starts a render. Source edits keep rendering in either view; build errors retain the last-good image with a dirty badge and visible diagnostics. Resizing, zooming, and panning reuse the cached image without starting a build. Images clear while TUI dialogs are open and return when dismissed.

Press `s` to open **screen sizes** for the selected function: compact (360×800 dp), phone (412×915 dp), and tablet (840×1180 dp). All three appear together, in columns on wide terminals and rows on narrow terminals. These are layout viewports, not named hardware profiles. Press `b` inside this window to switch all three between 100% and 200% fonts; `Esc` returns. No source annotations or configuration steps are required.

On iTerm2, the size window sends one fitted native canvas containing all three images and their labels, through either its inline-image or Kitty transport. Resizing recomposes this canvas from the cached originals without rebuilding the project. Other Kitty terminals retain separate image placements.

Sizes and fonts are rendered by Compose through a temporary compiled-class overlay; changing fonts is not image zoom. Sources and compiled project outputs stay untouched. The first underlying `@Preview` supplies settings such as theme and locale. Both font modes are cached separately across launches, keep last-good images marked dirty after edits, and refresh while the window is open. In `--web` mode, screen sizes use the full browser width and display each original PNG in its own card. The terminal and single-image sidebar hide while this grid is open. Buttons and the same `b`, `r`, and `Esc` keys control the live session; returning restores the TUI. Attached browser viewers display the same HQ grid with controls remaining in the terminal. Text terminals keep thumbnails. This uses the same persistent/public renderer selection. Size overrides currently require the Android CLI's Gradle runfiles task and a single parameter-provider case; ordinary rendering remains available for other previews.

| Fullscreen key | Action |
|---|---|
| `0` | Fit the image without enlarging a small source |
| `1` | Inspect at 1:1 source pixels |
| `+` / `-` | Zoom in / out |
| Arrows or `h` / `j` / `k` / `l` | Pan the zoomed image |
| `n` / `p`, Page Down / Up, Tab / Shift-Tab | Next / previous preview |
| `r`, Enter | Render the selected preview again |
| `s` | Open screen sizes (`b` toggles big fonts inside) |
| `w` / `o` | Existing web viewer / open the PNG externally |
| `Esc`, `f`, `q` | Return to the TUI |
| Ctrl+C | Quit the application |

At startup, the presenter probes Kitty graphics once with a 250 ms deadline and measures terminal cell pixels through OS geometry or terminal replies. Older iTerm2/WezTerm sessions can use the iTerm2 inline-image path when their cell-size response confirms the connection. The original PNG remains the source of truth. Kitty uploads are retained for placement, clipping, and zoom; the inline-image path crops losslessly when needed and delegates scaling to the terminal. Fit is scaled output; use fullscreen 1:1 for pixel inspection.

Use `--graphics auto|kitty|iterm2|text|none` to select pane and fullscreen display independently of `--renderer`. `auto` is the default. `text` keeps half-block thumbnails; fullscreen labels this fallback explicitly. `1`, zoom, and pan explain when native graphics or measured pixel geometry is missing. `--graphics none` disables images in both views. Very small terminals show a compact message until there is room for the panes.

When automatic detection cannot confirm native images, the pane, fullscreen, and screen-size views show a bold yellow `WARNING` recommending `--web` for HQ previews. The CLI keeps text thumbnails and never opens a browser or asks a modal question solely because detection failed. The warning waits for detection to finish, distinguishes tmux/screen connections, and stays hidden for explicit `--graphics text`/`none` choices or an active web viewer. A missed response means graphics were not confirmed in this session; it does not prove that the terminal lacks support.

HQ terminal options include [iTerm2](https://iterm2.com/documentation-images.html) on macOS, [Kitty](https://sw.kovidgoyal.net/kitty/graphics-protocol/) and [Ghostty](https://ghostty.org/docs/features) on macOS/Linux, and [WezTerm](https://wezterm.org/imgcat.html), including Windows. Recommendations in the TUI match the current platform; `--web` provides the same original images without terminal graphics support.

Windows input and cell-count resizing use the shared VT input path; terminals without a supported image protocol use text or the existing web/PNG viewer. SIXEL is not implemented. Automatic mode stays on text inside tmux/screen; forcing a native protocol requires a compatible passthrough configuration. SSH uses image bytes rather than remote file paths. The web terminal uses text while its existing image panel receives the full PNG. Owned Kitty image data is released when its image becomes invalid or hidden, and on application shutdown.

The `--screenshot` CLI command also displays the original PNG inline using a supported native graphics protocol. Redirected stdout receives no image escape sequences.

### Crash detection

When a preview crashes on the device, the error is automatically detected from logcat and displayed in the preview panel with the root cause exception and source location. This replaces the blank/broken screenshot you would otherwise see.

### HD Web Preview

Press `w` to start a local web viewer with the full PNG, including when terminal graphics are unavailable. Pane and fullscreen refreshes also update this viewer. Press `w` again to stop the server.

The browser's normal preview area starts at 45% of the window and remains resizable. Screen-size mode replaces the split view with three HQ image cards, including font controls, dirty/rendering status, and an **Open original** link for each unscaled PNG. Updates use immutable image URLs so a delayed image load cannot replace a newer render. The original single-image `/screenshot` output remains available for compatibility.

Web page state and control regressions can be checked with `node --test internal/server/viewer.test.cjs`; the Go tests cover the live PTY session and original PNG endpoints.

### Device / Emulator picker

Press `d` to open a modal listing connected devices and available AVD emulators. Select a device to target, or pick an emulator to launch it.

Press `f` inside the picker to toggle **fast mode** — launches the emulator headless (no window, no audio) with Quick Boot snapshots and host GPU acceleration. This is significantly faster than a cold boot and ideal for CI or when you don't need the emulator UI.

### Kill emulator

Press `x` to open a modal listing all running emulators. Select one and press `Enter` to kill it. This is especially useful for headless emulators launched in fast mode, which have no window to close.

```
╭ Kill Emulator ───────────────────────╮
│ ▸ Pixel_6_API_34 (emulator-5554)     │
│   Pixel_7_API_35 (emulator-5556)     │
│ ↑↓ navigate · enter kill · esc cancel│
╰──────────────────────────────────────╯
```

### Install variants

When you press `i`, compose-preview queries Gradle for all available install tasks. If your project has multiple build variants (dev, qa, accept, production), a picker modal appears:

```
╭ Select Install Task ─────────────╮
│ ▸ installDevDebug                │
│   installAcceptDebug             │
│   installQaDebug                 │
│   installProductionDebug         │
│ ↑↓ navigate · enter select · esc │
╰──────────────────────────────────╯
```

Select a task with `Enter`. The choice is remembered for subsequent installs.

## Device-mode requirements

Host mode uses the Android CLI and the normal project build tools, as described above. For `--device`:

- **ADB** on your PATH (from Android SDK platform-tools)
- A connected Android device or emulator
- The debug APK must be installed on the device (use `b` to build+install)
- `androidx.compose.ui:ui-tooling` as a `debugImplementation` dependency in your app module:

```kotlin
// In your app's build.gradle.kts
debugImplementation("androidx.compose.ui:ui-tooling")
```

## How it works

1. Find the Gradle project root and select a build target/variant.
2. Compile and discover previews with `android preview list --all --format=json`.
3. Queue the selected method for `android preview render --daemon --format=json`.
4. Validate JSON diagnostics and PNG outputs from a fresh temporary directory.
5. Persist every configuration/provider case under its canonical identity with its input fingerprint.
6. Publish only the current selection to the existing terminal or session-scoped web viewer.

The `--device` backend retains source scanning and ADB `PreviewActivity` launching. Headless rendering support depends on the official CLI's compatibility with the project's AGP, Kotlin, Compose, and Android target. KMP previews must be available through a supported Android build target.

## Supported project structures

- Single-module Android projects
- Multi-module Android projects with feature modules
- Kotlin Multiplatform (KMP) projects with `composeApp` module
- Projects with product flavors (dev, qa, staging, production, etc.)
- Projects using `applicationId`, `namespace`, or both

## License

MIT
