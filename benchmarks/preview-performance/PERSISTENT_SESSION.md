# Persistent build/render session investigation

Measured December 11, 2026 on the same Apple M4 / 24 GiB machine and `sample-library` workspace as [the public CLI benchmark](README.md). A warmed persistent session achieves sub-second fresh source edits for the measured component. The original runs used the opt-in `--experimental-session` flag. Interactive TUI/web and JSONL frontends now automatically prefer this adapter on compatible setups and fall back to the public CLI when unavailable; `--renderer session` still requires persistence explicitly.

## Results

The selected preview is `LoginComponentsPreviewKt.PasswordTextFieldEmptyDarkPreview`, target `@debug`, with 1080 × 252 PNG output. Each edit visibly changes its label. No IDE, device, emulator, APK installation, or ADB is involved.

| Endpoint / scenario | Samples | Median | P95 (nearest rank) |
|---|---:|---:|---:|
| JSONL session, first render | 1 | 7,503 ms | — |
| JSONL session, unchanged render | 10 | 604 ms | 701 ms |
| JSONL session, save → validated PNG | 10 | 821 ms | 920 ms |
| Real TUI, Enter → published PNG | 10 | 597 ms | 750 ms |
| Real TUI, save → published PNG | 10 | **764 ms** | **848 ms** |
| Web TUI, save → SSE + fetched PNG | 5 | **750 ms** | **949 ms** |

The public CLI TUI previously measured 1,840 ms median after an edit. The session's 764 ms is about 58% lower in these sequential runs. This is not a randomized or isolated comparison. Ten samples are a useful smoke benchmark, not a latency guarantee; their nearest-rank P95 is their maximum. An earlier prototype had a 1,309 ms edited sample. Complex previews, resource generation, cold compilers, competing builds, and OS scheduling can exceed a second.

The first render includes CLI version/artifact validation, compiling the tiny Java helper, opening the Gradle connection, a forced build, renderer startup, and image rendering. Dependencies, Gradle/Kotlin daemons, project outputs, and OS caches were already warm; 7.5 seconds is **not** a clean-machine or clean-build measurement. Initial TUI catalog discovery is separate and excluded from the first JSONL render measurement.

TUI latency includes the 50 ms content watcher, 25 ms queue debounce, build, render, PNG validation, caching, and publication of `current.png` plus `hasScreenshot=true`. The PTY observer checks every 10 ms. The web measurement uses the real server, WebSocket TUI input, SSE notification, and an HTTP PNG fetch; it includes the 50 ms web-state polling interval. Browser JavaScript scheduling and paint are not measured. Runs were separate, so the slightly lower web median does not imply a faster web renderer.

## What remains expensive

Within the JSONL session, per-phase medians were:

| Phase | Unchanged | Source edit |
|---|---:|---:|
| Gradle runfiles build via reused connection | 229 ms | 401 ms |
| Renderer invocation and output | 350 ms | 380 ms |
| Complete response inside backend | 603 ms | 819 ms |

These are independent medians and need not add to the total. The remaining cost is mainly incremental compilation/build-graph work and Layoutlib rendering. A new render still performs a build; persistence eliminates the repeated Android CLI frontend and Gradle client/JVM startup, not the build itself. No wrapper or `android preview render` process is started per request. The startup-only `android --version` check and `javac` invocation remain.

## Implementation and API boundary

`internal/renderer/session.go` embeds `session/PreviewSession.java`. A session owns one Java helper, one Gradle Tooling API `ProjectConnection`, one `PreviewManager`, and a private renderer-daemon info file. Requests are serialized over JSONL with checked request IDs. TUI/web continue to use the existing render queue, preview rows, configuration/provider cases, cache, and viewer protocol. Automation uses `--session-stdio`.

Each request runs `generate<Variant>ComposePreviewRunfiles` with the Android CLI's official Gradle init script. After a successful build it reloads the emitted package name, resource APK, project classpath, and dependency classpath. It then calls the installed CLI's renderer manager, retaining its daemon between renders. The renderer can restart after its own idle timeout.

The [Gradle Tooling API](https://docs.gradle.org/current/javadoc/org/gradle/tooling/ProjectConnection.html) explicitly supports a long-lived project connection and notifying daemons about externally changed paths. That is the supported build-side API. The installed Android CLI's `PreviewManager` embedding interface is **internal and version-specific**. The [public render command](https://developer.android.com/tools/agents/android-cli/commands/preview_render) exposes a persistent renderer via `--daemon`, while each invocation still builds its target; it does not document an equivalent persistent frontend session.

The adapter therefore refuses unknown runtimes rather than silently calling a changed ABI. Current requirements are macOS arm64, CLI **1.1.16717390**, exact main-JAR SHA-256 `90d8fa176378d4dd75a4b1689c9289cc014534f3ed6f6780381eb094078b6872`, cached Gradle **8.9**, installed official preview/Gradle packs, and Java/javac **17+**. Automatic mode closes the private worker and switches to the public CLI if these requirements fail, startup fails, the worker/protocol fails, or the wrapper changes. Explicit `--renderer session` reports the error instead. Build/preview errors and rejected source generations retain their normal error/retry behavior. `ANDROID_USER_HOME` and `GRADLE_USER_HOME` are honored. It installs or patches no Android CLI/Gradle files and modifies no project build configuration.

## Freshness is part of the timing contract

The first prototype passed ordinary edited-image checks but failed a deliberately same-size/same-mtime edit: Gradle reused stale compiled output despite a broad directory notification. [The failed run is retained](persistent-session-before-freshness-fix.json). The corrected implementation:

- Hashes workspace input contents and records size, mtime, and macOS ctime. It sends the exact changed/new/deleted paths to Gradle's VFS notification API.
- Forces the initial build and forces a rebuild for a content change that preserves size and mtime. This exceptional repair measured **2,536 ms**; correctness takes precedence over the one-second target.
- Executes the real build on every render, then reloads the new runfiles manifest. It never substitutes the last successful manifest after a failed build.
- Uses an empty output directory for each render and validates response identity, requested preview methods, image paths, and actual PNG data.
- Checks source contents and metadata again afterward. Edits during compilation/rendering discard the frame. A save/undo cycle also invalidates trust and forces the next build. Queue generations prevent obsolete results from reaching the viewers.
- Returns compile diagnostics without images, and permits a corrected source generation to render in the same session.
- Uses a separate versioned cache namespace and session generation. New sessions cannot claim an old cached image is fresh before building.

The passing [JSONL suite](persistent-session.json) includes ten distinct edited PNGs, an unchanged-output control, a same-size/same-mtime edit, compile failure with no output, same-session recovery, a second save during rendering, recovery to the latest generation, and an Android string-resource edit. Initial resource introduction took 1,333 ms; the subsequent resource edit took 908 ms. The benchmark restored the source and removed its temporary resource. Unit tests also cover a save/undo race with restored metadata, request mismatch, wrapper changes, and protocol recovery.

Workspace hashing excludes generated/cache directories using the same boundary as the TUI watcher. Inputs outside that workspace are still evaluated by Gradle on each requested build, but are not automatically watched by this frontend; request another render after such changes. Filesystem symlinks and arbitrary external metadata-preserving changes are not a universal content-tracking guarantee. Refresh the compiled catalog with **R** after adding or removing previews.

EOF, explicit close, Ctrl+C, and frontend cancellation close the helper. Its shutdown hook cancels its own build and stops only a renderer whose private info file and parent identity identify it as owned by that helper. The JSONL suite verified the reported renderer PID was gone afterward. Shared Gradle daemons are left running. The web server now interrupts its PTY child and waits for cleanup before its bounded forced-kill fallback; a real PTY-child test verifies that cleanup executes.

## Alternatives and recommendation

| Approach | Practical result |
|---|---|
| Public `android preview render --daemon` | Portable default; measured ~1.7 s one-shot edits and ~1.8 s watched TUI edits. Keeps the renderer warm but still pays frontend/build overhead. |
| Persistent Tooling API + pinned renderer bridge | Implemented; sub-second warmed source edits in this component. Requires an internal renderer API and explicit compatibility pin. |
| Gradle continuous build | Could keep the build loop alive, but still needs reliable successful-build handoff, a renderer session, failure recovery, and freshness validation. Not separately benchmarked here. |
| Direct compiler or guessed build skipping | Does not preserve the existing Gradle/KMP/plugin/resource/dependency semantics by itself. Not used. |

Keep one session alive across source edits. The default `--renderer auto` selects this fast path on the validated toolchain and retains a public CLI fallback elsewhere. `--renderer cli` bypasses the probe; `--renderer session` requires compatibility. A supported Android build/render session or runfiles-render API, plus broader toolchain/platform tests, would remove the need for the strict pin. Compiling every edit is already cheap enough here; removing it would add freshness risk for limited remaining savings.

The earlier Studio API warm median was 1.62 s, but its edited-image runs were rejected for stale output. Editor-triggered Studio previews and Live Edit remain unmeasured. These results demonstrate fresh sub-second device-free previews on this workload, not a general victory over all IDE refresh paths.

## Reproduce

Project identifiers and project paths in the recorded results are anonymized; timings and hashes are unchanged. Substitute your project path, preview FQN, and Android namespace below. The scripts back up and temporarily edit the selected source. Avoid editing that file concurrently. Build outside the timed loop:

```sh
go build -o /private/tmp/compose-preview-session ./cmd/compose-preview
PROJECT="/path/to/sample-library"
SOURCE="$PROJECT/src/androidMain/kotlin/com/example/feature/auth/presentation/login/preview/LoginComponentsPreview.kt"
FQN="com.example.feature.auth.presentation.login.preview.LoginComponentsPreviewKt.PasswordTextFieldEmptyDarkPreview"

/usr/bin/python3 scripts/benchmark_session.py \
  --binary /private/tmp/compose-preview-session --project "$PROJECT" \
  --source "$SOURCE" --target @debug --fqn "$FQN" --samples 10 \
  --check-resources --namespace com.example.auth --output /private/tmp/persistent-session.json

/usr/bin/python3 scripts/benchmark_tui.py \
  --binary /private/tmp/compose-preview-session --project "$PROJECT" \
  --source "$SOURCE" --preview PasswordTextFieldEmptyDarkPreview --samples 10 \
  --output /private/tmp/persistent-session-tui.json

go run scripts/benchmark_web.go \
  -binary /private/tmp/compose-preview-session -project "$PROJECT" \
  -source "$SOURCE" -samples 5 -output /private/tmp/persistent-session-web.json
```

For daily use, run `compose-preview "$PROJECT"` or add `--web`. Select a preview and press Enter once; later saves trigger rendering. For JSONL clients, see [the session protocol examples](../../README.md#persistent-sessions-and-automatic-fallback).

Raw results are [JSONL](persistent-session.json), [TUI](persistent-session-tui.json), and [web](persistent-session-web.json). These retain every elapsed sample and edited PNG hash. JSONL artifacts also retain response timings, source fingerprints, diagnostics, and output files in the recorded temporary directory. Environment, helper source hash, and final binary hash are in [environment.json](environment.json). The stdio/TUI performance runs preceded the final web-shutdown fix; the bridge and render path were unchanged, and the web run used the final binary. Go tests, race checks, and vet passed.
