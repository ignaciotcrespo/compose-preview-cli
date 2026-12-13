# Real screenshot capture

These files are generated from the checked-in [Daylight sample](../../examples/daylight), using the actual Android renderer, actual Go TUI in a PTY, and the shipped web page. They are not mockups or reconstructed interfaces. The browser captures are unmodified 1600 × 1050 viewport screenshots; `daylight.png` is the original Android-rendered PNG.

| File | Content |
|---|---|
| [web-viewer.png](web-viewer.png) | TUI and original preview in the web viewer |
| [screen-sizes.png](screen-sizes.png) | Compact, Phone and Tablet at 100% font scale |
| [big-fonts.png](big-fonts.png) | The same session after toggling 200% fonts |
| [daylight.png](daylight.png) | Unmodified single-preview export |

[capture.json](capture.json) records the actual capture time, browser/Android CLI versions, source hash, image hashes and pixel dimensions. The captures demonstrate the browser viewer on macOS arm64, not native iTerm2/Kitty rendering or Windows support.

## Regenerate

Requirements: Node 22+, Go 1.26.1+, Chrome/Chromium, the official Android CLI on `PATH`, and the sample's SDK/JDK setup. Use macOS or Linux because the web TUI needs a Unix PTY. The web page must be able to load its pinned xterm.js assets from jsDelivr.

From the repository root, with `JAVA_HOME` pointing to JDK 17 and `ANDROID_HOME` to your Android SDK:

```sh
./examples/daylight/gradlew -p examples/daylight :app:assembleDebug
node scripts/capture_readme.mjs
```

The script detects Chrome at the usual macOS/Linux locations. Set `CHROME_BIN` to override it. An optional first argument selects another output directory:

```sh
CHROME_BIN=/path/to/chromium node scripts/capture_readme.mjs /tmp/preview-captures
```

The script builds the current CLI plus a small server launcher, creates an isolated cache and temporary Chrome profile, and uses Chrome's DevTools Protocol with no extra Node dependencies. It drives the real search/render controls, waits for fresh PNGs, captures the normal view, presses **s**, toggles big fonts, and verifies return to the TUI. Neither sample source nor normal user preview caches are changed. Its owned browser/server are closed afterward; a failed capture retains diagnostic artifacts in the printed temporary directory.

Before publishing regenerated files, inspect all three browser captures visually and verify that every image loaded, labels match, and no rendering/error state remains. Text can wrap differently with font scale; static preview PNGs show the initial scroll position. There is no image post-processing, fake phone frame or compositing step in this capture script.
