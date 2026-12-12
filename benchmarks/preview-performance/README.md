# Compose preview benchmark

Measured on December 11, 2026. The optimized CLI is substantially faster than its previous implementation. Its warm median is close to the measured Android Studio preview API; these results do **not** establish a general speed advantage over a warm IDE or Live Edit.

Project identifiers and local project paths in this report and its JSON results are anonymized. Timings, sample counts, and hashes are unchanged. Replace the example paths, preview name, and namespace with values from your project when reproducing the measurements.

Follow-up: the [persistent-session implementation](PERSISTENT_SESSION.md) removes per-request CLI/Gradle frontend startup and reaches **764 ms median / 848 ms P95** for ten fresh edits through the TUI. It is now selected automatically on compatible setups, with public CLI fallback. The measurements below describe the public CLI backend and remain its baseline. The adapter is version-pinned and does not establish editor-triggered Studio/Live Edit latency.

## Results

Times are seconds. P95 uses nearest rank; with only 3–5 samples it is the observed maximum, not a robust tail-latency estimate.

| Scenario | Before median / P95 | After median / P95 | Median reduction | Samples before / after |
|---|---:|---:|---:|---:|
| Cold backend processes | 11.98 / 13.36 | 8.31 / 10.15 | 31% | 3 / 3 |
| One-shot CLI, warm unchanged | 3.51 / 3.54 | 1.55 / 1.64 | 56% | 3 / 5 |
| One-shot CLI, source edit | 3.64 / 3.72 | 1.67 / 1.72 | 54% | 3 / 5 |
| Persistent TUI, warm request | 2.05 / 2.11 | 1.64 / 1.69 | 20% | 5 / 5 |
| Persistent TUI, edit → published image | 2.99 / 3.11 | 1.84 / 1.96 | 38% | 5 / 5 |

The one-shot comparison uses the later warmed control (`control-before-cli.json`) to reduce compiler/JIT warmup bias. The original five-sample baseline (`before-cli.json`) was 3.60 s unchanged and 4.76 s after an edit, with a 10.13 s first edited sample. It is retained rather than hidden. Measurements were sequential on a developer workstation, not randomized or isolated from all OS activity.

## What was timed

- Project: `sample-library`, a standalone Android/KMP root library; logical target `@debug`.
- Preview: `LoginComponentsPreviewKt.PasswordTextFieldEmptyDarkPreview`; images were 1080 × 252. This is one representative component, not a benchmark of all 35 previews.
- One-shot CLI: a prebuilt Go binary through completion and a readable PNG. No `go run` compilation, browser startup, or terminal paint timing.
- Native backend: the official Android CLI through a validated PNG, with the renderer daemon kept warm for warm/edit samples.
- Cold backend: a one-shot renderer without `--daemon`, plus `-- --no-daemon` for fresh single-use Gradle processes. Dependency caches, project outputs, OS file cache, and Kotlin compiler caches were retained. This is **not** a clean build, first download, or complete cold TUI startup. No shared daemon was stopped.
- Persistent TUI: a real PTY. Warm requests press Enter and force rendering; edits are detected automatically. The endpoint is `hasScreenshot=true` plus readable `current.png`, observed every 10 ms. It includes watching, debounce, building, rendering, caching, and publication. Browser polling/painting (currently up to another ~200 ms) is not included.
- Source edits visibly changed only the selected preview’s label. Each edited PNG had to differ from the preceding PNG, or the run was rejected. Backup bytes were preserved and the original source was restored.

The original root spelling `@debug` invoked `:androidCliProjectDirs` before the runfiles task. Explicit `:@debug` eliminates that Gradle invocation. Backend calls now normalize a root variant internally; the user-facing `@debug` argument still works.

## Changes made

1. **Avoid duplicate build/discovery for one-shot renders.** Explicit FQNs and exact source matches render directly. Ambiguous/custom declarations still use compiled discovery. If a regex-derived JVM facade is wrong, the failure path resolves it from the compiled catalog and retries only when the canonical FQN differs. The TUI still performs authoritative discovery for its complete browser catalog.
2. **Avoid root-directory resolution.** Both discovery and rendering send `:@variant` when the frontend already knows the Gradle root. Native warm median went from 2.02 s to 1.55 s; the cold-process median went from 11.98 s to 8.31 s. Build logs confirm the extra resolution task is absent.
3. **Reduce watcher/debounce latency.** Content-based polling changed from 1 s to 200 ms; request debounce changed from 150 ms to 100 ms. Queue serialization, stale-generation guards, and before/after content checks remain.
4. **Reduce fingerprint allocation.** Reuse one 32 KiB read buffer rather than allocating one per source file. On this workspace (34 files, 157,845 input bytes before Studio-generated metadata), allocation dropped from approximately 1,191,310 B/scan to 110,010 B/scan (~91%). Content hashing remains the authority for image invalidation; it is never used to skip the build. Raw Go microbenchmarks are in `fingerprint*.txt`.
5. **Expose elapsed build/render time.** The backend returns timing, the TUI shows it, and one-shot mode reports completion time. These status timings exclude watcher delay; the PTY benchmark measures that delay separately.

The strict configuration-cache experiment is in `configuration-cache-probe.json`: a small warm improvement (1.43 s vs 1.55 s) but no edited-render improvement in that probe (2.00 s vs 1.73 s). Its first use cost 3.05 s. With small samples and project compatibility constraints, configuration caching was not enabled by default.

## Android Studio comparison

Opened the installed Studio on the same project, waited for Gradle sync/READY, then used `android studio render-compose-preview` for the same method and source file. Startup/indexing were excluded from warm samples. Studio was closed afterward.

- Warm API median: **1.62 s**, observed P95 **3.65 s**, five samples (`studio.json`). The optimized CLI warm median is **1.55 s**: close enough that no statistically supported IDE speed advantage is claimed.
- A direct source edit returned the previous PNG, so that sample was rejected.
- A second experiment explicitly compiled `:compileDebugKotlinAndroid` before the Studio API call. One fresh image took 9.47 s; the following edit again returned the previous PNG and was rejected (`studio-with-build.json`). This incomplete run is **not** a valid edited-Studio performance baseline.
- Both engines rendered the same dimensions, although default focus styling differed. Freshness hashes are checked within an engine, not used as a cross-engine pixel-parity assertion.
- The API does not reliably model editor-triggered preview refresh/classloader invalidation in this setup. Editor automatic preview/Live Edit latency remains unmeasured. The CLI has reliable ~1.7 s one-shot and ~1.8 s watched fresh-edit measurements here; “faster than Android Studio” remains an unproven goal.

The remaining public-CLI warm cost is mostly the CLI/Gradle/build/render pipeline: after removing resolution, an unchanged runfiles build still took roughly 0.6 s in the inspected logs, and complete native calls took ~1.5 s. The [follow-up session experiment](PERSISTENT_SESSION.md) removes more frontend overhead while retaining real builds. A supported persistent build/render API upstream would avoid its internal-API version pin. Skipping compilation on guessed timestamps or returning a stale cached image would not satisfy the goal.

## Reproduce

The recorded runs used `/usr/bin/python3`. Substitute your paths. Benchmark scripts temporarily edit the specified file and restore it; avoid editing that file concurrently.

```sh
GOCACHE=/private/tmp/compose-preview-go-cache go build -buildvcs=false -o /private/tmp/compose-preview-bench ./cmd/compose-preview

PROJECT="/path/to/sample-library"
SOURCE="$PROJECT/src/androidMain/kotlin/com/example/feature/auth/presentation/login/preview/LoginComponentsPreview.kt"
FQN="com.example.feature.auth.presentation.login.preview.LoginComponentsPreviewKt.PasswordTextFieldEmptyDarkPreview"

/usr/bin/python3 scripts/benchmark_preview.py \
  --project "$PROJECT" --target @debug --fqn "$FQN" \
  --binary /private/tmp/compose-preview-bench --source "$SOURCE" \
  --warm-samples 5 --edit-samples 5 --output /private/tmp/cli-results.json

# Cold/warm native backend. Explicit root skips directory resolution.
/usr/bin/python3 scripts/benchmark_preview.py \
  --project "$PROJECT" --target :@debug --fqn "$FQN" --source "$SOURCE" \
  --cold-samples 3 --warm-samples 5 --edit-samples 5 \
  --output /private/tmp/native-results.json

/usr/bin/python3 scripts/benchmark_tui.py \
  --project "$PROJECT" --binary /private/tmp/compose-preview-bench \
  --source "$SOURCE" --preview PasswordTextFieldEmptyDarkPreview \
  --samples 5 --extra-arg=--renderer=cli --output /private/tmp/tui-results.json
```

The PTY script requires Unix. No IDE/device/emulator is needed for CLI measurements. Studio API experiments require the project to be open and ready; `--studio` selects that path. `--studio-build-task :compileDebugKotlinAndroid` includes a preparation build only for edited Studio samples; stale images still fail validation.

Environment and frozen binary hashes are in `environment.json`. Persistent JSON files contain every accepted elapsed sample, source/PNG hashes, executed commands, and build-log references. CLI/native output PNGs and subprocess logs, plus TUI terminal logs and its last published image, remain in the temporary artifact directories recorded in each JSON and can be recreated by rerunning the scripts. All source-edit suites report successful restoration.
