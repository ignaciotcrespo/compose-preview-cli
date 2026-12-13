# Daylight sample

A small, runnable Android application for trying compose-preview and reproducing its documentation screenshots. All content is static and the landscape artwork is drawn with Compose Canvas. There are no network calls, external images, credentials or device services.

The screen has a phone layout and a two-column layout at 600 dp and wider. Text uses `sp` and flows with font scale. At 200% fonts a phone viewport shows less content; the sample screen can scroll when running as an app, while exported previews are static images of its initial position.

## Requirements

- JDK 17 (`JAVA_HOME`), Android SDK (`ANDROID_HOME` or an untracked `local.properties`).
- Android SDK platform 35 and build-tools 35.0.0. Install missing SDK packages and accept the Android SDK licenses using your normal SDK setup.
- Network access for the first Gradle/dependency download.
- The official `android` CLI for host previews; Go 1.26.1+ to build compose-preview from source.

Pinned toolchain: Gradle 8.14.3, Android Gradle Plugin 8.10.1, Kotlin/Compose compiler 2.2.0, Compose Foundation/tooling 1.8.2, Activity Compose 1.10.1. These are reproducible versions, not a claim to use the latest releases. The Gradle wrapper validates the distribution SHA-256.

## Build the app

From this directory:

```sh
./gradlew :app:assembleDebug
# Windows: gradlew.bat :app:assembleDebug
```

This builds `app/build/outputs/apk/debug/app-debug.apk`. Installation is optional; no APK or device is needed to render previews.

## Preview from the repository root

```sh
go build -o compose-preview ./cmd/compose-preview
./compose-preview examples/daylight --target :app@debug --web
```

Choose `DaylightPreview`, press Enter, then **s** for screen sizes and **b** for 200% fonts. `DaylightDarkPreview` is the dark version. `DaylightThemesPreview` uses the custom `@DaylightThemes` annotation, which wraps light and dark `@Preview` declarations.

```sh
./compose-preview examples/daylight --target :app@debug --list
./compose-preview examples/daylight --target :app@debug \
  --screenshot DaylightPreview --output /tmp/daylight.png
./compose-preview examples/daylight --target :app@debug \
  --screenshot DaylightThemesPreview --output /tmp/daylight-themes.png
```

The second export produces two images in `/tmp/daylight-themes/`. If writing these commands on Windows, choose an output path appropriate to your shell.

The sample's Gradle version is outside the pinned private session adapter's compatibility range. Automatic mode uses the public Android CLI fallback. Do not force `--renderer session` for this sample.

## Documentation screenshots

From the repository root:

```sh
node scripts/capture_readme.mjs
```

See [capture instructions](../../docs/screenshots/README.md). The source and original artwork are MIT licensed with the repository; the generated Gradle wrapper retains its upstream license notices.
